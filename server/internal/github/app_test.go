package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

func TestCheckPatch(t *testing.T) {
	ok := "diff --git a/a.js b/a.js\n--- a/a.js\n+++ b/a.js\n@@ -1 +1 @@\n-a\n+see .github/workflows\n"
	if err := CheckPatch(ok); err != nil {
		t.Fatal(err)
	}
	for name, patch := range map[string]string{
		"empty":     " \n",
		"workflow":  "diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n",
		"upper":     "diff --git a/.GitHub/Workflows/ci.yml b/.GitHub/Workflows/ci.yml\n",
		"rename":    "diff --git a/x b/x\nrename from x\nrename to .github/workflows/x.yml\n",
		"symlink":   "diff --git a/x b/x\nnew file mode 120000\n",
		"submodule": "diff --git a/x b/x\nnew file mode 160000\n",
		"large":     strings.Repeat("+", maxPatch+1),
	} {
		if CheckPatch(patch) == nil {
			t.Error("accepted:", name)
		}
	}
}

func command(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(args, string(out))
	}
	return strings.TrimSpace(string(out))
}

// The fake GitHub answers the calls we make, and a folder on disk plays the repository.
func TestOpenPullRequest(t *testing.T) {
	root := t.TempDir()
	bare, work := filepath.Join(root, "me", "app.git"), filepath.Join(root, "work")
	os.MkdirAll(bare, 0o755)
	os.MkdirAll(work, 0o755)
	command(t, bare, "init", "-q", "--bare", "-b", "main")
	command(t, work, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644)
	command(t, work, "add", "-A")
	command(t, work, "commit", "-qm", "first")
	command(t, work, "push", "-q", bare, "main")

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	var asked []map[string]any
	opened := 0
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("POST /app/installations/5/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, body)
		if strings.Count(r.Header.Get("Authorization"), ".") != 2 {
			w.WriteHeader(401)
		}
		reply(w, map[string]string{"token": "t"})
	})
	mux.HandleFunc("GET /repos/me/app", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"default_branch": "main", "allow_squash_merge": true})
	})
	mux.HandleFunc("GET /repos/me/app/pulls", func(w http.ResponseWriter, _ *http.Request) {
		if opened == 0 {
			reply(w, []any{})
			return
		}
		reply(w, []any{map[string]any{"number": 7, "html_url": "u"}})
	})
	mux.HandleFunc("POST /repos/me/app/pulls", func(w http.ResponseWriter, _ *http.Request) {
		opened++
		reply(w, map[string]any{"number": 7, "html_url": "u"})
	})
	var merge map[string]string
	mux.HandleFunc("PUT /repos/me/app/pulls/7/merge", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&merge)
		reply(w, map[string]any{})
	})
	api := httptest.NewServer(mux)
	defer api.Close()

	app := &App{ID: "1", Key: key, API: api.URL, Web: filepath.ToSlash(root)}
	repo := store.Repo{Name: "me/app", InstallationID: 5}
	patch := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-one\n+two\n"
	ctx := context.Background()
	pr, err := app.OpenPR(ctx, repo, "agent/issue-1-x", "Fix #1", "body", patch)
	if err != nil {
		t.Fatal(err)
	}
	if got := command(t, bare, "show", "agent/issue-1-x:a.txt"); got != "two" || command(t, bare, "rev-parse", "agent/issue-1-x") != pr.Sha || command(t, bare, "show", "main:a.txt") != "one" {
		t.Fatal("wrong content or commit", got)
	}
	// A crash after pushing makes the worker try again: still one pull request.
	if again, err := app.OpenPR(ctx, repo, "agent/issue-1-x", "Fix #1", "body", patch); err != nil || again.Number != 7 || opened != 1 {
		t.Fatal(again, err, opened)
	}
	if err := app.Merge(ctx, repo, pr); err != nil || merge["sha"] != pr.Sha || merge["merge_method"] != "squash" {
		t.Fatal(merge, err)
	}
	if _, err := app.OpenPR(ctx, repo, "agent/issue-2-x", "t", "b", strings.Replace(patch, "-one", "-other", 1)); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatal(err)
	}
	// The agent's own token can only read, and only this repository.
	asked = nil
	app.ReadToken(ctx, repo)
	if got := fmt.Sprint(asked); got != "[map[permissions:map[contents:read] repositories:[app]]]" {
		t.Fatal(got)
	}
}

func TestReadingIssuesAndAccess(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	text := func(pattern, body string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
	}
	text("POST /app/installations/5/access_tokens", `{"token":"t"}`)
	text("POST /graphql", `{"data":{"r0":{"issues":{"totalCount":101,"nodes":[{"number":3,"title":"T","state":"OPEN","createdAt":"2026-01-02T03:04:05Z","authorAssociation":"NONE","author":null,"labels":{"nodes":[{"name":"bug"}]}},{"number":2,"state":"OPEN","createdAt":"2026-01-02T03:04:05Z","authorAssociation":"NONE","author":{"login":"pilot","__typename":"Bot"},"labels":{"nodes":[]}},{"number":1,"state":"OPEN","createdAt":"2026-01-02T03:04:05Z","authorAssociation":"NONE","author":{"login":"pilot","__typename":"User"},"labels":{"nodes":[]}}]}},"r1":null}}`)
	text("GET /repos/me/app/issues", `[{"number":4,"state":"open","title":"new","created_at":"2026-01-03T00:00:00Z","author_association":"OWNER"},{"number":5,"pull_request":{},"created_at":"2026-01-03T00:00:00Z"},{"number":1,"title":"old","created_at":"2025-01-01T00:00:00Z"}]`)
	text("POST /login/oauth/access_token", `{"access_token":"u"}`)
	text("GET /user/installations", `{"installations":[{"id":5}]}`)
	text("GET /user/installations/5/repositories", `{"repositories":[{"full_name":"me/app","private":true,"permissions":{"push":true}},{"full_name":"other/readonly","permissions":{"push":false}}]}`)
	api := httptest.NewServer(mux)
	defer api.Close()
	app := &App{ID: "1", Slug: "pilot", Key: key, API: api.URL, Web: api.URL}
	ctx, repo := context.Background(), store.Repo{Name: "me/app", InstallationID: 5}
	issues, more, err := app.Issues(ctx, []store.Repo{repo, {Name: "me/gone", InstallationID: 5}})
	if err != nil || len(issues) != 3 || issues[0].Trusted || !issues[0].Open || issues[0].Author != "deleted user" || issues[0].Labels[0] != "bug" || !more["me/app"] {
		t.Fatal(issues, more, err)
	}
	// Issues raised inside IssuePilot are written by our App and count as the team's. A person with the same name does not.
	if !issues[1].Trusted || issues[1].Author != "IssuePilot" || issues[2].Trusted {
		t.Fatal(issues[1:])
	}
	text("POST /repos/me/app/issues", `{"number":9,"state":"open","created_at":"2026-01-03T00:00:00Z","author_association":"NONE","user":{"login":"pilot[bot]"}}`)
	if made, err := app.Create(ctx, repo, "t", "b"); err != nil || !made.Trusted {
		t.Fatal(made, err)
	}
	fresh, err := app.OpenSince(ctx, repo, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(fresh) != 1 || fresh[0].Number != 4 || !fresh[0].Trusted {
		t.Fatal(fresh, err)
	}
	repos, err := app.Access(ctx, "code")
	if err != nil || len(repos) != 1 || repos[0].Name != "me/app" || !repos[0].Private {
		t.Fatal(repos, err)
	}
}
