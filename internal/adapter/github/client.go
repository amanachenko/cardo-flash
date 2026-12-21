// Package github is the v1 git provider (SPEC: Delivery — the GitHub adapter is required in v1):
// it reads the organization's repositories and nothing else, stores commits and pull requests as
// counts, times and flags — no titles, no code, no names. The author's git email is hashed with
// the same salt ingest uses before anything leaves this package, and the token is write-only: it
// goes in one header and is never logged, echoed or returned by any API.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// DefaultBase is the GitHub REST endpoint. The server always uses it: GitHub Enterprise Server
// is not supported, and only tests pass another base (a local server).
const DefaultBase = "https://api.github.com"

// Client is a port.GitSource over GitHub's REST API.
type Client struct {
	base   string
	token  string // write-only: one header, never an error, never a log line
	hc     *http.Client
	hasher *pseudonym.Hasher
}

// New wires the GitHub client. token may be empty for public repos; whatever it is, it never leaves the
// Authorization header. base may be empty (DefaultBase). hasher is the ingest salt's hasher, so a
// git email and a Claude account email are the same pseudonym when they are the same address.
func New(base, token string, hasher *pseudonym.Hasher, hc *http.Client) *Client {
	if base == "" {
		base = DefaultBase
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{base: strings.TrimRight(base, "/"), token: token, hc: hc, hasher: hasher}
}

// RepoRef is one allowlisted repository: the canonical "host/owner/name" identity ENTITIES.md
// stores, and the owner/name pair the API path is built from.
type RepoRef struct {
	Canonical string
	Owner     string
	Name      string
}

// ParseRepo accepts "owner/name" or "host/owner/name" and canonicalizes to "host/owner/name"
// (ENTITIES.md: org repo only). The host is the API host's web form — api.github.com reads as
// github.com — so every row carries one identity no matter how the allowlist was typed.
func (c *Client) ParseRepo(repo string) (RepoRef, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	parts := strings.Split(repo, "/")
	switch len(parts) {
	case 2:
		return RepoRef{Canonical: c.host() + "/" + parts[0] + "/" + parts[1], Owner: parts[0], Name: parts[1]}, nil
	case 3:
		return RepoRef{Canonical: repo, Owner: parts[1], Name: parts[2]}, nil
	}
	return RepoRef{}, fmt.Errorf("repo %q: want owner/name or host/owner/name", repo)
}

// host is the web host behind the API base: api.github.com is github.com, an enterprise host is
// itself.
func (c *Client) host() string {
	h := strings.TrimPrefix(strings.TrimPrefix(c.base, "https://"), "http://")
	if i := strings.Index(h, "/"); i >= 0 {
		h = h[:i]
	}
	h = strings.TrimPrefix(h, "api.")
	if h == "" {
		h = "github.com"
	}
	return h
}

// Commits reads commits authored since `since` (unix seconds). The author email is hashed here
// and never returned; the commit message is read only to detect the co-author trailer and then
// dropped. Lines are left unobserved (the list endpoint does not carry per-file stats) — the
// schema's nullable columns say "not observed", not zero.
func (c *Client) Commits(ctx context.Context, repo string, since int64) ([]domain.Commit, error) {
	ref, err := c.ParseRepo(repo)
	if err != nil {
		return nil, err
	}
	var out []domain.Commit
	for page := 1; ; page++ {
		q := url.Values{}
		q.Set("since", time.Unix(since, 0).UTC().Format(time.RFC3339))
		q.Set("per_page", "100")
		q.Set("page", strconv.Itoa(page))
		u := fmt.Sprintf("%s/repos/%s/%s/commits?%s", c.base, ref.Owner, ref.Name, q.Encode())
		var items []struct {
			SHA    string `json:"sha"`
			Commit struct {
				Author    *gitActor `json:"author"`
				Committer *gitActor `json:"committer"`
				Message   string    `json:"message"`
			} `json:"commit"`
		}
		if err := c.get(ctx, u, &items); err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.SHA == "" {
				continue
			}
			at := parseTime(firstDate(it.Commit.Author, it.Commit.Committer))
			if at == 0 {
				continue
			}
			out = append(out, domain.Commit{
				SHA:            it.SHA,
				Repo:           ref.Canonical,
				Pseudonym:      c.hash(it.Commit.Author),
				AuthoredAt:     at,
				ClaudeAssisted: coAuthorTrailer(it.Commit.Message),
				Source:         "git",
			})
		}
		if len(items) < 100 {
			return out, nil
		}
	}
}

// PullRequests reads PRs updated since `since` (unix seconds) — updated, so a merge or a revert
// mark on an older PR is still caught. Title and body are read only for the two flags (the
// "Revert ..." title, the co-author trailer) and are never returned or stored; the PR author's
// email does not exist in this API, so the pseudonym stays empty ("unmatched", ENTITIES.md).
func (c *Client) PullRequests(ctx context.Context, repo string, since int64) ([]domain.PullRequest, error) {
	ref, err := c.ParseRepo(repo)
	if err != nil {
		return nil, err
	}
	var out []domain.PullRequest
	for page := 1; ; page++ {
		q := url.Values{}
		q.Set("state", "all")
		q.Set("sort", "updated")
		q.Set("direction", "desc")
		q.Set("per_page", "100")
		q.Set("page", strconv.Itoa(page))
		u := fmt.Sprintf("%s/repos/%s/%s/pulls?%s", c.base, ref.Owner, ref.Name, q.Encode())
		var items []struct {
			Number    int64  `json:"number"`
			State     string `json:"state"`
			Title     string `json:"title"`
			Body      string `json:"body"`
			CreatedAt string `json:"created_at"`
			UpdatedAt string `json:"updated_at"`
			ClosedAt  string `json:"closed_at"`
			MergedAt  string `json:"merged_at"`
		}
		if err := c.get(ctx, u, &items); err != nil {
			return nil, err
		}
		full := true
		for _, it := range items {
			if it.Number == 0 {
				continue
			}
			if parseTime(it.UpdatedAt) < since {
				full = false // sorted by updated desc: the rest of the pages are older
				continue
			}
			state := "open"
			var mergedAt int64
			if it.MergedAt != "" {
				state = "merged"
				mergedAt = parseTime(it.MergedAt)
			} else if strings.EqualFold(it.State, "closed") {
				state = "closed"
			}
			out = append(out, domain.PullRequest{
				Number:         it.Number,
				Repo:           ref.Canonical,
				OpenedAt:       parseTime(it.CreatedAt),
				MergedAt:       mergedAt,
				ClosedAt:       parseTime(it.ClosedAt),
				State:          state,
				Reverted:       revertTitle(it.Title),
				ClaudeAssisted: coAuthorTrailer(it.Body),
				Source:         "git",
			})
		}
		if len(items) < 100 || !full {
			return out, nil
		}
	}
}

// get performs one authenticated GET and decodes the JSON body. The token goes in one header and
// in nowhere else: an error names the endpoint and the status, never a header, never a body.
func (c *Client) get(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("github get: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("github get %s: %w", redactURL(u), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github get %s: status %d", redactURL(u), resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("github get %s: %w", redactURL(u), err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("github get %s: parse: %w", redactURL(u), err)
	}
	return nil
}

// gitActor is the one part of a commit's author/committer object cardo-flash reads: the address
// (hashed at once) and the date. The name field is deliberately not decoded.
type gitActor struct {
	Email string `json:"email"`
	Date  string `json:"date"`
}

// hash maps a git author onto the ingest pseudonym. An absent address or a hash failure is an
// empty pseudonym ("unmatched") — never a raw address, never a guess.
func (c *Client) hash(author *gitActor) string {
	if author == nil || author.Email == "" || c.hasher == nil {
		return ""
	}
	h, err := c.hasher.Hash(author.Email)
	if err != nil {
		return ""
	}
	return h
}

// coAuthorTrailer reports whether a commit message or PR body carries a Co-authored-by trailer
// naming Claude (the convention Claude Code follows). The text itself is never kept — one
// approximate bit is all the schema stores.
func coAuthorTrailer(text string) bool {
	const prefix = "co-authored-by:"
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < len(prefix) || !strings.EqualFold(line[:len(prefix)], prefix) {
			continue
		}
		if strings.Contains(strings.ToLower(line[len(prefix):]), "claude") {
			return true
		}
	}
	return false
}

// revertTitle is the revert detector the UI labels approximate: a PR titled "Revert ..." marks
// itself as a revert (GitHub's own revert button writes that title). A revert done under another
// title is missed and a PR that merely starts with the word is over-counted — hence the label.
func revertTitle(title string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "revert ")
}

func parseTime(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func firstDate(author, committer *gitActor) string {
	if author != nil && author.Date != "" {
		return author.Date
	}
	if committer != nil {
		return committer.Date
	}
	return ""
}

// redactURL strips any query string from an endpoint before it reaches an error message.
func redactURL(u string) string {
	if i := strings.Index(u, "?"); i >= 0 {
		return u[:i]
	}
	return u
}
