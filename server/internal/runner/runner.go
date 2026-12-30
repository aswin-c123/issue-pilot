// Package runner takes runs from the queue and carries them through: agent, pull request, alert.
package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/agent"
	"github.com/aswin-c123/issue-pilot/server/internal/github"
	"github.com/aswin-c123/issue-pilot/server/internal/queue"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

type Runner struct {
	Store  *store.Store
	Queue  queue.Queue
	GitHub github.Client
	Agent  agent.Agent
	Places int // how many runs work at the same time in this server

	Beat    time.Duration // how often a worker says "still working"
	Stale   time.Duration // after this silence, another worker may take over
	Check   time.Duration // how often we look for forgotten runs
	MaxTime time.Duration
	Mail    func(ctx context.Context) // sends waiting emails; may be nil
	Wake    func(ctx context.Context) // asks for a new slice; nil on a server that is always on

	mails sync.WaitGroup
}

var (
	errStopped = errors.New("a person stopped this run")
	errLost    = errors.New("another worker has this run")
)

// Start works until ctx ends, then waits for the workers to put their runs back.
func (r *Runner) Start(ctx context.Context) {
	var wg sync.WaitGroup
	for range r.Places {
		wg.Go(func() {
			for ctx.Err() == nil {
				id, err := r.Queue.Take(ctx)
				if err != nil && ctx.Err() == nil {
					slog.Error("could not read the queue", "error", err)
					pause(ctx, 2*time.Second)
				}
				if id != "" {
					r.work(ctx, id)
				}
			}
		})
	}
	wg.Go(func() { r.every(ctx, r.Check, r.recover) })
	wg.Go(func() { r.every(ctx, 5*time.Minute, r.catchUp) })
	wg.Wait()
}

// Slice works for a short time and then stops. It is for hosts like Vercel, where a program may only work
// while it answers a request. Unfinished runs are released, and the next slice continues their Claude sessions.
func (r *Runner) Slice(server context.Context, length time.Duration) {
	me := rand.Text()
	// The lock lasts longer than a slice can, so a slice that was killed does not block the next one for long.
	if mine, err := r.Queue.Lock(server, me, length+time.Minute); err != nil || !mine {
		if err != nil {
			slog.Error("could not start a slice", "error", err)
		}
		return
	}
	ctx, done := context.WithTimeout(server, length)
	defer done()
	if r.Queue.Due(ctx, "catch-up", 5*time.Minute) {
		look, stop := context.WithTimeout(ctx, 30*time.Second)
		r.catchUp(look)
		stop()
	}
	r.recover(ctx)

	var workers sync.WaitGroup
	var active atomic.Int32
	for range r.Places {
		workers.Go(func() {
			for ctx.Err() == nil {
				id, err := r.Queue.Take(ctx)
				if err != nil {
					pause(ctx, 2*time.Second)
				} else if id != "" {
					active.Add(1)
					r.work(ctx, id)
					active.Add(-1)
				} else if active.Load() == 0 {
					return // nothing waiting and nothing running
				}
			}
		})
	}
	checks, stopChecks := context.WithCancel(ctx)
	var checking sync.WaitGroup
	checking.Go(func() { pause(checks, r.Check); r.every(checks, r.Check, r.recover) })
	workers.Wait()
	stopChecks()
	checking.Wait()

	after, end := context.WithTimeout(context.WithoutCancel(server), 15*time.Second)
	defer end()
	r.mails.Wait()
	if r.Mail != nil {
		r.Mail(after)
	}
	if err := r.Queue.Unlock(after, me); err != nil {
		slog.Error("could not end a slice", "error", err)
	}
	// Look after unlocking: a run that was added a moment ago saw our lock and did not ask for a slice itself.
	if left, err := r.Store.Unfinished(after, r.Stale); err == nil && len(left) > 0 && r.Wake != nil {
		r.Wake(after)
	}
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (r *Runner) every(ctx context.Context, d time.Duration, f func(context.Context)) {
	for ctx.Err() == nil {
		f(ctx)
		pause(ctx, d)
	}
}

// recover puts back runs that Redis forgot, and runs whose worker disappeared.
func (r *Runner) recover(ctx context.Context) {
	ids, err := r.Store.Unfinished(ctx, r.Stale)
	if err == nil {
		err = r.Queue.Restore(ctx, ids)
	}
	if err != nil && ctx.Err() == nil {
		slog.Error("could not check for forgotten runs", "error", err)
	}
	if r.Mail != nil {
		r.mails.Go(func() { r.Mail(ctx) }) // a slow mail server must not hold up this check
	}
}

// catchUp finds new issues whose webhook never arrived, for example while the server was down.
func (r *Runner) catchUp(ctx context.Context) {
	repos, err := r.Store.AutoRepos(ctx)
	if err != nil {
		slog.Error("could not list automatic repositories", "error", err)
		return
	}
	for _, repo := range repos {
		if repo.AutoSince == nil {
			continue
		}
		issues, err := r.GitHub.OpenSince(ctx, repo, *repo.AutoSince)
		if err != nil {
			slog.Warn("could not look for missed issues", "repo", repo.Name, "error", err)
			continue
		}
		slices.Reverse(issues) // oldest first
		for _, i := range issues {
			r.Consider(ctx, repo, i, false)
		}
	}
	if err := r.Store.CleanUp(ctx); err != nil {
		slog.Error("could not remove old rows", "error", err)
	}
}

// Add saves a run and puts it in the queue.
func (r *Runner) Add(ctx context.Context, n store.NewRun) (store.Run, error) {
	run, err := r.Store.CreateRun(ctx, n)
	if err != nil {
		return run, err
	}
	if err := r.Queue.Add(ctx, run.ID); err != nil {
		slog.Error("Redis did not accept a run; the regular check will add it", "run", run.ID, "error", err)
	}
	if r.Wake != nil {
		r.Wake(ctx)
	}
	return run, nil
}

// Consider decides whether a new issue starts the agent by itself.
func (r *Runner) Consider(ctx context.Context, repo store.Repo, i github.Issue, notify bool) error {
	// Anyone can write an issue in a public repository, but only the team can add a label.
	labelled := slices.ContainsFunc(i.Labels, func(l string) bool { return strings.EqualFold(l, "agent") })
	if !i.Open || !repo.Auto || repo.Archived || !(labelled || (repo.Who == "team" && i.Trusted)) {
		return nil
	}
	_, err := r.Add(ctx, store.NewRun{Repo: repo, Number: i.Number, Title: i.Title, Auto: true})
	var skip store.ErrSkip
	var refused *store.UserError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &skip):
		if skip.Reason == store.SkipDailyLimit && notify {
			r.alert(ctx, store.Alert{UserID: repo.UserID, Kind: "limit", Title: "Daily limit of automatic runs reached for " + repo.Name,
				Body: fmt.Sprintf("Issue #%d will start tomorrow, or when you assign it.", i.Number), IssueID: i.ID}, 24*time.Hour)
		}
		return nil
	case errors.As(err, &refused):
		if refused.Status == 402 {
			r.alert(ctx, store.Alert{UserID: repo.UserID, Kind: "limit", Title: "Automatic runs are waiting because of a spending limit", Body: refused.Message, IssueID: i.ID}, 24*time.Hour)
		}
		return nil
	}
	slog.Error("could not start an automatic run", "issue", i.ID, "error", err)
	return err
}

func (r *Runner) alert(ctx context.Context, a store.Alert, quiet time.Duration) {
	if err := r.Store.AlertOnce(ctx, a, time.Now().Add(-quiet)); err != nil {
		slog.Error("could not save an alert", "error", err)
	}
}

// work owns one run from start to finish.
func (r *Runner) work(server context.Context, id string) {
	worker := rand.Text()
	run, mine, err := r.Store.Claim(server, id, worker, r.Stale)
	if err != nil {
		if server.Err() == nil {
			slog.Error("could not claim a run", "run", id, "error", err)
		}
		return
	}
	if !mine { // removed from the queue, finished, or already taken
		return
	}
	log := slog.With("run", id, "issue", run.IssueID())
	log.Info("run started", "resumed", run.SessionID != "")

	// A run that continues after a long outage still gets time to collect work that Claude already finished.
	left := max(r.MaxTime-time.Since(*run.StartedAt), min(r.MaxTime, 10*time.Minute))
	limited, stopTimer := context.WithTimeout(server, left)
	defer stopTimer()
	ctx, cancel := context.WithCancelCause(limited)
	defer cancel(nil)
	go r.beat(ctx, cancel, id, worker)

	save := func() error {
		held, err := r.Store.Save(context.WithoutCancel(ctx), run, worker)
		if err == nil && !held {
			cancel(errLost)
			err = errLost
		}
		return err
	}
	err = r.steps(ctx, &run, save)

	after, done := context.WithTimeout(context.WithoutCancel(server), 40*time.Second)
	defer done()
	cause := context.Cause(ctx)
	if errors.Is(cause, errLost) || errors.Is(err, errLost) {
		log.Warn("another worker took this run")
		return
	}
	if server.Err() != nil && run.Status == "running" {
		log.Info("server is closing; the next worker continues this run")
		if err := r.Store.Release(after, id, worker); err != nil {
			log.Error("could not release the run", "error", err)
		}
		return
	}
	if run.Status == "running" { // it ended early
		var refused *store.UserError
		switch {
		case errors.Is(cause, errStopped):
			run.Status, run.Message = "stopped", "You stopped this run."
		case errors.Is(cause, context.DeadlineExceeded):
			run.Status, run.Message = "failed", "The run took too long and was ended."
		case errors.As(err, &refused):
			run.Status, run.Message = "failed", refused.Message
		default:
			log.Error("run failed", "error", err)
			run.Status, run.Message = "failed", "Something went wrong. Your admin can find the reason in the server log."
		}
	}
	// Ending the session also gives the exact cost, which a stopped run would otherwise miss.
	if cost, err := r.Agent.Close(after, run.SessionID); err != nil {
		log.Warn("could not close the agent session", "error", err)
	} else if cost > run.Cost {
		run.Cost = cost
	}
	if held, err := r.Store.Save(after, run, worker); err != nil || !held {
		log.Error("could not save the end of a run", "held", held, "error", err)
		return
	}
	log.Info("run ended", "status", run.Status, "cost", run.Cost)
	r.tell(after, run)
}

func (r *Runner) beat(ctx context.Context, cancel context.CancelCauseFunc, id, worker string) {
	last := time.Now()
	for {
		pause(ctx, r.Beat)
		if ctx.Err() != nil {
			return
		}
		stop, held, err := r.Store.Beat(ctx, id, worker)
		switch {
		case err != nil:
			if time.Since(last) > r.Stale*2/3 { // stop before another worker is allowed to begin
				cancel(errLost)
			}
			continue
		case !held:
			cancel(errLost)
		case stop:
			cancel(errStopped)
		}
		last = time.Now()
	}
}

// steps does the work. It leaves run.Status at "running" when it returns an error.
func (r *Runner) steps(ctx context.Context, run *store.Run, save func() error) error {
	if run.Cancel {
		run.Status, run.Message = "stopped", "You stopped this run."
		return nil
	}
	repo, err := r.Store.Repo(ctx, run.UserID, run.Repo)
	if err != nil {
		return err
	}
	if run.Diff == "" {
		issue, err := r.GitHub.Issue(ctx, repo, run.Number)
		if err != nil {
			return err
		}
		if !issue.Open {
			return store.Refuse(409, "This issue is closed. Reopen it first.")
		}
		set, err := r.Store.Settings(ctx)
		if err != nil {
			return err
		}
		run.Title = issue.Title
		if err := save(); err != nil {
			return err
		}
		if run.SessionID != "" {
			run.Log = nil // the agent reports a continued session from its beginning again
		}
		job := agent.Job{Session: run.SessionID, Repo: run.Repo, Number: run.Number, Title: issue.Title, Body: issue.Body, Detail: run.Detail, CheckCommand: repo.CheckCommand, Budget: set.RunLimit,
			ReadToken: func(ctx context.Context) (string, error) { return r.GitHub.ReadToken(ctx, repo) }}
		result, err := r.Agent.Work(ctx, job, agent.Progress{
			Session: func(id string) error { run.SessionID = id; return save() },
			Step:    func(n int) error { run.Step = max(run.Step, n); return save() },
			Cost:    func(c float64) error { run.Cost = max(run.Cost, c); return save() },
			Log:     func(line string) error { run.Log = append(run.Log, line); return save() },
		})
		if err != nil {
			return err
		}
		run.Cost = max(run.Cost, result.Cost)
		run.Message, run.Plan, run.Checks, run.CheckOutput = result.Message, result.Plan, result.Checks, result.CheckOutput
		if !result.Clear {
			run.Status, run.Step = "stuck", 1
			return nil
		}
		if err := github.CheckPatch(result.Patch); err != nil {
			return err
		}
		run.Diff = result.Patch
		if result.Checks == "failed" { // a person decides what happens next
			run.Status, run.Step = "fixed", 3
			return nil
		}
		run.Step = 4
		if err := save(); err != nil { // from here, a crash only repeats the pull request step
			return err
		}
	}
	pr, err := r.GitHub.OpenPR(ctx, repo, fmt.Sprintf("agent/issue-%d-%s", run.Number, run.ID[:8]), title(*run), body(*run), run.Diff)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		reason := "Something went wrong."
		var refused *store.UserError
		if errors.As(err, &refused) {
			reason = refused.Message
		} else {
			slog.Error("could not open a pull request", "run", run.ID, "error", err)
		}
		run.Status, run.Step, run.Log = "fixed", 4, append(run.Log, "The pull request was not opened. "+reason)
		return nil
	}
	run.Status, run.Step, run.Log = "review", 5, append(run.Log, fmt.Sprintf("Opened pull request #%d", pr.Number))
	run.PRNumber, run.PRURL, run.PRSha = pr.Number, pr.URL, pr.Sha
	return nil
}

func title(run store.Run) string {
	t := []rune(fmt.Sprintf("Fix #%d: %s", run.Number, run.Title))
	return string(t[:min(len(t), 250)])
}

func body(run store.Run) string {
	checks := map[string]string{"passed": "The project's checks passed.", "failed": "**The project's checks failed.**", "": "No checks were run."}[run.Checks]
	// The agent's text must not notify people or link to other issues, so "@name" and "#1" are broken up.
	text := strings.NewReplacer("@", "@\u200b", "#", "#\u200b").Replace(run.Message)
	return fmt.Sprintf("%s\n\n%s\n\nFixes #%d\n\nWritten by an AI agent through IssuePilot. Review it before merging.", text, checks, run.Number)
}

func (r *Runner) tell(ctx context.Context, run store.Run) {
	a := store.Alert{UserID: run.UserID, Kind: "stuck", Body: run.Title, IssueID: run.IssueID()}
	switch run.Status {
	case "review":
		a.Kind, a.Title = "ready", "Pull request ready for you to merge"
	case "stuck":
		a.Title = "Agent needs more detail"
	case "fixed":
		a.Title = "Check the agent's changes before they go to GitHub"
	case "failed":
		a.Title = "A run failed"
	}
	if a.Title != "" {
		if err := r.Store.AddAlert(ctx, a); err != nil {
			slog.Error("could not save an alert", "error", err)
		}
	}
	spent, limit, err := r.Store.Spent(ctx, run.UserID)
	if err == nil && limit > 0 && spent >= limit*0.8 {
		now := time.Now()
		r.Store.AlertOnce(ctx, store.Alert{UserID: run.UserID, Kind: "limit", Title: "You have used 80% of your monthly limit", Body: "New runs stop at the limit."},
			time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC))
	}
}

// Merge merges the reviewed version and closes the issue.
func (r *Runner) Merge(ctx context.Context, userID int64, id string) error {
	run, err := r.Store.Run(ctx, userID, id)
	if err != nil {
		return err
	}
	repo, err := r.Store.Repo(ctx, userID, run.Repo)
	if err != nil {
		return err
	}
	if err := r.Store.BeginMerge(ctx, userID, id); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx) // closing the browser must not stop this halfway
	if err := r.GitHub.Merge(ctx, repo, github.PullRequest{Number: run.PRNumber, Sha: run.PRSha}); err != nil {
		r.Store.EndMerge(ctx, id)
		return err
	}
	return r.Merged(ctx, repo, run)
}

// Merged records a merge, wherever it happened.
func (r *Runner) Merged(ctx context.Context, repo store.Repo, run store.Run) error {
	if err := r.Store.Change(ctx, run.UserID, run.ID, "review", "merged", ""); err != nil {
		var refused *store.UserError
		if errors.As(err, &refused) { // the webhook and the button both got here; one of them already did it
			return nil
		}
		return err
	}
	// GitHub closes the issue by itself because of "Fixes #N". Doing it here too makes sure.
	if _, err := r.GitHub.SetOpen(ctx, repo, run.Number, false); err != nil {
		slog.Warn("could not close the issue", "issue", run.IssueID(), "error", err)
	}
	return r.Store.AddAlert(ctx, store.Alert{UserID: run.UserID, Kind: "done", Title: "Issue fixed and closed", Body: run.Title, IssueID: run.IssueID()})
}

// Sync asks GitHub whether the pull request was merged or closed there.
func (r *Runner) Sync(ctx context.Context, userID int64, id string) error {
	run, err := r.Store.Run(ctx, userID, id)
	if err != nil || run.Status != "review" {
		return err
	}
	repo, err := r.Store.Repo(ctx, userID, run.Repo)
	if err != nil {
		return err
	}
	state, err := r.GitHub.PRState(ctx, repo, run.PRNumber)
	if err != nil {
		return err
	}
	return r.PRChanged(ctx, repo, run, state)
}

func (r *Runner) PRChanged(ctx context.Context, repo store.Repo, run store.Run, state string) error {
	switch state {
	case "merged":
		return r.Merged(ctx, repo, run)
	case "closed":
		return r.Store.Change(ctx, run.UserID, run.ID, "review", "discarded", "The pull request was closed on GitHub.")
	}
	return nil
}
