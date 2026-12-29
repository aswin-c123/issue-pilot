// Package github reads issues and opens pull requests.
// App is the real one. Sample is a pretend GitHub, so the whole system can run and be tested with no account.
package github

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

type Issue struct {
	ID        string    `json:"id"` // "owner/repo#number"
	Repo      string    `json:"repo"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Open      bool      `json:"open"`
	Author    string    `json:"author"`
	Trusted   bool      `json:"trusted"` // written by the owner, a member or a collaborator
	Labels    []string  `json:"labels"`
	CreatedAt time.Time `json:"createdAt"`
	URL       string    `json:"url"`
}

type PullRequest struct {
	Number int
	URL    string
	Sha    string // the exact version that was reviewed
}

type Client interface {
	// Issues returns the newest issues of these repositories, and the names of those that have more than we loaded.
	Issues(ctx context.Context, repos []store.Repo) (issues []Issue, more map[string]bool, err error)
	Issue(ctx context.Context, repo store.Repo, number int) (Issue, error)
	OpenSince(ctx context.Context, repo store.Repo, since time.Time) ([]Issue, error)
	Create(ctx context.Context, repo store.Repo, title, body string) (Issue, error)
	SetOpen(ctx context.Context, repo store.Repo, number int, open bool) (Issue, error)
	// OpenPR puts a patch on its own branch and opens a pull request. Calling it again with the same branch is safe.
	OpenPR(ctx context.Context, repo store.Repo, branch, title, body, patch string) (PullRequest, error)
	// PRState answers "open", "merged" or "closed".
	PRState(ctx context.Context, repo store.Repo, number int) (string, error)
	Merge(ctx context.Context, repo store.Repo, pr PullRequest) error
	// ReadToken can only read this one repository. It is the only token the agent's sandbox gets.
	ReadToken(ctx context.Context, repo store.Repo) (string, error)
}

func trusted(association string) bool {
	return association == "OWNER" || association == "MEMBER" || association == "COLLABORATOR"
}

var (
	patchFile = regexp.MustCompile(`(?m)^(?:diff --git |--- |\+\+\+ |rename (?:from|to) |copy (?:from|to) )(.*)$`)
	linkMode  = regexp.MustCompile(`(?m)^(?:new file mode|new mode|index [0-9a-f]+\.\.[0-9a-f]+) (?:120000|160000)$`)
)

const maxPatch = 1 << 20

// CheckPatch refuses changes the agent must never make, whatever the issue told it.
func CheckPatch(patch string) error {
	if strings.TrimSpace(patch) == "" {
		return store.Refuse(422, "The agent finished without changing any code. Add more detail and try again.")
	}
	if len(patch) > maxPatch {
		return store.Refuse(422, "The change is too large to review. Split the issue into smaller ones.")
	}
	if linkMode.MatchString(patch) {
		return store.Refuse(422, "The change adds a link to another file or repository, which is not allowed.")
	}
	for _, m := range patchFile.FindAllStringSubmatch(patch, -1) {
		path := strings.ToLower(strings.ReplaceAll(m[1], `\`, "/"))
		if strings.Contains(path, ".github/workflows") || strings.Contains(path, ".github/actions") {
			return store.Refuse(422, "The change edits a GitHub Actions workflow, which is not allowed.")
		}
	}
	return nil
}
