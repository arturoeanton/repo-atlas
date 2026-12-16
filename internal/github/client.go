// Package github wraps the GitHub API (user, repos, orgs, delivery data),
// the OAuth flow and the shallow clone used by the worker.
package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	gh "github.com/google/go-github/v93/github"
)

// Client is an authenticated GitHub API client.
type Client struct {
	*gh.Client
}

// New returns a client authenticated with a user token.
func New(token string) (*Client, error) {
	c, err := gh.NewClient(gh.WithAuthToken(token), gh.WithTimeout(30*time.Second), gh.WithUserAgent("repoatlas"))
	if err != nil {
		return nil, err
	}
	return &Client{c}, nil
}

// User is the authenticated user.
type User struct {
	ID        int64
	Login     string
	Name      string
	AvatarURL string
	Scopes    string
}

// ErrUnauthorized means the token is invalid or expired.
var ErrUnauthorized = errors.New("el token de GitHub no es válido o expiró")

// Me returns the user behind the token and its OAuth scopes.
func (c *Client) Me(ctx context.Context) (User, error) {
	u, resp, err := c.Users.Get(ctx, "")
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return User{}, ErrUnauthorized
		}
		return User{}, fmt.Errorf("GitHub: %w", err)
	}
	return User{ID: u.GetID(), Login: u.GetLogin(), Name: u.GetName(), AvatarURL: u.GetAvatarURL(), Scopes: resp.Header.Get("X-OAuth-Scopes")}, nil
}

// Repo is a repository visible to the user.
type Repo struct {
	ID            int64
	Owner         string
	Name          string
	FullName      string
	Private       bool
	DefaultBranch string
	Description   string
	Language      string
	SizeKB        int
	PushedAt      time.Time
	HTMLURL       string
	CloneURL      string
	Archived      bool
}

// MaxRepos caps the listing for users with huge accounts.
const MaxRepos = 1000

// ListRepos lists the repos of the user and of the orgs they belong to.
func (c *Client) ListRepos(ctx context.Context) ([]Repo, error) {
	opts := &gh.RepositoryListByAuthenticatedUserOptions{
		Affiliation: "owner,collaborator,organization_member", Sort: "pushed",
		ListOptions: gh.ListOptions{PerPage: 100},
	}
	var out []Repo
	for {
		page, resp, err := c.Repositories.ListByAuthenticatedUser(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("GitHub: %w", err)
		}
		for _, r := range page {
			out = append(out, toRepo(r))
		}
		if resp.NextPage == 0 || len(out) >= MaxRepos {
			break
		}
		opts.Page = resp.NextPage
	}
	return out, nil
}

// GetRepo fetches one repo (used to check size before cloning).
func (c *Client) GetRepo(ctx context.Context, owner, name string) (Repo, error) {
	r, _, err := c.Repositories.Get(ctx, owner, name)
	if err != nil {
		return Repo{}, fmt.Errorf("GitHub: %w", err)
	}
	return toRepo(r), nil
}

// ListOrgs lists the orgs of the user (requires read:org).
func (c *Client) ListOrgs(ctx context.Context) ([]string, error) {
	orgs, _, err := c.Organizations.List(ctx, "", &gh.ListOptions{PerPage: 100})
	if err != nil {
		return nil, fmt.Errorf("GitHub: %w", err)
	}
	var out []string
	for _, o := range orgs {
		out = append(out, o.GetLogin())
	}
	return out, nil
}

func toRepo(r *gh.Repository) Repo {
	out := Repo{
		ID: r.GetID(), Owner: r.GetOwner().GetLogin(), Name: r.GetName(), FullName: r.GetFullName(), Private: r.GetPrivate(),
		DefaultBranch: r.GetDefaultBranch(), Description: r.GetDescription(), Language: r.GetLanguage(), SizeKB: r.GetSize(),
		HTMLURL: r.GetHTMLURL(), CloneURL: r.GetCloneURL(), Archived: r.GetArchived(),
	}
	if t := r.GetPushedAt(); t.GetTime() != nil {
		out.PushedAt = *t.GetTime()
	}
	if out.DefaultBranch == "" {
		out.DefaultBranch = "main"
	}
	return out
}

// Redact removes a token from a string (for errors coming from git).
func Redact(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, token, "***")
	// The auth header carries it base64-encoded.
	return strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)), "***")
}
