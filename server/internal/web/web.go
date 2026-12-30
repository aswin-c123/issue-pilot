// Package web answers the browser and GitHub.
package web

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/auth"
	"github.com/aswin-c123/issue-pilot/server/internal/github"
	"github.com/aswin-c123/issue-pilot/server/internal/runner"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

type Server struct {
	Store     *store.Store
	Runner    *runner.Runner
	Limiter   auth.Limiter
	App       *github.App // nil while the pretend GitHub is used
	PublicURL *url.URL
	Screens   string // folder with the built React screens
	Proxy     bool   // true when a trusted proxy in front of us sets X-Forwarded-For
	MailReady bool
	Pretend   bool // the pretend agent is used

	// Only for hosts where a program may work only while it answers a request.
	WorkSecret string
	Slice      func()
}

const sessionTime = 14 * 24 * time.Hour

// handler returns something to send as JSON, or an error.
type handler func(w http.ResponseWriter, r *http.Request, u store.User) (any, error)

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, h handler) { mux.Handle(pattern, s.answer(h, false, false)) }
	user := func(pattern string, h handler) { mux.Handle(pattern, s.answer(h, true, false)) }
	admin := func(pattern string, h handler) { mux.Handle(pattern, s.answer(h, true, true)) }

	open("POST /api/login", s.login)
	open("POST /api/invite/check", s.checkInvite)
	open("POST /api/invite/use", s.useInvite)
	user("GET /api/me", s.me)
	user("POST /api/logout", s.logout)
	user("POST /api/logout-everywhere", s.logoutEverywhere)
	user("POST /api/password", s.changePassword)
	user("PATCH /api/me", s.saveMe)
	user("GET /api/issues", s.issues)
	user("POST /api/issues", s.createIssue)
	user("PATCH /api/issues", s.setIssueOpen)
	user("GET /api/runs", s.runs)
	user("POST /api/runs", s.startRun)
	user("PATCH /api/runs", s.changeRun)
	user("GET /api/repos", s.repos)
	user("PATCH /api/repos", s.saveRepo)
	user("GET /api/dashboard", s.dashboard)
	user("GET /api/alerts", s.alerts)
	user("POST /api/alerts/read", s.readAlerts)
	admin("GET /api/people", s.people)
	admin("PATCH /api/people", s.savePerson)
	admin("POST /api/people/reset", s.resetPerson)
	admin("POST /api/invites", s.invite)
	admin("DELETE /api/invites", s.deleteInvite)
	user("GET /api/settings", s.settings)
	admin("PATCH /api/settings", s.saveSettings)

	mux.HandleFunc("GET /github/connect", s.connect)
	mux.HandleFunc("GET /github/callback", s.callback)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.Store.Ping(r.Context()) != nil || s.Limiter.Redis.Ping(r.Context()).Err() != nil {
			http.Error(w, "a database is not reachable", 503)
			return
		}
		io.WriteString(w, "ok")
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { send(w, 404, problem("Not found.")) })
	mux.HandleFunc("/", s.screens)

	// Refuses writes that another website sends through a signed-in person's browser.
	fromBrowser := http.NewCrossOriginProtection().Handler(mux)

	outer := http.NewServeMux()
	outer.HandleFunc("POST /webhooks/github", s.webhook) // checked by signature instead
	outer.HandleFunc("/internal/work", s.work)           // checked by a secret instead
	outer.Handle("/", s.onlyOurHost(fromBrowser))
	return s.headers(outer)
}

func (s *Server) onlyOurHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.PublicURL.Host && r.URL.Path != "/healthz" {
			http.Error(w, "This address is not served here.", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		// Next.js puts small scripts inside its pages, so inline scripts must stay allowed. React escapes all text we show.
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
		if s.secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) secure() bool { return s.PublicURL.Scheme == "https" }

func (s *Server) answer(h handler, signedIn, admin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		w.Header().Set("Cache-Control", "no-store")
		var u store.User
		if signedIn {
			var found bool
			var err error
			if u, found, err = s.user(r); err != nil {
				fail(w, r, err)
				return
			} else if !found {
				send(w, 401, problem("Sign in first."))
				return
			}
		}
		if admin && u.Role != "admin" {
			send(w, 403, problem("Only an admin can do that."))
			return
		}
		value, err := h(w, r, u)
		if err != nil {
			fail(w, r, err)
			return
		}
		if value == nil {
			value = map[string]bool{"ok": true}
		}
		send(w, 200, value)
	})
}

func problem(message string) any { return map[string]string{"error": message} }

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var refused *store.UserError
	if errors.As(err, &refused) {
		send(w, refused.Status, problem(refused.Message))
		return
	}
	if r.Context().Err() == nil {
		slog.Error("request failed", "path", r.URL.Path, "error", err)
	}
	send(w, 500, problem("Something went wrong. Try again."))
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return store.Refuse(400, "The request could not be read.")
	}
	return nil
}

func (s *Server) cookieName() string {
	if s.secure() {
		return "__Host-session" // the browser accepts this name only over HTTPS and only from this exact site
	}
	return "session"
}

func (s *Server) user(r *http.Request) (store.User, bool, error) {
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		return store.User{}, false, nil
	}
	return s.Store.UserBySession(r.Context(), auth.HashToken(c.Value))
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, age time.Duration) {
	seconds := int(age.Seconds())
	if value == "" {
		seconds = -1
	}
	// HttpOnly: scripts cannot read it. Lax: other sites cannot use it for writes.
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: seconds, HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode})
}

func (s *Server) address(r *http.Request) string {
	if s.Proxy { // the last entry is the one our own proxy added
		if all := strings.Split(r.Header.Get("X-Forwarded-For"), ","); all[len(all)-1] != "" {
			return strings.TrimSpace(all[len(all)-1])
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// screens serves the built React files: /issues is issues.html.
func (s *Server) screens(w http.ResponseWriter, r *http.Request) {
	root, err := os.OpenRoot(s.Screens) // cannot be tricked into reading files outside this folder
	if err != nil {
		http.Error(w, "The screens are not built yet. Run: npm run build", 503)
		return
	}
	defer root.Close()
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index"
	}
	status := 200
	for _, try := range []string{name, name + ".html", "404.html"} {
		f, err := root.Open(try)
		if err != nil {
			continue
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			continue
		}
		if try == "404.html" {
			status = 404
		}
		if strings.HasPrefix(name, "_next/static/") && status == 200 {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // these names change with their content
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if status == 404 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(404)
			io.Copy(w, f)
			return
		}
		http.ServeContent(w, r, try, info.ModTime(), f)
		return
	}
	http.NotFound(w, r)
}
