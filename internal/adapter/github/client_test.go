package github

// The GitHub reader against a fake API: emails come back hashed and never in a row, titles and
// messages are read only to set the two flags, and the token travels in one header and in no
// error.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

func testHasher(t *testing.T) *pseudonym.Hasher {
	t.Helper()
	h, err := pseudonym.New(strings.Repeat("ab12", 8), "test")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

const commitsJSON = `[
 {"sha":"aaa111","commit":{"author":{"email":"dev@example-corp.example","date":"2026-11-02T10:00:00Z"},
  "message":"ship the thing\n\nCo-authored-by: Claude <noreply@anthropic.com>"}},
 {"sha":"bbb222","commit":{"author":{"email":"dev@example-corp.example","date":"2026-11-03T11:00:00Z"},
  "message":"plain commit"}},
 {"sha":"ccc333","commit":{"committer":{"date":"2026-11-03T12:00:00Z"},"message":"no author date, committer only"}}
]`

const pullsJSON = `[
 {"number":407,"state":"closed","title":"Revert \"ship the thing\"","body":"reverts #401","created_at":"2026-11-02T09:00:00Z","updated_at":"2026-11-05T09:00:00Z","closed_at":"2026-11-05T09:00:00Z","merged_at":"2026-11-05T09:00:00Z"},
 {"number":401,"state":"closed","title":"ship the thing","body":"Co-authored-by: Claude <noreply@anthropic.com>","created_at":"2026-11-01T09:00:00Z","updated_at":"2026-11-04T09:00:00Z","closed_at":"2026-11-04T09:00:00Z","merged_at":"2026-11-04T09:00:00Z"},
 {"number":410,"state":"open","title":"work in progress","body":"nothing here","created_at":"2026-11-06T09:00:00Z","updated_at":"2026-11-06T10:00:00Z","closed_at":null,"merged_at":null}
]`

func fakeGitHub(t *testing.T, authSeen *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/api/commits", func(w http.ResponseWriter, r *http.Request) {
		*authSeen = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(commitsJSON))
	})
	mux.HandleFunc("/repos/acme/api/pulls", func(w http.ResponseWriter, r *http.Request) {
		*authSeen = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(pullsJSON))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestCommitsHashTheAuthorAndDropEverythingElse(t *testing.T) {
	var auth string
	srv := fakeGitHub(t, &auth)
	h := testHasher(t)
	c := New(srv.URL, "ghp_secrettoken", h, srv.Client())

	commits, err := c.Commits(context.Background(), "acme/api", 0)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer ghp_secrettoken" {
		t.Errorf("Authorization = %q, want the token in one header", auth)
	}
	if len(commits) != 3 {
		t.Fatalf("commits = %d, want 3", len(commits))
	}
	wantPseudo, _ := h.Hash("dev@example-corp.example")
	if commits[0].Pseudonym != wantPseudo {
		t.Errorf("pseudonym = %q, want the hashed git email %q", commits[0].Pseudonym, wantPseudo)
	}
	if commits[0].Pseudonym == "dev@example-corp.example" || commits[0].Pseudonym == "" {
		t.Error("the pseudonym must be a hash, never the address and never empty for a present address")
	}
	if !commits[0].ClaudeAssisted {
		t.Error("the co-author trailer must mark the commit Claude-assisted")
	}
	if commits[1].ClaudeAssisted {
		t.Error("a plain commit must not be marked Claude-assisted")
	}
	if commits[2].Pseudonym != "" {
		t.Error("a commit without an author address is unmatched (empty pseudonym)")
	}
	if commits[2].AuthoredAt == 0 {
		t.Error("the committer date must back up a missing author date")
	}
	for _, cm := range commits {
		if cm.Source != "git" {
			t.Errorf("source = %q", cm.Source)
		}
	}
}

func TestPullRequestsFlagsFromTransientFields(t *testing.T) {
	var auth string
	srv := fakeGitHub(t, &auth)
	c := New(srv.URL, "ghp_secrettoken", testHasher(t), srv.Client())

	prs, err := c.PullRequests(context.Background(), "acme/api", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 3 {
		t.Fatalf("prs = %d, want 3", len(prs))
	}
	byNumber := map[int64]bool{}
	for _, p := range prs {
		byNumber[p.Number] = p.Reverted
		if !strings.HasSuffix(p.Repo, "/acme/api") {
			t.Errorf("repo = %q, want host/acme/api", p.Repo)
		}
	}
	if !byNumber[407] {
		t.Error("a 'Revert ...' title must map onto reverted=1 (approximate, UI labels it)")
	}
	if byNumber[401] || byNumber[410] {
		t.Error("a normal title must not be marked reverted")
	}
	for _, p := range prs {
		switch p.Number {
		case 407:
			if p.State != "merged" || p.MergedAt == 0 {
				t.Errorf("#407 = %+v, want merged", p)
			}
		case 410:
			if p.State != "open" || p.MergedAt != 0 {
				t.Errorf("#410 = %+v, want open", p)
			}
			if p.ClaudeAssisted {
				t.Error("#410 has no co-author trailer")
			}
		case 401:
			if !p.ClaudeAssisted {
				t.Error("#401 body carries the trailer")
			}
		}
	}
}

func TestErrorsNeverCarryTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "token ghp_secrettoken leaked in body", http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := New(srv.URL, "ghp_secrettoken", testHasher(t), srv.Client())

	_, err := c.Commits(context.Background(), "acme/api", 0)
	if err == nil {
		t.Fatal("a failing API must fail the read")
	}
	if strings.Contains(err.Error(), "ghp_secrettoken") {
		t.Errorf("error = %q: the token must never appear in an error", err)
	}
	if !strings.Contains(err.Error(), "status 401") {
		t.Errorf("error = %q, want the status named", err)
	}
}

func TestParseRepoCanonicalizes(t *testing.T) {
	c := New("https://api.github.com", "", nil, nil)
	for _, tc := range []struct{ in, want string }{
		{"acme/api", "github.com/acme/api"},
		{"github.com/acme/api", "github.com/acme/api"},
		{"ghe.example.com/acme/api", "ghe.example.com/acme/api"},
	} {
		ref, err := c.ParseRepo(tc.in)
		if err != nil {
			t.Fatalf("ParseRepo(%q): %v", tc.in, err)
		}
		if ref.Canonical != tc.want {
			t.Errorf("ParseRepo(%q) = %q, want %q", tc.in, ref.Canonical, tc.want)
		}
	}
	if _, err := c.ParseRepo("just-a-name"); err == nil {
		t.Error("a one-segment repo must be refused")
	}
}
