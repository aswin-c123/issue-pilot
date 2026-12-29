package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// A fake Claude that answers in the documented shapes. It proves our side of the conversation, not Claude's.
type fake struct {
	created, sent []string
	events        []string // appear after the message is sent
	result, patch string
	deleted       bool
	broken        int // this many event requests fail first
}

func (f *fake) start(t *testing.T) Claude {
	mux := http.NewServeMux()
	body := func(r *http.Request) string {
		var v any
		json.NewDecoder(r.Body).Decode(&v)
		text, _ := json.Marshal(v)
		return string(text)
	}
	session := `{"id":"sesn_1","type":"session","status":"idle","usage":{"list_cost":{"amount":"42","currency":"USD"}}}`
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		f.created = append(f.created, body(r))
		fmt.Fprint(w, session)
	})
	mux.HandleFunc("GET /v1/sessions/sesn_1", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, session) })
	mux.HandleFunc("DELETE /v1/sessions/sesn_1", func(w http.ResponseWriter, _ *http.Request) { f.deleted = true; fmt.Fprint(w, `{"id":"sesn_1"}`) })
	mux.HandleFunc("POST /v1/sessions/sesn_1/events", func(w http.ResponseWriter, r *http.Request) {
		f.sent = append(f.sent, body(r))
		fmt.Fprint(w, `{"data":[]}`)
	})
	mux.HandleFunc("GET /v1/sessions/sesn_1/events", func(w http.ResponseWriter, _ *http.Request) {
		if f.broken > 0 {
			f.broken--
			w.WriteHeader(400)
			return
		}
		list := []string{`{"id":"e0","type":"session.status_idle","processed_at":"2026-01-01T00:00:00Z","stop_reason":{"type":"end_turn"}}`}
		if len(f.sent) > 0 {
			list = append(list, f.events...)
		}
		fmt.Fprintf(w, `{"data":[%s],"next_page":null}`, strings.Join(list, ","))
	})
	mux.HandleFunc("GET /v1/files", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope_id") != "sesn_1" {
			t.Error("asked for files outside this session")
		}
		list := []string{}
		if f.result != "" {
			list = append(list, `{"id":"file_r","type":"file","filename":"result.json","downloadable":true}`)
		}
		if f.patch != "" {
			list = append(list, `{"id":"file_p","type":"file","filename":"change.patch","downloadable":true}`)
		}
		fmt.Fprintf(w, `{"data":[%s],"next_page":null}`, strings.Join(list, ","))
	})
	mux.HandleFunc("GET /v1/files/file_r/content", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, f.result) })
	mux.HandleFunc("GET /v1/files/file_p/content", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, f.patch) })
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/content") {
			w.Header().Set("Content-Type", "application/json")
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return Claude{Client: anthropic.NewClient(option.WithAPIKey("fake"), option.WithBaseURL(s.URL), option.WithMaxRetries(0)), AgentID: "agent_1", EnvID: "env_1",
		Poll: 5 * time.Millisecond, FileWait: 50 * time.Millisecond, RepositoryBaseHost: "https://github.com"}
}

func event(id int, rest string) string {
	return fmt.Sprintf(`{"id":"e%d","processed_at":"2026-01-01T00:00:%02dZ",%s}`, id, id, rest)
}

type record struct {
	session string
	steps   []int
	log     []string
}

func (r *record) progress() Progress {
	return Progress{Session: func(id string) error { r.session = id; return nil }, Step: func(n int) error { r.steps = append(r.steps, n); return nil },
		Log: func(s string) error { r.log = append(r.log, s); return nil }, Cost: func(float64) error { return nil }}
}

func job(session string) Job {
	return Job{Session: session, Repo: "me/app", Number: 1, Title: "Bug", Body: "Text", Budget: 2, ReadToken: func(context.Context) (string, error) { return "read-only", nil }}
}

func TestClaudeRun(t *testing.T) {
	f := &fake{broken: 1, patch: "the patch", result: `{"clear":true,"message":"Done","checks":"passed"}`, events: []string{
		event(1, `"type":"user.message","content":[]`), event(2, `"type":"session.status_running"`),
		event(3, `"type":"agent.tool_use","name":"read","input":{"file_path":"/workspace/repo/a.js"}`),
		event(4, `"type":"agent.tool_use","name":"edit","input":{"file_path":"/workspace/repo/a.js"}`),
		event(5, `"type":"agent.tool_use","name":"bash","input":{"command":"npm test"},"evaluated_permission":"ask"`),
		event(6, `"type":"session.status_idle","stop_reason":{"type":"requires_action"}`), event(7, `"type":"session.status_running"`),
		event(8, `"type":"session.status_idle","stop_reason":{"type":"end_turn"}`)}}
	c, seen := f.start(t), &record{}
	r, err := c.Work(context.Background(), job(""), seen.progress())
	if err != nil {
		t.Fatal(err)
	}
	if !r.Clear || r.Patch != "the patch" || r.Cost != 0.42 || seen.session != "sesn_1" || fmt.Sprint(seen.steps) != "[1 2 3]" || fmt.Sprint(seen.log) != "[Read a.js Edited a.js Ran: npm test]" {
		t.Fatal(r, seen)
	}
	if len(f.created) != 1 || !strings.Contains(f.created[0], `"amount":"200"`) || !strings.Contains(f.created[0], `"authorization_token":"read-only"`) {
		t.Fatal(f.created)
	}
	if len(f.sent) != 2 || !strings.Contains(f.sent[1], `"deny"`) { // the task, then a refusal of the call that asked for permission
		t.Fatal(f.sent)
	}
	if cost, err := c.Close(context.Background(), "sesn_1"); err != nil || cost != 0.42 || !f.deleted {
		t.Fatal(cost, err)
	}
}

func TestClaudeReconnects(t *testing.T) {
	f := &fake{result: `{"clear":false,"message":"Which page?"}`, sent: []string{"by the first worker"},
		events: []string{event(1, `"type":"user.message","content":[]`), event(2, `"type":"session.status_idle","stop_reason":{"type":"end_turn"}`)}}
	r, err := f.start(t).Work(context.Background(), job("sesn_1"), (&record{}).progress())
	if err != nil || r.Clear || r.Message != "Which page?" || len(f.created) != 0 || len(f.sent) != 1 {
		t.Fatal(r, err, "sessions", len(f.created), "messages", len(f.sent))
	}
}

func TestClaudeEndsBadly(t *testing.T) {
	for reason, want := range map[string]string{"budget_reached": "spending limit", "retries_exhausted": "could not finish", "refusal": "declined", "end_turn": "usable answer"} {
		f := &fake{events: []string{event(1, `"type":"session.status_idle","stop_reason":{"type":"`+reason+`"}`)}}
		if _, err := f.start(t).Work(context.Background(), job(""), (&record{}).progress()); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(reason, err)
		}
	}
}
