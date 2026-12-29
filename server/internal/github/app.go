package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

// App talks to GitHub as a GitHub App. People choose which repositories it may use, and can take that back on GitHub.
type App struct {
	ID, Slug, ClientID, ClientSecret, WebhookSecret string
	Key                                             *rsa.PrivateKey
	API, Web                                        string // https://api.github.com and https://github.com; tests use their own
}

var client = &http.Client{Timeout: 20 * time.Second}

func ParseKey(text []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(text)
	if block == nil {
		return nil, errors.New("the GitHub App private key is not a PEM file")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if rsaKey, ok := key.(*rsa.PrivateKey); err == nil && ok {
		return rsaKey, nil
	}
	return nil, errors.New("the GitHub App private key could not be read")
}

// ValidSignature proves that a webhook came from GitHub and was not changed on the way.
func (a *App) ValidSignature(body []byte, header string) bool {
	mac := hmac.New(sha256.New, []byte(a.WebhookSecret))
	mac.Write(body)
	return a.WebhookSecret != "" && hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(header))
}

// jwt is a short-lived note signed with our private key that says "I am this App".
func (a *App) jwt() (string, error) {
	enc := base64.RawURLEncoding.EncodeToString
	now := time.Now().Unix()
	text := enc([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc(fmt.Appendf(nil, `{"iat":%d,"exp":%d,"iss":%q}`, now-60, now+540, a.ID))
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.Key, crypto.SHA256, sum[:])
	return text + "." + enc(sig), err
}

func (a *App) call(ctx context.Context, token, method, path string, body, out any) error {
	var in io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.API+path, in)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "issue-pilot")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return store.Refuse(502, "Could not reach GitHub. Try again in a moment.")
	}
	defer res.Body.Close()
	if res.StatusCode < 300 {
		if out == nil {
			return nil
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	if res.StatusCode == 429 || res.Header.Get("X-RateLimit-Remaining") == "0" {
		return store.Refuse(429, "GitHub's request limit was reached. Try again in a few minutes.")
	}
	var problem struct{ Message string }
	json.NewDecoder(res.Body).Decode(&problem)
	slog.Warn("GitHub refused a request", "method", method, "path", path, "status", res.StatusCode, "message", problem.Message)
	if res.StatusCode == 401 {
		return store.Refuse(502, "GitHub did not accept IssuePilot's login. Ask your admin to check the GitHub App settings.")
	}
	return store.Refuse(502, "GitHub refused the request: %s", problem.Message)
}

// token borrows access to one installation, limited to the given repository and permissions. It ends after an hour.
func (a *App) token(ctx context.Context, installation int64, repo string, permissions map[string]string) (string, error) {
	jwt, err := a.jwt()
	if err != nil {
		return "", err
	}
	body := map[string]any{"permissions": permissions}
	if repo != "" {
		_, name, _ := strings.Cut(repo, "/")
		body["repositories"] = []string{name}
	}
	var out struct{ Token string }
	err = a.call(ctx, jwt, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", installation), body, &out)
	return out.Token, err
}

func (a *App) repoCall(ctx context.Context, r store.Repo, permission, method, path string, body, out any) error {
	level := "write"
	if method == "GET" {
		level = "read"
	}
	permissions := map[string]string{permission: level}
	if permission == "merge" { // merging needs both
		permissions = map[string]string{"pull_requests": "write", "contents": "write"}
	}
	token, err := a.token(ctx, r.InstallationID, r.Name, permissions)
	if err != nil {
		return err
	}
	return a.call(ctx, token, method, "/repos/"+r.Name+path, body, out)
}

func (a *App) ReadToken(ctx context.Context, r store.Repo) (string, error) {
	return a.token(ctx, r.InstallationID, r.Name, map[string]string{"contents": "read"})
}

// LoginURL sends the person to GitHub, to prove who they are there.
func (a *App) LoginURL(state, redirect string) string {
	return a.Web + "/login/oauth/authorize?" + url.Values{"client_id": {a.ClientID}, "state": {state}, "redirect_uri": {redirect}}.Encode()
}

func (a *App) InstallURL(state string) string {
	return a.Web + "/apps/" + a.Slug + "/installations/new?" + url.Values{"state": {state}}.Encode()
}

// Access asks GitHub which repositories this person can change, out of those the App may use. We never trust a list from the browser.
func (a *App) Access(ctx context.Context, code string) ([]store.Repo, error) {
	form := url.Values{"client_id": {a.ClientID}, "client_secret": {a.ClientSecret}, "code": {code}}
	req, err := http.NewRequestWithContext(ctx, "POST", a.Web+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, store.Refuse(502, "Could not reach GitHub. Try again in a moment.")
	}
	defer res.Body.Close()
	var login struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&login); err != nil || login.AccessToken == "" {
		return nil, store.Refuse(400, "The GitHub sign-in expired. Try to connect again.")
	}
	var installs struct{ Installations []struct{ ID int64 } }
	if err := a.call(ctx, login.AccessToken, "GET", "/user/installations?per_page=100", nil, &installs); err != nil {
		return nil, err
	}
	repos := []store.Repo{}
	for _, in := range installs.Installations {
		for page := 1; ; page++ {
			var list struct {
				Repositories []struct {
					FullName    string `json:"full_name"`
					Private     bool
					Archived    bool
					Permissions struct{ Push bool }
				}
			}
			if err := a.call(ctx, login.AccessToken, "GET", fmt.Sprintf("/user/installations/%d/repositories?per_page=100&page=%d", in.ID, page), nil, &list); err != nil {
				return nil, err
			}
			for _, r := range list.Repositories {
				if r.Permissions.Push {
					repos = append(repos, store.Repo{Name: r.FullName, InstallationID: in.ID, Private: r.Private, Archived: r.Archived})
				}
			}
			if len(list.Repositories) < 100 {
				break
			}
		}
	}
	return repos, nil // the person's own token is dropped here; we never save it
}

const perRepo, perQuery = 100, 10

// Issues uses GraphQL to ask for many repositories in one request. Its issue lists never include pull requests.
func (a *App) Issues(ctx context.Context, repos []store.Repo) ([]Issue, map[string]bool, error) {
	issues, more := []Issue{}, map[string]bool{}
	byInstall := map[int64][]store.Repo{}
	for _, r := range repos {
		byInstall[r.InstallationID] = append(byInstall[r.InstallationID], r)
	}
	for id, list := range byInstall {
		token, err := a.token(ctx, id, "", map[string]string{"issues": "read", "metadata": "read"})
		if err != nil {
			return nil, nil, err
		}
		for len(list) > 0 {
			n := min(perQuery, len(list))
			if err := a.issuePage(ctx, token, list[:n], &issues, more); err != nil {
				return nil, nil, err
			}
			list = list[n:]
		}
	}
	return issues, more, nil
}

func (a *App) issuePage(ctx context.Context, token string, repos []store.Repo, issues *[]Issue, more map[string]bool) error {
	var params, fields strings.Builder
	vars := map[string]any{}
	for i, r := range repos {
		owner, name, _ := strings.Cut(r.Name, "/")
		vars[fmt.Sprintf("o%d", i)], vars[fmt.Sprintf("n%d", i)] = owner, name
		fmt.Fprintf(&params, "$o%d: String!, $n%d: String!, ", i, i)
		fmt.Fprintf(&fields, `r%d: repository(owner: $o%d, name: $n%d) { issues(first: %d, orderBy: {field: CREATED_AT, direction: DESC}) { totalCount
			nodes { number title body state createdAt url authorAssociation author { login __typename } labels(first: 10) { nodes { name } } } } } `, i, i, i, perRepo)
	}
	var out struct {
		Data map[string]*struct {
			Issues struct {
				TotalCount int
				Nodes      []struct {
					Number                                     int
					Title, Body, State, URL, AuthorAssociation string
					CreatedAt                                  time.Time
					Author                                     *struct {
						Login    string
						Typename string `json:"__typename"`
					}
					Labels struct{ Nodes []struct{ Name string } }
				}
			}
		}
	}
	if err := a.call(ctx, token, "POST", "/graphql", map[string]any{"query": "query(" + params.String() + ") { " + fields.String() + "}", "variables": vars}, &out); err != nil {
		return err
	}
	for i, r := range repos {
		got := out.Data[fmt.Sprintf("r%d", i)]
		if got == nil { // renamed or removed; the other repositories still work
			continue
		}
		more[r.Name] = got.Issues.TotalCount > perRepo
		for _, n := range got.Issues.Nodes {
			issue := Issue{ID: fmt.Sprintf("%s#%d", r.Name, n.Number), Repo: r.Name, Number: n.Number, Title: n.Title, Body: n.Body, Open: n.State == "OPEN",
				Author: "deleted user", Trusted: trusted(n.AuthorAssociation), Labels: []string{}, CreatedAt: n.CreatedAt, URL: n.URL}
			if n.Author != nil {
				issue.Author = n.Author.Login
				if n.Author.Typename == "Bot" && n.Author.Login == a.Slug {
					issue.Author, issue.Trusted = ourName, true
				}
			}
			for _, l := range n.Labels.Nodes {
				issue.Labels = append(issue.Labels, l.Name)
			}
			*issues = append(*issues, issue)
		}
	}
	return nil
}

// RestIssue is the shape GitHub uses in its REST answers and in webhooks.
type RestIssue struct {
	Number            int
	Title             string
	Body              *string
	State             string
	User              *struct{ Login string }
	Labels            []struct{ Name string }
	CreatedAt         time.Time       `json:"created_at"`
	HTMLURL           string          `json:"html_url"`
	AuthorAssociation string          `json:"author_association"`
	PullRequest       json.RawMessage `json:"pull_request"`
}

// Issues raised inside IssuePilot are written by our own App. Only repository owners can do that, so they count as the team's.
const ourName = "IssuePilot"

// Issue turns GitHub's answer into our shape. slug is our App's name, to recognise our own issues.
func (i RestIssue) Issue(repo, slug string) Issue {
	out := newIssue(repo, i.Number, i.Title, "", "deleted user", trusted(i.AuthorAssociation), i.CreatedAt)
	out.Open, out.URL = i.State == "open", i.HTMLURL
	if i.Body != nil {
		out.Body = *i.Body
	}
	if i.User != nil {
		out.Author = i.User.Login
		if i.User.Login == slug+"[bot]" { // nobody can have brackets in a username
			out.Author, out.Trusted = ourName, true
		}
	}
	for _, l := range i.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	return out
}

func (a *App) Issue(ctx context.Context, r store.Repo, number int) (Issue, error) {
	var i RestIssue
	if err := a.repoCall(ctx, r, "issues", "GET", fmt.Sprintf("/issues/%d", number), nil, &i); err != nil {
		return Issue{}, err
	}
	if len(i.PullRequest) > 0 {
		return Issue{}, store.Refuse(400, "That is a pull request, not an issue.")
	}
	return i.Issue(r.Name, a.Slug), nil
}

// OpenSince lists issues created after a moment. The regular check uses it to find events that never arrived.
func (a *App) OpenSince(ctx context.Context, r store.Repo, since time.Time) ([]Issue, error) {
	var list []RestIssue
	err := a.repoCall(ctx, r, "issues", "GET", "/issues?state=open&per_page=100&sort=created&direction=desc&since="+url.QueryEscape(since.UTC().Format(time.RFC3339)), nil, &list)
	issues := []Issue{}
	for _, i := range list {
		if len(i.PullRequest) == 0 && !i.CreatedAt.Before(since) { // "since" on GitHub means updated, not created
			issues = append(issues, i.Issue(r.Name, a.Slug))
		}
	}
	return issues, err
}

func (a *App) Create(ctx context.Context, r store.Repo, title, body string) (Issue, error) {
	var i RestIssue
	err := a.repoCall(ctx, r, "issues", "POST", "/issues", map[string]string{"title": title, "body": body}, &i)
	return i.Issue(r.Name, a.Slug), err
}

func (a *App) SetOpen(ctx context.Context, r store.Repo, number int, open bool) (Issue, error) {
	state := "closed"
	if open {
		state = "open"
	}
	var i RestIssue
	err := a.repoCall(ctx, r, "issues", "PATCH", fmt.Sprintf("/issues/%d", number), map[string]string{"state": state}, &i)
	return i.Issue(r.Name, a.Slug), err
}

type restPR struct {
	Number  int
	HTMLURL string `json:"html_url"`
	State   string
	Merged  bool
}

func (a *App) OpenPR(ctx context.Context, r store.Repo, branch, title, body, patch string) (PullRequest, error) {
	if err := CheckPatch(patch); err != nil {
		return PullRequest{}, err
	}
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := a.repoCall(ctx, r, "metadata", "GET", "", nil, &info); err != nil {
		return PullRequest{}, err
	}
	token, err := a.token(ctx, r.InstallationID, r.Name, map[string]string{"contents": "write"})
	if err != nil {
		return PullRequest{}, err
	}
	sha, err := pushPatch(ctx, a.Web+"/"+r.Name+".git", token, info.DefaultBranch, branch, title, patch)
	if err != nil {
		return PullRequest{}, err
	}
	// An earlier try may have opened it just before a crash.
	owner, _, _ := strings.Cut(r.Name, "/")
	var open []restPR
	if err := a.repoCall(ctx, r, "pull_requests", "GET", "/pulls?state=open&head="+url.QueryEscape(owner+":"+branch), nil, &open); err != nil {
		return PullRequest{}, err
	}
	if len(open) > 0 {
		return PullRequest{open[0].Number, open[0].HTMLURL, sha}, nil
	}
	var pr restPR
	err = a.repoCall(ctx, r, "pull_requests", "POST", "/pulls", map[string]string{"title": title, "head": branch, "base": info.DefaultBranch, "body": body}, &pr)
	return PullRequest{pr.Number, pr.HTMLURL, sha}, err
}

// pushPatch puts the patch on a fresh copy of the latest code and pushes it. It never runs anything from the repository.
func pushPatch(ctx context.Context, remote, token, base, branch, message, patch string) (sha string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "issuepilot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	home, code, file := filepath.Join(dir, "home"), filepath.Join(dir, "code"), filepath.Join(dir, "change.patch")
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(file, []byte(patch), 0o600)); err != nil {
		return "", err
	}
	// The token goes through the environment, because other programs can see a command's arguments.
	env := []string{"PATH=" + os.Getenv("PATH"), "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir, "HOME=" + home, "USERPROFILE=" + home,
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_LFS_SKIP_SMUDGE=1",
		"GIT_AUTHOR_NAME=IssuePilot", "GIT_AUTHOR_EMAIL=issuepilot@users.noreply.github.com", "GIT_COMMITTER_NAME=IssuePilot", "GIT_COMMITTER_EMAIL=issuepilot@users.noreply.github.com",
		"GIT_CONFIG_COUNT=4", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)),
		"GIT_CONFIG_KEY_1=core.hooksPath", "GIT_CONFIG_VALUE_1=" + home, "GIT_CONFIG_KEY_2=core.symlinks", "GIT_CONFIG_VALUE_2=false", "GIT_CONFIG_KEY_3=core.autocrlf", "GIT_CONFIG_VALUE_3=false"}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			slog.Warn("git failed", "command", args[0], "output", string(out))
		}
		return strings.TrimSpace(string(out)), err
	}
	if _, err := git("clone", "--quiet", "--depth=1", "--single-branch", "--branch", base, "--", remote, code); err != nil {
		return "", store.Refuse(502, "The latest code could not be downloaded from GitHub.")
	}
	if _, err := git("-C", code, "apply", "--index", "--whitespace=nowarn", file); err != nil {
		return "", store.Refuse(409, "The main code changed while the agent worked, and the fix no longer fits. Run the agent again.")
	}
	if _, err := git("-C", code, "commit", "--quiet", "-m", message); err != nil {
		return "", err
	}
	if sha, err = git("-C", code, "rev-parse", "HEAD"); err != nil {
		return "", err
	}
	if _, err := git("-C", code, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+branch); err != nil {
		return "", store.Refuse(502, "GitHub did not accept the changes. Check that IssuePilot may still write to this repository.")
	}
	return sha, nil
}

func (a *App) PRState(ctx context.Context, r store.Repo, number int) (string, error) {
	var pr restPR
	err := a.repoCall(ctx, r, "pull_requests", "GET", fmt.Sprintf("/pulls/%d", number), nil, &pr)
	if pr.Merged {
		return "merged", err
	}
	return pr.State, err
}

// Merge works only if the pull request still holds the version that was reviewed.
func (a *App) Merge(ctx context.Context, r store.Repo, pr PullRequest) error {
	var allowed struct {
		Squash bool `json:"allow_squash_merge"`
		Merge  bool `json:"allow_merge_commit"`
	}
	if err := a.repoCall(ctx, r, "contents", "GET", "", nil, &allowed); err != nil {
		return err
	}
	method := "rebase"
	if allowed.Merge {
		method = "merge"
	}
	if allowed.Squash {
		method = "squash"
	}
	return a.repoCall(ctx, r, "merge", "PUT", fmt.Sprintf("/pulls/%d/merge", pr.Number), map[string]string{"merge_method": method, "sha": pr.Sha}, nil)
}
