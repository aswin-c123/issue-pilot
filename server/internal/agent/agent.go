// Package agent does the thinking: read the issue, verify it, fix the code, run the checks, and hand back a patch.
// Claude is the real one. Pretend follows a script, so the system can be tried and tested for free.
package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

type Job struct {
	Session      string // set when another worker already started this job
	Repo         string
	Number       int
	Title        string
	Body         string
	Detail       string
	CheckCommand string
	Budget       float64 // US dollars
	ReadToken    func(context.Context) (string, error)
}

type Result struct {
	Clear       bool    `json:"clear"`
	Message     string  `json:"message"`
	Plan        string  `json:"plan"`
	Checks      string  `json:"checks"` // "passed", "failed" or ""
	CheckOutput string  `json:"check_output"`
	Patch       string  `json:"-"`
	Cost        float64 `json:"-"`
}

// Progress is called while the agent works. An error means: stop, this run is no longer yours.
type Progress struct {
	Session func(id string) error
	Step    func(step int) error
	Log     func(line string) error
	Cost    func(total float64) error
}

type Agent interface {
	Work(ctx context.Context, job Job, p Progress) (Result, error)
	// Close ends the session, deletes its history, and returns the final cost if it is known.
	Close(ctx context.Context, session string) (cost float64, err error)
}

// Pretend acts out a run in a few seconds. Its session ID holds the start time, so a new worker can carry on where the last one was.
type Pretend struct{ Pace time.Duration }

const pretendPatch = `diff --git a/src/example.js b/src/example.js
--- a/src/example.js
+++ b/src/example.js
@@ -1,3 +1,3 @@
 export function total(items, discount) {
-  return sum(items);
+  return sum(items) * (1 - discount);
 }
`

func (a Pretend) Work(ctx context.Context, job Job, p Progress) (Result, error) {
	vague := strings.TrimSpace(job.Body+job.Detail) == ""
	scenes := []struct {
		step int
		cost float64
		log  string
	}{{0, 0, "Downloaded the latest code"}, {1, 0.04, "Read src/example.js"}, {1, 0.09, "Verified the issue and made a plan"}, {2, 0.18, "Edited src/example.js"}, {3, 0.27, "Ran the checks: all passed"}}

	from := 0
	var started int64
	if n, _ := fmt.Sscanf(job.Session, "pretend-%d", &started); n == 1 {
		from = min(int(time.Since(time.UnixMilli(started))/a.Pace), len(scenes)-1)
		if err := p.Log("Another worker carried on with this run"); err != nil {
			return Result{}, err
		}
	} else if err := p.Session(fmt.Sprintf("pretend-%d", time.Now().UnixMilli())); err != nil {
		return Result{}, err
	}
	for i, s := range scenes[from:] {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(a.Pace):
		}
		if vague && from+i == 2 {
			return Result{Message: "The issue does not say what is wrong. Which page is it, and what should happen instead?", Cost: s.cost}, nil
		}
		for _, err := range []error{p.Step(s.step), p.Cost(s.cost), p.Log(s.log)} {
			if err != nil {
				return Result{}, err
			}
		}
	}
	return Result{Clear: true, Message: "The total now includes the discount. This is a pretend fix with sample code.", Plan: "Apply the discount in total().", Checks: "passed", Patch: pretendPatch, Cost: 0.31}, nil
}

func (Pretend) Close(context.Context, string) (float64, error) { return 0, nil }

// Off is used when GitHub is connected but Claude is not set up yet.
type Off struct{}

func (Off) Work(context.Context, Job, Progress) (Result, error) {
	return Result{}, store.Refuse(503, "Claude is not set up on this server yet. Ask your admin to add an API key.")
}

func (Off) Close(context.Context, string) (float64, error) { return 0, nil }
