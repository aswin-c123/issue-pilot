package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // knows every time zone, also where the system has no list

	"github.com/aswin-c123/issue-pilot/server/internal/auth"
	"github.com/aswin-c123/issue-pilot/server/internal/github"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

func (s *Server) issues(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	repos, err := s.Store.Repos(r.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	issues, more, err := s.Runner.GitHub.Issues(r.Context(), repos)
	if err != nil {
		return nil, err
	}
	type repo struct {
		Name     string `json:"name"`
		Private  bool   `json:"private"`
		Archived bool   `json:"archived"`
		HasMore  bool   `json:"hasMore"`
	}
	list := []repo{}
	for _, x := range repos {
		list = append(list, repo{x.Name, x.Private, x.Archived, more[x.Name]})
	}
	return map[string]any{"repos": list, "issues": issues}, nil
}

func (s *Server) createIssue(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct{ Repo, Title, Body string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len([]rune(in.Title)) > 256 || len(in.Body) > 65536 {
		return nil, store.Refuse(400, "Give the issue a title of up to 256 characters.")
	}
	repo, err := s.Store.Repo(r.Context(), u.ID, in.Repo)
	if err != nil {
		return nil, err
	}
	return s.Runner.GitHub.Create(r.Context(), repo, in.Title, in.Body)
}

func (s *Server) setIssueOpen(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct {
		Repo   string
		Number int
		Open   bool
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	repo, err := s.Store.Repo(r.Context(), u.ID, in.Repo)
	if err != nil {
		return nil, err
	}
	return s.Runner.GitHub.SetOpen(r.Context(), repo, in.Number, in.Open)
}

func (s *Server) runs(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	runs, err := s.Store.Runs(r.Context(), u.ID)
	// If a slice was killed, the first person who looks starts the next one.
	if s.Runner.Wake != nil && slices.ContainsFunc(runs, func(x store.Run) bool { return x.Status == "queued" || x.Status == "running" }) {
		s.Runner.Wake(r.Context())
	}
	return map[string]any{"runs": runs}, err
}

func (s *Server) startRun(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct {
		Repo   string
		Number int
		Detail string
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if len(in.Detail) > 5000 {
		return nil, store.Refuse(400, "Keep the extra detail under 5,000 characters.")
	}
	repo, err := s.Store.Repo(r.Context(), u.ID, in.Repo)
	if err != nil {
		return nil, err
	}
	issue, err := s.Runner.GitHub.Issue(r.Context(), repo, in.Number)
	if err != nil {
		return nil, err
	}
	if !issue.Open {
		return nil, store.Refuse(409, "This issue is closed. Reopen it first.")
	}
	return s.Runner.Add(r.Context(), store.NewRun{Repo: repo, Number: in.Number, Title: issue.Title, Detail: strings.TrimSpace(in.Detail)})
}

func (s *Server) changeRun(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct{ ID, Action string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	switch in.Action {
	case "stop":
		return nil, s.Store.Stop(ctx, u.ID, in.ID)
	case "discard":
		return nil, s.Store.Change(ctx, u.ID, in.ID, "fixed", "discarded", "You discarded these changes.")
	case "submit": // back to the queue; the worker sees the finished patch and only opens the pull request
		if err := s.Store.Change(ctx, u.ID, in.ID, "fixed", "queued", ""); err != nil {
			return nil, err
		}
		err := s.Runner.Queue.Add(ctx, in.ID)
		if s.Runner.Wake != nil {
			s.Runner.Wake(ctx)
		}
		return nil, err
	case "merge":
		return nil, s.Runner.Merge(ctx, u.ID, in.ID)
	case "sync":
		return nil, s.Runner.Sync(ctx, u.ID, in.ID)
	}
	return nil, store.Refuse(400, "Unknown action.")
}

// work answers at once and then keeps the request open while it works on the queue.
func (s *Server) work(w http.ResponseWriter, r *http.Request) {
	if s.WorkSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.WorkSecret)) != 1 {
		http.Error(w, "not allowed", 401)
		return
	}
	c := http.NewResponseController(w)
	c.SetReadDeadline(time.Time{}) // a slice takes longer than a normal request may
	c.SetWriteDeadline(time.Time{})
	w.WriteHeader(202)
	c.Flush()
	s.Slice()
}

func (s *Server) repos(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	repos, err := s.Store.Repos(r.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	set, err := s.Store.Settings(r.Context())
	return map[string]any{"repos": repos, "autoAllowed": set.Auto}, err
}

func (s *Server) saveRepo(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in store.Repo
	if err := read(r, &in); err != nil {
		return nil, err
	}
	repo, err := s.Store.Repo(r.Context(), u.ID, in.Name)
	if err != nil {
		return nil, err
	}
	in.CheckCommand = strings.TrimSpace(in.CheckCommand)
	if (in.Who != "team" && in.Who != "label") || in.MaxPerDay < 1 || in.MaxPerDay > 100 || len(in.CheckCommand) > 500 {
		return nil, store.Refuse(400, "Those choices are not possible.")
	}
	repo.Auto, repo.Who, repo.MaxPerDay, repo.CheckCommand = in.Auto, in.Who, in.MaxPerDay, in.CheckCommand
	return repo, s.Store.SaveRepo(r.Context(), repo)
}

func (s *Server) dashboard(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 7 && days != 30 && days != 90 {
		days = 30
	}
	zone := r.URL.Query().Get("zone")
	if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
		zone = "UTC"
	}
	d, err := s.Store.Dashboard(r.Context(), u.ID, days, zone)
	d.Places = s.Runner.Places
	return d, err
}

func (s *Server) alerts(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	alerts, err := s.Store.Alerts(r.Context(), u.ID)
	return map[string]any{"alerts": alerts}, err
}

func (s *Server) readAlerts(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
	var in struct{ IssueID string }
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return nil, s.Store.ReadAlerts(r.Context(), u.ID, in.IssueID)
}

// Connecting GitHub: we send the person to GitHub, GitHub sends them back with a one-time code,
// and with that code we ask GitHub itself which repositories they can change.
func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	u, found, err := s.user(r)
	if err != nil || !found {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.App == nil {
		s.saveAccess(w, r, u, github.SampleRepos)
		return
	}
	token, _ := auth.NewToken()
	s.setCookie(w, "connect", token, 30*time.Minute)
	http.Redirect(w, r, s.App.LoginURL(token, s.PublicURL.String()+"/github/callback"), http.StatusSeeOther)
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	u, found, err := s.user(r)
	if err != nil || !found || s.App == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	state, err := r.Cookie("connect")
	if err != nil || subtle.ConstantTimeCompare([]byte(state.Value), []byte(r.URL.Query().Get("state"))) != 1 {
		back(w, r, "Press Connect repositories to finish connecting GitHub.")
		return
	}
	repos, err := s.App.Access(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		slog.Warn("could not connect GitHub", "user", u.Username, "error", err)
		back(w, r, "GitHub could not be connected. Try again.")
		return
	}
	if len(repos) == 0 { // the App is not installed yet, so let them choose repositories
		http.Redirect(w, r, s.App.InstallURL(state.Value), http.StatusSeeOther)
		return
	}
	s.setCookie(w, "connect", "", 0)
	s.saveAccess(w, r, u, repos)
}

func (s *Server) saveAccess(w http.ResponseWriter, r *http.Request, u store.User, repos []store.Repo) {
	taken, err := s.Store.ConnectRepos(r.Context(), u.ID, repos)
	switch {
	case err != nil:
		slog.Error("could not save repositories", "error", err)
		back(w, r, "Your repositories could not be saved. Try again.")
	case len(taken) > 0:
		back(w, r, "Someone else here already connected: "+strings.Join(taken, ", "))
	default:
		back(w, r, "Your repositories are connected. Automatic runs are off until you turn them on.")
	}
}

func back(w http.ResponseWriter, r *http.Request, message string) {
	http.Redirect(w, r, "/repos?message="+url.QueryEscape(message), http.StatusSeeOther)
}

// webhook receives events from GitHub.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20))
	if err != nil {
		http.Error(w, "too large", 413)
		return
	}
	if s.App == nil || !s.App.ValidSignature(body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "wrong signature", 401)
		return
	}
	ctx, done := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
	defer done()
	id := r.Header.Get("X-GitHub-Delivery")
	fresh, err := s.Store.NewDelivery(ctx, id)
	if err == nil && fresh {
		if err = s.event(ctx, r.Header.Get("X-GitHub-Event"), body); err != nil {
			s.Store.ForgetDelivery(ctx, id)
		}
	}
	if err != nil {
		slog.Error("could not handle a GitHub event", "event", r.Header.Get("X-GitHub-Event"), "error", err)
		http.Error(w, "try again later", 500)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) event(ctx context.Context, kind string, body []byte) error {
	type name struct {
		FullName string `json:"full_name"`
	}
	var e struct {
		Action      string
		Issue       github.RestIssue
		PullRequest struct {
			Number int
			Merged bool
		} `json:"pull_request"`
		Repository   name
		Installation struct{ ID int64 }
		Removed      []name `json:"repositories_removed"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return err
	}
	switch {
	case kind == "installation" && (e.Action == "deleted" || e.Action == "suspend"):
		return s.Store.DisconnectRepos(ctx, e.Installation.ID, nil)
	case kind == "installation_repositories" && len(e.Removed) > 0:
		names := []string{}
		for _, r := range e.Removed {
			names = append(names, r.FullName)
		}
		return s.Store.DisconnectRepos(ctx, e.Installation.ID, names)
	case kind == "issues" && (e.Action == "opened" || e.Action == "labeled"), kind == "pull_request" && e.Action == "closed":
		repo, found, err := s.Store.RepoByName(ctx, e.Repository.FullName)
		if err != nil || !found {
			return err
		}
		if kind == "issues" {
			return s.Runner.Consider(ctx, repo, e.Issue.Issue(repo.Name, s.App.Slug), true)
		}
		run, found, err := s.Store.RunByPR(ctx, repo.ID, e.PullRequest.Number)
		if err != nil || !found {
			return err
		}
		state := "closed"
		if e.PullRequest.Merged {
			state = "merged"
		}
		return s.Runner.PRChanged(ctx, repo, run, state)
	}
	return nil
}
