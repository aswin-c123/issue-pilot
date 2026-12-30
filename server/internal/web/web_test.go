package web

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/aswin-c123/issue-pilot/server/internal/agent"
	"github.com/aswin-c123/issue-pilot/server/internal/auth"
	"github.com/aswin-c123/issue-pilot/server/internal/github"
	"github.com/aswin-c123/issue-pilot/server/internal/queue"
	"github.com/aswin-c123/issue-pilot/server/internal/runner"
	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

// These tests use the real Postgres and Redis from docker-compose.yml, and pretend versions of GitHub and Claude.
// Every test gets its own new database and its own Redis number.

const password = "a long pass phrase 1"

var redisNumber atomic.Int32

// scripted is an agent whose behaviour each test decides.
type scripted struct {
	sessions, resumed, closed atomic.Int32
	work                      func(ctx context.Context, job agent.Job, p agent.Progress) (agent.Result, error)
}

var good = agent.Result{Clear: true, Message: "Fixed it, @someone see #9", Checks: "passed", Patch: "diff --git a/a.js b/a.js\n--- a/a.js\n+++ b/a.js\n@@ -1 +1 @@\n-a\n+b\n", Cost: 0.5}

func (a *scripted) Work(ctx context.Context, job agent.Job, p agent.Progress) (agent.Result, error) {
	if job.Session != "" {
		a.resumed.Add(1)
	} else if err := p.Session(fmt.Sprintf("s%d", a.sessions.Add(1))); err != nil {
		return agent.Result{}, err
	}
	if a.work == nil {
		return good, nil
	}
	return a.work(ctx, job, p)
}
func (a *scripted) Close(context.Context, string) (float64, error) { a.closed.Add(1); return 0, nil }

type world struct {
	t      *testing.T
	db     *store.Store
	sql    *pgx.Conn
	redis  *redis.Client
	runner *runner.Runner
	github *github.Sample
	agent  *scripted
	server *Server
	http   *httptest.Server
}

func newWorld(t *testing.T) *world {
	t.Parallel()
	ctx := context.Background()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = "postgres://pilot:pilot-dev-only@127.0.0.1:5433"
	}
	redisHost := os.Getenv("TEST_REDIS")
	if redisHost == "" {
		redisHost = "127.0.0.1:6380"
	}
	main, err := pgx.Connect(ctx, base+"/pilot")
	if err != nil {
		t.Fatal("start the databases first: docker compose up -d: ", err)
	}
	number := redisNumber.Add(1)
	name := fmt.Sprintf("test_%d_%d", time.Now().UnixNano(), number)
	if _, err := main.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, github: github.NewSample(), agent: &scripted{}}
	w.redis = redis.NewClient(&redis.Options{Addr: redisHost, DB: int(number)}) // number 0 is the development queue
	w.redis.FlushDB(ctx)
	if w.db, err = store.Open(ctx, base+"/"+name); err != nil {
		t.Fatal(err)
	}
	if w.sql, err = pgx.Connect(ctx, base+"/"+name); err != nil {
		t.Fatal(err)
	}
	w.runner = &runner.Runner{Store: w.db, Queue: queue.Queue{Redis: w.redis}, GitHub: w.github, Agent: w.agent, Places: 3,
		Beat: 20 * time.Millisecond, Stale: 2 * time.Second, Check: 100 * time.Millisecond, MaxTime: time.Minute}
	w.server = &Server{Store: w.db, Runner: w.runner, Limiter: auth.Limiter{Redis: w.redis}, Screens: t.TempDir()}
	w.http = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { w.server.Handler().ServeHTTP(rw, r) }))
	w.server.PublicURL, _ = url.Parse(w.http.URL)
	t.Cleanup(func() {
		w.http.Close()
		w.sql.Close(ctx)
		w.db.Close()
		w.redis.FlushDB(ctx)
		w.redis.Close()
		main.Exec(ctx, "drop database "+name+" with (force)")
		main.Close(ctx)
	})
	return w
}

// start runs the workers. The returned function closes them the way a server restart does.
func (w *world) start() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.runner.Start(ctx); close(done) }()
	stop = func() { cancel(); <-done }
	w.t.Cleanup(stop)
	return stop
}

type person struct {
	w      *world
	client *http.Client
	id     int64
}

func (w *world) browser() *person {
	jar, _ := cookiejar.New(nil)
	return &person{w: w, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *person) send(method, path string, body any, headers ...string) (int, map[string]any) {
	p.w.t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, p.w.http.URL+path, bytes.NewReader(data))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := p.client.Do(req)
	if err != nil {
		p.w.t.Fatal(err)
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	json.Unmarshal(text, &out)
	return res.StatusCode, out
}

func (p *person) must(status int, method, path string, body any) map[string]any {
	p.w.t.Helper()
	got, out := p.send(method, path, body)
	if got != status {
		p.w.t.Fatalf("%s %s: got %d %v, want %d", method, path, got, out, status)
	}
	return out
}

func (w *world) invite(role string, limit float64) string {
	token, hash := auth.NewToken()
	if err := w.db.CreateInvite(context.Background(), store.Invite{Name: "x", Role: role, MonthlyLimit: limit, ExpiresAt: time.Now().Add(time.Hour)}, hash); err != nil {
		w.t.Fatal(err)
	}
	return token
}

// join makes a signed-in person with the given repositories.
func (w *world) join(name, role string, limit float64, repos ...string) *person {
	w.t.Helper()
	p := w.browser()
	p.must(200, "POST", "/api/invite/use", map[string]string{"token": w.invite(role, limit), "username": name, "password": password})
	u, _, _ := w.db.UserByName(context.Background(), name)
	p.id = u.ID
	list := []store.Repo{}
	for _, r := range repos {
		list = append(list, store.Repo{Name: r, InstallationID: 1})
	}
	if _, err := w.db.ConnectRepos(context.Background(), u.ID, list); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (p *person) run(number int) map[string]any {
	for _, r := range p.must(200, "GET", "/api/runs", nil)["runs"].([]any) {
		if r := r.(map[string]any); r["number"] == float64(number) {
			return r
		}
	}
	return nil
}

func (p *person) wait(number int, status string) map[string]any {
	p.w.t.Helper()
	var r map[string]any
	for range 400 {
		if r = p.run(number); r != nil && r["status"] == status {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.w.t.Fatalf("run %d never became %s: %v", number, status, r)
	return nil
}

const shop, weather = "sample/shop-website", "sample/weather-app"

func start(repo string, number int) map[string]any {
	return map[string]any{"repo": repo, "number": number}
}

func TestAccounts(t *testing.T) {
	w := newWorld(t)
	token := w.invite("member", 10)
	p := w.browser()
	p.must(400, "POST", "/api/invite/use", map[string]string{"token": token, "username": "meera", "password": "short"})
	p.must(400, "POST", "/api/invite/use", map[string]string{"token": token, "username": "meera", "password": "meera meera meera"})
	p.must(410, "POST", "/api/invite/use", map[string]string{"token": "wrong", "username": "meera", "password": password})
	p.must(200, "POST", "/api/invite/use", map[string]string{"token": token, "username": "meera", "password": password})
	p.must(410, "POST", "/api/invite/use", map[string]string{"token": token, "username": "other", "password": password})
	me := p.must(200, "GET", "/api/me", nil)
	if me["username"] != "meera" || me["PasswordHash"] != nil || me["passwordHash"] != nil {
		t.Fatal(me)
	}
	w.browser().must(409, "POST", "/api/invite/use", map[string]string{"token": w.invite("member", 1), "username": "MEERA", "password": password})

	other := w.browser()
	other.must(401, "GET", "/api/me", nil)
	_, a := other.send("POST", "/api/login", map[string]string{"username": "meera", "password": "not the password"})
	_, b := other.send("POST", "/api/login", map[string]string{"username": "nobody", "password": "not the password"})
	if a["error"] != b["error"] {
		t.Fatal("the answer shows which usernames exist")
	}
	other.must(200, "POST", "/api/login", map[string]string{"username": "Meera", "password": password})
	for _, path := range []string{"/api/people"} {
		other.must(403, "GET", path, nil)
	}
	other.must(403, "PATCH", "/api/settings", map[string]any{"runLimit": 9})

	// A new password signs out every other device.
	other.must(400, "POST", "/api/password", map[string]string{"old": "wrong", "new": "another long phrase"})
	other.must(200, "POST", "/api/password", map[string]string{"old": password, "new": "another long phrase"})
	other.must(200, "GET", "/api/me", nil)
	p.must(401, "GET", "/api/me", nil)
	other.must(200, "POST", "/api/logout", nil)
	other.must(401, "GET", "/api/me", nil)
}

func TestLoginLimit(t *testing.T) {
	w := newWorld(t)
	w.join("meera", "member", 10)
	p := w.browser()
	for range 10 {
		p.must(401, "POST", "/api/login", map[string]string{"username": "meera", "password": "not the password"})
	}
	p.must(429, "POST", "/api/login", map[string]string{"username": "meera", "password": password})
}

func TestAdmin(t *testing.T) {
	w := newWorld(t)
	boss := w.join("boss", "admin", 60)
	meera := w.join("meera", "member", 10, shop)
	link := boss.must(200, "POST", "/api/invites", map[string]any{"name": "Rahul", "monthlyLimit": 5})["link"].(string)
	_, token, _ := strings.Cut(link, "#")
	if got := w.browser().must(200, "POST", "/api/invite/check", map[string]string{"token": token}); got["name"] != "Rahul" {
		t.Fatal(got)
	}
	// A reset link signs the person out and works for the same account.
	link = boss.must(200, "POST", "/api/people/reset", map[string]string{"username": "meera"})["link"].(string)
	_, token, _ = strings.Cut(link, "#")
	w.browser().must(200, "POST", "/api/invite/use", map[string]string{"token": token, "password": "a brand new phrase"})
	meera.must(401, "GET", "/api/me", nil)
	meera.must(200, "POST", "/api/login", map[string]string{"username": "meera", "password": "a brand new phrase"})
	// Turning an account off ends its sessions. An admin cannot be turned off.
	boss.must(200, "PATCH", "/api/people", map[string]any{"username": "meera", "monthlyLimit": 10, "disabled": true})
	meera.must(401, "GET", "/api/me", nil)
	meera.must(401, "POST", "/api/login", map[string]string{"username": "meera", "password": "a brand new phrase"})
	boss.must(400, "PATCH", "/api/people", map[string]any{"username": "boss", "monthlyLimit": 10, "disabled": true})
}

func TestOtherWebsitesAreRefused(t *testing.T) {
	w := newWorld(t)
	p := w.join("meera", "member", 10, shop)
	for _, h := range [][]string{{"Origin", "https://evil.example"}, {"Sec-Fetch-Site", "cross-site"}} {
		if status, _ := p.send("POST", "/api/runs", start(shop, 31), h...); status != 403 {
			t.Fatal(h, status)
		}
	}
	req, _ := http.NewRequest("GET", w.http.URL+"/api/me", nil)
	req.Host = "evil.example"
	res, err := p.client.Do(req)
	if err != nil || res.StatusCode != 403 {
		t.Fatal("wrong host was answered", res.StatusCode, err)
	}
	res, _ = p.client.Get(w.http.URL + "/..%2f..%2fgo.mod")
	if res.StatusCode == 200 {
		t.Fatal("served a file outside the screens folder")
	}
}

func TestPeopleCannotSeeEachOther(t *testing.T) {
	w := newWorld(t)
	w.start()
	a, b := w.join("meera", "member", 10, shop), w.join("rahul", "member", 10, weather)
	id := a.must(200, "POST", "/api/runs", start(shop, 31))["id"]
	a.wait(31, "review")
	b.must(404, "POST", "/api/runs", start(shop, 28))
	b.must(404, "POST", "/api/issues", map[string]string{"repo": shop, "title": "x"})
	b.must(404, "PATCH", "/api/issues", map[string]any{"repo": shop, "number": 31, "open": false})
	b.must(404, "PATCH", "/api/repos", map[string]any{"name": shop, "who": "team", "maxPerDay": 1})
	for action, want := range map[string]int{"merge": 404, "sync": 404, "stop": 409, "discard": 409, "submit": 409} {
		b.must(want, "PATCH", "/api/runs", map[string]any{"id": id, "action": action})
	}
	if n := len(b.must(200, "GET", "/api/runs", nil)["runs"].([]any)) + len(b.must(200, "GET", "/api/alerts", nil)["alerts"].([]any)); n != 0 {
		t.Fatal("rahul sees meera's data")
	}
	for _, i := range b.must(200, "GET", "/api/issues", nil)["issues"].([]any) {
		if i.(map[string]any)["repo"] != weather {
			t.Fatal(i)
		}
	}
	if taken, _ := w.db.ConnectRepos(context.Background(), b.id, []store.Repo{{Name: shop}}); len(taken) != 1 {
		t.Fatal("rahul took over meera's repository")
	}
}

func TestRunMergeAndDashboard(t *testing.T) {
	w := newWorld(t)
	w.start()
	p := w.join("meera", "member", 10, shop)
	p.must(200, "POST", "/api/runs", start(shop, 28))
	r := p.wait(28, "review")
	if r["cost"] != 0.5 || r["step"] != 5.0 || r["pr"] == nil || w.agent.closed.Load() != 1 {
		t.Fatal(r, w.agent.closed.Load())
	}
	p.must(409, "POST", "/api/runs", start(shop, 28)) // it waits for a merge
	var wg sync.WaitGroup
	for range 5 { // impatient clicking
		wg.Go(func() { p.send("PATCH", "/api/runs", map[string]any{"id": r["id"], "action": "merge"}) })
	}
	wg.Wait()
	p.wait(28, "merged")
	if i, _ := w.github.Issue(context.Background(), store.Repo{Name: shop}, 28); i.Open {
		t.Fatal("the issue is still open")
	}
	done := 0
	for _, a := range p.must(200, "GET", "/api/alerts", nil)["alerts"].([]any) {
		if a.(map[string]any)["kind"] == "done" {
			done++
		}
	}
	if done != 1 {
		t.Fatal("wanted one alert about the merge, got", done)
	}
	d := p.must(200, "GET", "/api/dashboard?days=7&zone=Asia/Kolkata", nil)
	days := d["days"].([]any)
	if last := days[len(days)-1].(map[string]any); len(days) != 7 || last["opened"] != 1.0 || d["spent"] != 0.5 || d["typicalMinutes"] == nil {
		t.Fatal(d)
	}
}

func TestQueueRunsThreeAtATime(t *testing.T) {
	w := newWorld(t)
	var now, most atomic.Int32
	gate := make(chan struct{})
	w.agent.work = func(ctx context.Context, _ agent.Job, _ agent.Progress) (agent.Result, error) {
		n := now.Add(1)
		defer now.Add(-1) // also when the run is stopped
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return agent.Result{}, ctx.Err()
		}
		return good, nil
	}
	w.start()
	p := w.join("meera", "member", 100, shop, weather)
	p.must(200, "POST", "/api/runs", start(shop, 31))
	p.wait(31, "running")
	for _, n := range []int{28, 24} {
		p.must(200, "POST", "/api/runs", start(shop, n))
	}
	p.wait(24, "running")
	p.must(200, "POST", "/api/runs", start(weather, 19))
	fifth := p.must(200, "POST", "/api/runs", start(weather, 17))
	if fifth["status"] != "queued" || fifth["position"] != 2.0 {
		t.Fatal(fifth)
	}
	p.must(200, "PATCH", "/api/runs", map[string]any{"id": p.run(19)["id"], "action": "stop"}) // leaves the queue at once
	p.wait(19, "stopped")
	if p.run(17)["position"] != 1.0 {
		t.Fatal("the queue did not move up")
	}
	p.must(200, "PATCH", "/api/runs", map[string]any{"id": p.run(24)["id"], "action": "stop"}) // stops a working one
	if r := p.wait(24, "stopped"); r["message"] != "You stopped this run." {
		t.Fatal(r)
	}
	p.wait(17, "running")
	close(gate)
	for _, n := range []int{31, 28, 17} {
		p.wait(n, "review")
	}
	if most.Load() != 3 {
		t.Fatal("most at once:", most.Load())
	}
}

func TestLimitsHoldUnderPressure(t *testing.T) {
	w := newWorld(t) // no workers, so every run stays in the queue
	p := w.join("meera", "member", 5, shop)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if status, _ := p.send("POST", "/api/runs", start(shop, 31)); status == 200 {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatal("the same issue started", ok.Load(), "times")
	}
	p.must(200, "POST", "/api/runs", start(shop, 28)) // $4 of $5 is now promised
	p.must(402, "POST", "/api/runs", start(shop, 24))
}

func TestUnclearFailedAndUnsafeResults(t *testing.T) {
	w := newWorld(t)
	w.agent.work = func(_ context.Context, job agent.Job, _ agent.Progress) (agent.Result, error) {
		r := good
		switch job.Number {
		case 31:
			return agent.Result{Message: "Which page?", Cost: 0.1}, nil
		case 28:
			r.Checks, r.CheckOutput = "failed", "total was 3"
		case 24:
			r.Patch = "diff --git a/.github/workflows/x.yml b/.github/workflows/x.yml\n"
		case 25:
			return agent.Result{}, errors.New("secret internal detail")
		}
		return r, nil
	}
	w.start()
	p := w.join("meera", "member", 100, shop)
	for _, n := range []int{31, 28, 24, 25} {
		p.must(200, "POST", "/api/runs", start(shop, n))
	}
	p.wait(31, "stuck")
	if r := p.wait(24, "failed"); !strings.Contains(r["message"].(string), "workflow") {
		t.Fatal(r)
	}
	if r := p.wait(25, "failed"); strings.Contains(r["message"].(string), "secret") {
		t.Fatal(r)
	}
	r := p.wait(28, "fixed") // failed checks never open a pull request by themselves
	if r["pr"] != nil {
		t.Fatal(r)
	}
	sessions := w.agent.sessions.Load()
	p.must(200, "PATCH", "/api/runs", map[string]any{"id": r["id"], "action": "submit"})
	p.wait(28, "review")
	if w.agent.sessions.Load() != sessions {
		t.Fatal("opening the pull request paid for the agent again")
	}
}

func TestRestartContinuesTheSameSession(t *testing.T) {
	w := newWorld(t)
	started := make(chan struct{}, 9)
	var finish atomic.Bool
	w.agent.work = func(ctx context.Context, _ agent.Job, _ agent.Progress) (agent.Result, error) {
		started <- struct{}{}
		if finish.Load() {
			return good, nil
		}
		<-ctx.Done()
		return agent.Result{}, ctx.Err()
	}
	stop := w.start()
	p := w.join("meera", "member", 10, shop)
	p.must(200, "POST", "/api/runs", start(shop, 31))
	<-started
	stop() // the server closes in the middle of the run
	if p.run(31)["status"] != "running" || w.agent.closed.Load() != 0 {
		t.Fatal("closing the server ended the run")
	}
	finish.Store(true)
	w.start()
	p.wait(31, "review")
	if w.agent.sessions.Load() != 1 || w.agent.resumed.Load() != 1 {
		t.Fatal("sessions", w.agent.sessions.Load(), "resumed", w.agent.resumed.Load())
	}
}

// Nothing that was already paid for may be lost because a lot of time passed.
func TestOldRunsStillFinish(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	unchecked := good
	unchecked.Checks = "failed"
	w.agent.work = func(_ context.Context, job agent.Job, _ agent.Progress) (agent.Result, error) {
		if job.Number == 31 {
			return unchecked, nil
		}
		return good, nil
	}
	p := w.join("meera", "member", 10, shop)
	stop := w.start()
	p.must(200, "POST", "/api/runs", start(shop, 31))
	id := p.wait(31, "fixed")["id"]
	stop()
	w.sql.Exec(ctx, `update runs set started_at = now() - interval '2 hours'`)

	// The server was down for two hours in the middle of this one.
	other := p.must(200, "POST", "/api/runs", start(shop, 28))["id"].(string)
	w.db.Claim(ctx, other, "gone", time.Minute)
	w.sql.Exec(ctx, `update runs set session_id='old', beat_at=null, started_at = now() - interval '2 hours' where id::text=$1`, other)

	w.start()
	p.must(200, "PATCH", "/api/runs", map[string]any{"id": id, "action": "submit"}) // pressed two hours later
	p.wait(31, "review")
	p.wait(28, "review")
	if w.agent.sessions.Load() != 1 || w.agent.resumed.Load() != 1 {
		t.Fatal("paid again: sessions", w.agent.sessions.Load(), "resumed", w.agent.resumed.Load())
	}
}

func TestPlacesAreShared(t *testing.T) {
	w := newWorld(t)
	gate := make(chan struct{})
	w.agent.work = func(ctx context.Context, _ agent.Job, _ agent.Progress) (agent.Result, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return good, ctx.Err()
	}
	w.start()
	a, b := w.join("meera", "member", 100, shop), w.join("rahul", "member", 100, weather)
	for _, n := range []int{31, 28, 24} {
		a.must(200, "POST", "/api/runs", start(shop, n))
	}
	for _, n := range []int{31, 28, 24} {
		a.wait(n, "running")
	}
	if r := b.must(200, "POST", "/api/runs", start(weather, 19)); r["status"] != "queued" {
		t.Fatal(r)
	}
	if d := b.must(200, "GET", "/api/dashboard?days=7", nil); d["busy"] != 3.0 || d["places"] != 3.0 {
		t.Fatal("rahul is told that places are free:", d["busy"], d["places"])
	}
	close(gate)
	b.wait(19, "review")
}

func TestCrashedWorkerIsReplaced(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	p := w.join("meera", "member", 10, shop)
	id := p.must(200, "POST", "/api/runs", start(shop, 31))["id"].(string)
	run, ok, err := w.db.Claim(ctx, id, "dead worker", time.Minute) // takes the run and is never heard from again
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, again, _ := w.db.Claim(ctx, id, "eager worker", time.Minute); again {
		t.Fatal("two workers hold the same run")
	}
	w.redis.FlushDB(ctx) // and Redis lost the queue too
	w.start()
	p.wait(31, "review")
	run.Status = "failed" // the dead worker wakes up and tries to write
	if held, _ := w.db.Save(ctx, run, "dead worker"); held || p.run(31)["status"] != "review" {
		t.Fatal("the old worker could still write")
	}
}

func TestAutomaticRuns(t *testing.T) {
	w := newWorld(t)
	w.server.App = &github.App{WebhookSecret: "hook secret"}
	p := w.join("boss", "admin", 60, shop)
	number, delivery := 100, 0
	hook := func(event, body, id, secret string) int {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		status, _ := w.browser().hook(event, body, id, "sha256="+hex.EncodeToString(mac.Sum(nil)))
		return status
	}
	issue := func(action, association, label string) int {
		number++
		delivery++
		body := fmt.Sprintf(`{"action":%q,"repository":{"full_name":%q},"issue":{"number":%d,"title":"T","state":"open","author_association":%q,"labels":[{"name":%q}]}}`, action, shop, number, association, label)
		if status := hook("issues", body, fmt.Sprint("d", delivery), "hook secret"); status != 204 {
			t.Fatal(status)
		}
		if status := hook("issues", body, fmt.Sprint("d", delivery), "hook secret"); status != 204 { // GitHub sends it twice
			t.Fatal(status)
		}
		return number
	}
	count := func() int { return len(p.must(200, "GET", "/api/runs", nil)["runs"].([]any)) }
	expect := func(why string, want int) {
		t.Helper()
		if got := count(); got != want {
			t.Fatalf("%s: %d runs, want %d", why, got, want)
		}
	}
	issue("opened", "OWNER", "")
	expect("automatic runs start switched off", 0)

	choices := map[string]any{"name": shop, "auto": true, "who": "team", "maxPerDay": 3}
	p.must(200, "PATCH", "/api/repos", choices)
	if status := hook("issues", `{}`, "bad", "wrong secret"); status != 401 {
		t.Fatal("accepted a wrong signature", status)
	}
	n := issue("opened", "OWNER", "")
	expect("the owner's issue", 1)
	if r := p.run(n); r["auto"] != true || r["status"] != "queued" {
		t.Fatal(r)
	}
	issue("opened", "NONE", "")
	expect("a stranger's issue", 1)
	issue("labeled", "NONE", "agent")
	expect("a stranger's issue after the team labelled it", 2)

	p.must(200, "PATCH", "/api/settings", map[string]any{"auto": false})
	issue("opened", "OWNER", "")
	expect("the main switch is off", 2)
	p.must(200, "PATCH", "/api/settings", map[string]any{"auto": true})
	choices["who"] = "label"
	p.must(200, "PATCH", "/api/repos", choices)
	issue("opened", "OWNER", "")
	expect("only labelled issues", 2)
	choices["who"] = "team"
	p.must(200, "PATCH", "/api/repos", choices)
	issue("opened", "MEMBER", "")
	issue("opened", "MEMBER", "")
	expect("the daily limit", 3)
	alerts := p.must(200, "GET", "/api/alerts", nil)["alerts"].([]any)
	if len(alerts) != 1 || !strings.Contains(alerts[0].(map[string]any)["title"].(string), "Daily limit") {
		t.Fatal(alerts)
	}

	// Merging on GitHub itself is noticed, and removing the App disconnects the repository.
	w.start()
	r := p.wait(n, "failed") // the pretend GitHub has no issue with this number
	w.sql.Exec(context.Background(), `update runs set status='review', pr_number=77 where id::text=$1`, r["id"])
	if s := hook("pull_request", fmt.Sprintf(`{"action":"closed","pull_request":{"number":77,"merged":true},"repository":{"full_name":%q}}`, shop), "pr", "hook secret"); s != 204 {
		t.Fatal(s)
	}
	p.wait(n, "merged")
	hook("installation", `{"action":"deleted","installation":{"id":1}}`, "gone", "hook secret")
	if repos := p.must(200, "GET", "/api/repos", nil)["repos"].([]any); len(repos) != 0 {
		t.Fatal(repos)
	}
}

func (p *person) hook(event, body, id, signature string) (int, error) {
	req, _ := http.NewRequest("POST", p.w.http.URL+"/webhooks/github", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", id)
	req.Header.Set("X-Hub-Signature-256", signature)
	res, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

func TestMissedWebhookIsCaughtUp(t *testing.T) {
	w := newWorld(t)
	p := w.join("meera", "member", 10, shop)
	p.must(200, "PATCH", "/api/repos", map[string]any{"name": shop, "auto": true, "who": "team", "maxPerDay": 3})
	n := int(p.must(200, "POST", "/api/issues", map[string]string{"repo": shop, "title": "New bug", "body": "Text"})["number"].(float64)) // no webhook arrives
	w.start()
	p.wait(n, "review")
	if runs := p.must(200, "GET", "/api/runs", nil)["runs"].([]any); len(runs) != 1 {
		t.Fatal("older issues started too:", len(runs))
	}
}

// On Vercel nothing works between requests. Short slices must carry a long run through, in one Claude session.
func TestSlices(t *testing.T) {
	w := newWorld(t)
	var tries, slicesDone atomic.Int32
	w.agent.work = func(ctx context.Context, _ agent.Job, p agent.Progress) (agent.Result, error) {
		if err := p.Log("Read a.js"); err != nil { // like Claude, every continued session is told from the beginning
			return agent.Result{}, err
		}
		if tries.Add(1) >= 4 {
			return good, nil
		}
		p.Step(3)
		<-ctx.Done()
		return agent.Result{}, ctx.Err()
	}
	w.runner.Places = 1 // idle workers wait five seconds for more work, which would make this test slow
	w.server.WorkSecret = "slice secret"
	w.server.Slice = func() { w.runner.Slice(context.Background(), 300*time.Millisecond); slicesDone.Add(1) }
	ask := func(secret string) int {
		req, _ := http.NewRequest("POST", w.http.URL+"/internal/work", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	w.runner.Wake = func(ctx context.Context) {
		if !w.runner.Queue.Locked(ctx) {
			ask("slice secret")
		}
	}
	if ask("wrong") != 401 || ask("") != 401 || slicesDone.Load() != 0 {
		t.Fatal("a stranger could start work")
	}
	p := w.join("meera", "member", 10, shop)
	p.must(200, "POST", "/api/runs", start(shop, 31)) // starts the first slice; every slice starts the next
	r := p.wait(31, "review")
	if w.agent.sessions.Load() != 1 || w.agent.resumed.Load() != 3 || w.agent.closed.Load() != 1 {
		t.Fatal("sessions", w.agent.sessions.Load(), "resumed", w.agent.resumed.Load(), "closed", w.agent.closed.Load())
	}
	if log := fmt.Sprint(r["log"]); strings.Count(log, "Read a.js") != 1 {
		t.Fatal("the log repeats itself:", log)
	}

	// A slice that was killed: its lock runs out, and looking at the runs starts the next slice.
	tries.Store(9)
	w.redis.Set(context.Background(), "runs:slice", "dead", time.Second)
	p.must(200, "POST", "/api/runs", start(shop, 28))
	p.wait(28, "review")
}
