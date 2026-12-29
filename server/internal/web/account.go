package web

import (
	"context"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aswin-c123/issue-pilot/server/internal/auth"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

var goodName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,29}$`)

func checkPassword(password, username string) error {
	n := utf8.RuneCountInString(password)
	if n < 12 || len(password) > 256 {
		return store.Refuse(400, "Use a password with at least 12 characters.")
	}
	if strings.Contains(strings.ToLower(password), strings.ToLower(username)) {
		return store.Refuse(400, "Do not use your username in your password.")
	}
	return nil
}

func (s *Server) limit(ctx context.Context, key string, max int64) error {
	ok, err := s.Limiter.Allow(ctx, key, max)
	if err == nil && !ok {
		err = store.Refuse(429, "Too many tries. Wait 15 minutes, then try again.")
	}
	return err
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct{ Username, Password string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx, name := r.Context(), strings.ToLower(strings.TrimSpace(in.Username))
	if len(name) > 30 || len(in.Password) > 256 {
		return nil, store.Refuse(401, "Wrong username or password.")
	}
	if err := s.limit(ctx, "address:"+s.address(r), 50); err != nil {
		return nil, err
	}
	if err := s.limit(ctx, "name:"+name, 10); err != nil {
		return nil, err
	}
	u, _, err := s.Store.UserByName(ctx, name)
	if err != nil {
		return nil, err
	}
	// The same message for both cases, so nobody can find out which usernames exist.
	if !auth.CheckPassword(in.Password, u.PasswordHash) {
		return nil, store.Refuse(401, "Wrong username or password.")
	}
	s.Limiter.Reset(ctx, "name:"+name)
	return nil, s.signIn(w, r, u.ID)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, id int64) error {
	token, hash := auth.NewToken()
	if err := s.Store.CreateSession(r.Context(), id, hash, time.Now().Add(sessionTime)); err != nil {
		return err
	}
	s.setCookie(w, s.cookieName(), token, sessionTime)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	c, _ := r.Cookie(s.cookieName())
	s.setCookie(w, s.cookieName(), "", 0)
	return nil, s.Store.DeleteSession(r.Context(), auth.HashToken(c.Value))
}

func (s *Server) logoutEverywhere(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	s.setCookie(w, s.cookieName(), "", 0)
	return nil, s.Store.DeleteSessions(r.Context(), u.ID)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct{ Old, New string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if err := s.limit(r.Context(), "change:"+u.Username, 10); err != nil {
		return nil, err
	}
	if len(in.Old) > 256 || !auth.CheckPassword(in.Old, u.PasswordHash) {
		return nil, store.Refuse(400, "Your current password is not right.")
	}
	if err := checkPassword(in.New, u.Username); err != nil {
		return nil, err
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, auth.HashPassword(in.New)); err != nil {
		return nil, err
	}
	return nil, s.signIn(w, r, u.ID) // every other device is signed out; this one gets a new session
}

type me struct {
	store.User
	SampleGitHub bool `json:"sampleGitHub"`
	PretendAgent bool `json:"pretendAgent"`
	MailReady    bool `json:"mailReady"`
}

func (s *Server) me(_ http.ResponseWriter, _ *http.Request, u store.User) (any, error) {
	return me{u, s.App == nil, s.Pretend, s.MailReady}, nil
}

func (s *Server) saveMe(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	in := u
	if err := read(r, &in); err != nil {
		return nil, err
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.Email != "" {
		if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > 200 {
			return nil, store.Refuse(400, "That email address does not look right.")
		}
	}
	u.Email, u.EmailReady, u.EmailStuck, u.EmailLimit = in.Email, in.EmailReady, in.EmailStuck, in.EmailLimit
	return s.meAfter(r, u)
}

func (s *Server) meAfter(r *http.Request, u store.User) (any, error) {
	if err := s.Store.SaveEmail(r.Context(), u); err != nil {
		return nil, err
	}
	return s.me(nil, r, u)
}

// Links look like /join#TOKEN. Browsers never send the part after # to a server, so the token stays out of every log.
func (s *Server) link(token string) string { return s.PublicURL.String() + "/join#" + token }

func (s *Server) findInvite(r *http.Request, token string) (store.Invite, []byte, error) {
	if err := s.limit(r.Context(), "link:"+s.address(r), 50); err != nil {
		return store.Invite{}, nil, err
	}
	hash := auth.HashToken(token)
	v, found, err := s.Store.InviteByToken(r.Context(), hash)
	if err == nil && !found {
		err = store.Refuse(410, "This link was already used or has expired. Ask your admin for a new one.")
	}
	return v, hash, err
}

func (s *Server) checkInvite(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct{ Token string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	v, _, err := s.findInvite(r, in.Token)
	return map[string]any{"name": v.Name, "reset": v.Reset}, err
}

func (s *Server) useInvite(w http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct{ Token, Username, Password string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	v, hash, err := s.findInvite(r, in.Token)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Username)
	if v.Reset {
		name = v.Name
	} else if !goodName.MatchString(name) {
		return nil, store.Refuse(400, "Use 2 to 30 letters, numbers, dashes or underscores for the username.")
	}
	if err := checkPassword(in.Password, name); err != nil {
		return nil, err
	}
	id, err := s.Store.UseInvite(r.Context(), hash, name, auth.HashPassword(in.Password))
	if err != nil {
		return nil, err
	}
	return nil, s.signIn(w, r, id)
}

func (s *Server) people(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	people, err := s.Store.People(r.Context())
	if err != nil {
		return nil, err
	}
	invites, err := s.Store.OpenInvites(r.Context())
	return map[string]any{"people": people, "invites": invites}, err
}

func goodLimit(n float64) error {
	if !(n >= 0 && n <= 10000) {
		return store.Refuse(400, "Choose a limit between $0 and $10,000.")
	}
	return nil
}

func (s *Server) invite(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct {
		Name         string
		MonthlyLimit float64
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 {
		return nil, store.Refuse(400, "Give the invite a name of up to 60 characters.")
	}
	if err := goodLimit(in.MonthlyLimit); err != nil {
		return nil, err
	}
	token, hash := auth.NewToken()
	err := s.Store.CreateInvite(r.Context(), store.Invite{Name: in.Name, Role: "member", MonthlyLimit: in.MonthlyLimit, ExpiresAt: time.Now().AddDate(0, 0, 7)}, hash)
	return map[string]string{"link": s.link(token)}, err
}

func (s *Server) deleteInvite(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct{ ID int64 }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Store.DeleteInvite(r.Context(), in.ID)
}

func (s *Server) savePerson(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in store.Person
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if err := goodLimit(in.MonthlyLimit); err != nil {
		return nil, err
	}
	return nil, s.Store.UpdatePerson(r.Context(), in.Username, in.MonthlyLimit, in.Disabled)
}

func (s *Server) resetPerson(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	var in struct{ Username string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	u, found, err := s.Store.UserByName(r.Context(), in.Username)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, store.Refuse(404, "That person was not found.")
	}
	token, hash := auth.NewToken()
	err = s.Store.CreateInvite(r.Context(), store.Invite{Name: u.Username, Role: u.Role, UserID: &u.ID, MonthlyLimit: u.MonthlyLimit, ExpiresAt: time.Now().Add(24 * time.Hour)}, hash)
	return map[string]string{"link": s.link(token)}, err
}

func (s *Server) settings(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	return s.Store.Settings(r.Context())
}

func (s *Server) saveSettings(_ http.ResponseWriter, r *http.Request, _ store.User) (any, error) {
	in, err := s.Store.Settings(r.Context())
	if err != nil {
		return nil, err
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if in.RunLimit < 0.1 || in.RunLimit > 50 {
		return nil, store.Refuse(400, "Choose a limit for each run between $0.10 and $50.")
	}
	if err := goodLimit(in.MonthLimit); err != nil {
		return nil, err
	}
	return in, s.Store.SaveSettings(r.Context(), in)
}
