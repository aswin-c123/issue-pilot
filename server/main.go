// IssuePilot's server: the API, the GitHub webhook, the workers and the screens, in one program.
//
//	server               start
//	server admin         print a link that creates an admin account
//	server setup-agent   create the Claude agent once and print its IDs
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/redis/go-redis/v9"

	"github.com/aswin-c123/issue-pilot/server/internal/agent"
	"github.com/aswin-c123/issue-pilot/server/internal/auth"
	"github.com/aswin-c123/issue-pilot/server/internal/github"
	"github.com/aswin-c123/issue-pilot/server/internal/queue"
	"github.com/aswin-c123/issue-pilot/server/internal/runner"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
	"github.com/aswin-c123/issue-pilot/server/internal/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("the server stopped", "error", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command == "setup-agent" {
		agentID, envID, err := agent.SetUp(ctx, anthropic.NewClient())
		fmt.Printf("CLAUDE_AGENT_ID=%s\nCLAUDE_ENVIRONMENT_ID=%s\n", agentID, envID)
		return err
	}

	public, err := url.Parse(strings.TrimSuffix(env("PUBLIC_URL", "http://localhost:8080"), "/"))
	if err != nil {
		return fmt.Errorf("PUBLIC_URL: %w", err)
	}
	local := public.Hostname() == "localhost" || public.Hostname() == "127.0.0.1"
	databaseURL, redisURL := os.Getenv("DATABASE_URL"), os.Getenv("REDIS_URL")
	if local { // the containers from docker-compose.yml
		databaseURL = env("DATABASE_URL", "postgres://pilot:pilot-dev-only@127.0.0.1:5433/pilot")
		redisURL = env("REDIS_URL", "redis://127.0.0.1:6380")
	}
	if databaseURL == "" || redisURL == "" || (!local && public.Scheme != "https") {
		return errors.New("on a public server, set DATABASE_URL and REDIS_URL, and use https in PUBLIC_URL")
	}
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("could not open Postgres (is Docker running?): %w", err)
	}
	defer db.Close()

	if command == "admin" {
		token, hash := auth.NewToken()
		err := db.CreateInvite(ctx, store.Invite{Name: "admin", Role: "admin", MonthlyLimit: 60, ExpiresAt: time.Now().Add(time.Hour)}, hash)
		if err == nil {
			fmt.Printf("Open this link within one hour to create an admin account:\n%s/join#%s\n", public, token)
		}
		return err
	}
	if command != "" {
		return fmt.Errorf("unknown command %q", command)
	}

	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return fmt.Errorf("REDIS_URL: %w", err)
	}
	cache := redis.NewClient(options)
	defer cache.Close()

	places, err := strconv.Atoi(env("WORKERS", "3"))
	if err != nil || places < 1 || places > 50 {
		return errors.New("WORKERS must be between 1 and 50")
	}
	r := &runner.Runner{Store: db, Queue: queue.Queue{Redis: cache}, Places: places,
		Beat: 2 * time.Second, Stale: 45 * time.Second, Check: 15 * time.Second, MaxTime: 45 * time.Minute}
	s := &web.Server{Store: db, Runner: r, Limiter: auth.Limiter{Redis: cache}, PublicURL: public, Screens: env("SCREENS", "../out"), Proxy: os.Getenv("TRUST_PROXY") == "1"}

	if os.Getenv("GITHUB_APP_ID") != "" {
		if s.App, err = readApp(); err != nil {
			return err
		}
		r.GitHub = s.App
	} else if local {
		sample := github.NewSample()
		sample.OnIssue = func(name string, i github.Issue) { // stands in for GitHub's webhook
			if repo, found, err := db.RepoByName(ctx, name); err == nil && found {
				r.Consider(ctx, repo, i, true)
			}
		}
		r.GitHub = sample
	} else {
		return errors.New("on a public server, set the GITHUB_APP_ variables")
	}

	switch {
	case s.App == nil:
		r.Agent, s.Pretend = agent.Pretend{Pace: 2 * time.Second}, true
	case os.Getenv("CLAUDE_AGENT_ID") == "" || os.Getenv("ANTHROPIC_API_KEY") == "":
		slog.Warn("Claude is not set up, so runs will fail with a clear message")
		r.Agent = agent.Off{}
	default:
		r.Agent = agent.Claude{Client: anthropic.NewClient(), AgentID: os.Getenv("CLAUDE_AGENT_ID"), EnvID: os.Getenv("CLAUDE_ENVIRONMENT_ID"),
			Poll: 3 * time.Second, FileWait: 30 * time.Second, RepositoryBaseHost: s.App.Web}
	}
	if host := os.Getenv("SMTP_HOST"); host != "" {
		s.MailReady, r.Mail = true, mailer(db, host, public.String())
	}

	server := &http.Server{Addr: env("ADDR", "127.0.0.1:8080"), Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 2 * time.Minute}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	slog.Info("IssuePilot is ready", "url", public.String(), "sample_github", s.App == nil, "workers", places)
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	workers := make(chan struct{})
	go func() { r.Start(ctx); close(workers) }()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	slog.Info("closing: finishing requests and putting runs back")
	closing, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	err = server.Shutdown(closing)
	select {
	case <-workers:
	case <-closing.Done():
	}
	return err
}

func readApp() (*github.App, error) {
	a := &github.App{ID: os.Getenv("GITHUB_APP_ID"), Slug: os.Getenv("GITHUB_APP_SLUG"), ClientID: os.Getenv("GITHUB_APP_CLIENT_ID"), ClientSecret: os.Getenv("GITHUB_APP_CLIENT_SECRET"),
		WebhookSecret: os.Getenv("GITHUB_APP_WEBHOOK_SECRET"), API: "https://api.github.com", Web: "https://github.com"}
	if a.Slug == "" || a.ClientID == "" || a.ClientSecret == "" || a.WebhookSecret == "" {
		return nil, errors.New("set all the GITHUB_APP_ variables; .env.example lists them")
	}
	text := []byte(strings.ReplaceAll(os.Getenv("GITHUB_APP_PRIVATE_KEY"), `\n`, "\n"))
	if file := os.Getenv("GITHUB_APP_PRIVATE_KEY_FILE"); file != "" {
		var err error
		if text, err = os.ReadFile(file); err != nil {
			return nil, err
		}
	}
	var err error
	a.Key, err = github.ParseKey(text)
	return a, err
}

// mailer sends waiting alerts by email, one batch at a time, without holding up the workers.
func mailer(db interface {
	TakeMail(context.Context) ([]store.Mail, error)
}, host, public string) func(context.Context) {
	var busy atomic.Bool
	from := env("SMTP_FROM", os.Getenv("SMTP_USER"))
	var login smtp.Auth
	if user := os.Getenv("SMTP_USER"); user != "" {
		login = smtp.PlainAuth("", user, os.Getenv("SMTP_PASSWORD"), host)
	}
	return func(ctx context.Context) {
		if !busy.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer busy.Store(false)
			mails, err := db.TakeMail(ctx)
			if err != nil {
				slog.Error("could not read waiting emails", "error", err)
			}
			for _, m := range mails {
				text := fmt.Sprintf("From: IssuePilot <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n\r\n%s\r\n",
					from, m.Email, mime.QEncoding.Encode("utf-8", m.Title), m.Body, public)
				if err := smtp.SendMail(net.JoinHostPort(host, env("SMTP_PORT", "587")), login, from, []string{m.Email}, []byte(text)); err != nil {
					slog.Error("could not send an email", "alert", m.ID, "error", err)
				}
			}
		}()
	}
}
