package github

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

// Sample is a pretend GitHub that lives in memory. Nothing leaves this PC, and a restart brings the first issues back.
type Sample struct {
	mu     sync.Mutex
	issues []Issue
	next   int
	prs    map[int]string
	// OnIssue is called for each new issue, the way GitHub would send a webhook.
	OnIssue func(repo string, issue Issue)
}

var SampleRepos = []store.Repo{{Name: "sample/shop-website"}, {Name: "sample/weather-app"}, {Name: "sample/school-portal", Private: true}}

func NewSample() *Sample {
	s := &Sample{next: 40, prs: map[int]string{}}
	add := func(repo string, number, hours int, author string, trusted bool, title, body string) {
		s.issues = append(s.issues, newIssue(repo, number, title, body, author, trusted, time.Now().Add(-time.Duration(hours)*time.Hour)))
	}
	add("sample/shop-website", 31, 2, "meera", true, "Login button does nothing on mobile", "On my phone, tapping Login does nothing. It works on a laptop.\n\nExpected: the login page opens.")
	add("sample/shop-website", 28, 5, "aswin", true, "Cart total ignores the discount code", "The cart says \"Discount applied\", but the total stays the same.\n\nExpected: 10% off the total.")
	add("sample/shop-website", 25, 20, "visitor-user", false, "Make the site better", "")
	add("sample/shop-website", 24, 30, "outside-user", false, "Add a dark theme", "Please add a dark theme.")
	add("sample/weather-app", 19, 8, "aswin", true, "Search box keeps the old city name", "After searching, the box still shows the previous city.")
	add("sample/weather-app", 17, 50, "rahul", true, "Temperature shows NaN when the city is not found", "Search for \"asdf\" and the page shows NaN.\n\nExpected: a clear message.")
	add("sample/school-portal", 8, 70, "rahul", true, "Marks page is empty for new students", "New students see a blank page instead of \"No marks yet\".")
	return s
}

func newIssue(repo string, number int, title, body, author string, trusted bool, at time.Time) Issue {
	return Issue{ID: fmt.Sprintf("%s#%d", repo, number), Repo: repo, Number: number, Title: title, Body: body, Open: true, Author: author,
		Trusted: trusted, Labels: []string{}, CreatedAt: at, URL: "https://github.com"}
}

func (s *Sample) Issues(_ context.Context, repos []store.Repo) ([]Issue, map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []Issue{}
	for _, i := range s.issues {
		if slices.ContainsFunc(repos, func(r store.Repo) bool { return r.Name == i.Repo }) {
			list = append(list, i)
		}
	}
	return list, nil, nil
}

func (s *Sample) find(repo string, number int) (*Issue, error) {
	for i := range s.issues {
		if s.issues[i].Repo == repo && s.issues[i].Number == number {
			return &s.issues[i], nil
		}
	}
	return nil, store.Refuse(404, "That issue was not found.")
}

func (s *Sample) Issue(_ context.Context, repo store.Repo, number int) (Issue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(repo.Name, number)
	if err != nil {
		return Issue{}, err
	}
	return *i, nil
}

func (s *Sample) OpenSince(ctx context.Context, repo store.Repo, since time.Time) ([]Issue, error) {
	all, _, _ := s.Issues(ctx, []store.Repo{repo})
	return slices.DeleteFunc(all, func(i Issue) bool { return !i.Open || i.CreatedAt.Before(since) }), nil
}

func (s *Sample) Create(_ context.Context, repo store.Repo, title, body string) (Issue, error) {
	s.mu.Lock()
	i := newIssue(repo.Name, s.next, title, body, "you", true, time.Now())
	s.next++
	s.issues = append(s.issues, i)
	s.mu.Unlock()
	if s.OnIssue != nil {
		s.OnIssue(repo.Name, i)
	}
	return i, nil
}

func (s *Sample) SetOpen(_ context.Context, repo store.Repo, number int, open bool) (Issue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(repo.Name, number)
	if err != nil {
		return Issue{}, err
	}
	i.Open = open
	return *i, nil
}

func (s *Sample) OpenPR(_ context.Context, _ store.Repo, _, _, _, patch string) (PullRequest, error) {
	if err := CheckPatch(patch); err != nil {
		return PullRequest{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	s.prs[s.next] = "open"
	return PullRequest{s.next, "https://github.com", "sample"}, nil
}

func (s *Sample) PRState(_ context.Context, _ store.Repo, number int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state, ok := s.prs[number]; ok {
		return state, nil
	}
	return "open", nil
}

func (s *Sample) Merge(_ context.Context, _ store.Repo, pr PullRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prs[pr.Number] = "merged"
	return nil
}

func (s *Sample) ReadToken(context.Context, store.Repo) (string, error) { return "", nil }
