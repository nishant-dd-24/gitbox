package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/version"
)

// ErrNotVisible means GitHub does not show the repository without
// signing in: it is private, or it does not exist.
var ErrNotVisible = errors.New("GitHub does not show this repository before sign-in (it is private or does not exist)")

// ErrRateLimited means GitHub refused an anonymous API request because
// too many came from this network address.
var ErrRateLimited = errors.New("GitHub's limit for requests without sign-in was reached from this network")

// ErrNotAccepted means GitHub does not know the credential any more.
var ErrNotAccepted = errors.New("GitHub no longer accepts the sign-in")

const (
	maxInstallations = 100
	maxReachPages    = 10 // 1000 repositories per installation
	maxNames         = 2000
	maxFullName      = 201
)

// get sends a GET to the API and returns status and body (the caller
// zeroes the body). token, when not nil, is sent as a bearer credential.
func (f *Flow) get(ctx context.Context, path string, token *Secret) (int, http.Header, []byte, error) {
	if f.Endpoints.API == "" {
		return 0, nil, nil, errors.New("no GitHub API address configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(f.Endpoints.API, "/")+path, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "gitbox/"+version.Version)
	var resp *http.Response
	do := func() error {
		resp, err = f.HTTP.Do(req)
		return err
	}
	if token != nil {
		err = token.Use(func(b []byte) error {
			req.Header.Set("Authorization", "Bearer "+string(b))
			defer req.Header.Del("Authorization")
			return do()
		})
	} else {
		err = do()
	}
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, nil, context.Cause(ctx)
		}
		if errors.Is(err, ErrWiped) {
			return 0, nil, nil, err
		}
		// The URL holds no secret and the header is not part of the error.
		return 0, nil, nil, unreachable{"cannot reach GitHub's API", err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*maxBody+1))
	if err != nil || len(body) > 4*maxBody {
		zero(body)
		return 0, nil, nil, errors.New("GitHub's API response is unreadable or too large")
	}
	return resp.StatusCode, resp.Header, body, nil
}

func rateLimited(status int, h http.Header) bool {
	return status == http.StatusTooManyRequests || (status == http.StatusForbidden && h.Get("X-RateLimit-Remaining") == "0")
}

// LookupRepository looks up owner/repo without signing in. A private or
// missing repository gives ErrNotVisible; a renamed one is an error,
// because the session must name the repository it works on.
func (f *Flow) LookupRepository(ctx context.Context, owner, repo string) (int64, error) {
	return f.lookup(ctx, nil, owner, repo)
}

// LookupAs is LookupRepository for whoever tok is of.
func (f *Flow) LookupAs(ctx context.Context, tok *Token, owner, repo string) (int64, error) {
	return f.lookup(ctx, tok.Secret, owner, repo)
}

func (f *Flow) lookup(ctx context.Context, tok *Secret, owner, repo string) (int64, error) {
	status, h, body, err := f.get(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo), tok)
	if err != nil {
		return 0, err
	}
	defer zero(body)
	switch {
	case status == http.StatusNotFound:
		return 0, ErrNotVisible
	case status == http.StatusUnauthorized && tok != nil:
		return 0, ErrNotAccepted
	case rateLimited(status, h):
		return 0, ErrRateLimited
	case status == http.StatusMovedPermanently:
		return 0, fmt.Errorf("GitHub says %s/%s has moved; start the session with its new name", owner, repo)
	case status != http.StatusOK:
		return 0, fmt.Errorf("GitHub's API answered HTTP %d for the repository", status)
	}
	var r struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.ID <= 0 {
		return 0, errors.New("GitHub's repository response is malformed")
	}
	if !strings.EqualFold(r.FullName, owner+"/"+repo) {
		return 0, fmt.Errorf("GitHub answered for another repository (%q)", r.FullName)
	}
	return r.ID, nil
}

// Reach is what a GitHub App credential can reach, read from GitHub.
type Reach struct {
	Repositories int  // how many repositories, across installations
	Only         bool // the session's repository is the only one
	Includes     bool // the session's repository is among them
	// Names are the repositories, OWNER/REPO, but no more than 2000 of them.
	Names []string `json:",omitempty"`
	// Empty are those of Names in which GitHub sees no files yet.
	Empty []string `json:",omitempty"`
	// All: the app may open all of the account's own repositories, also those
	// that are made later.
	All bool `json:",omitempty"`
}

// Reach asks GitHub which repositories tok reaches (GET
// /user/installations and each installation's repositories) and
// looks for the session's repository among them, by full name, and by
// id when id is not zero. me is the account's number, or 0 if it is not
// known. It works for GitHub App tokens only.
func (f *Flow) Reach(ctx context.Context, tok *Token, fullName string, id, me int64) (*Reach, error) {
	if tok.Kind != KindApp {
		return nil, errors.New("only a GitHub App credential can be checked this way")
	}
	var inst struct {
		Total         int `json:"total_count"`
		Installations []struct {
			ID        int64  `json:"id"`
			Selection string `json:"repository_selection"`
			Account   struct {
				ID int64 `json:"id"`
			} `json:"account"`
		} `json:"installations"`
	}
	if err := f.getJSON(ctx, "/user/installations?per_page=100", tok.Secret, &inst); err != nil {
		return nil, err
	}
	if inst.Total > maxInstallations || len(inst.Installations) != inst.Total {
		return nil, fmt.Errorf("the credential reaches %d installations of the app; too many to check", inst.Total)
	}
	r := &Reach{}
	for _, in := range inst.Installations {
		if in.ID <= 0 {
			return nil, errors.New("GitHub's installation list is malformed")
		}
		if me > 0 && in.Account.ID == me && in.Selection == "all" {
			r.All = true
		}
		total, seen := -1, 0
		for page := 1; seen != total; page++ {
			if page > maxReachPages {
				return nil, fmt.Errorf("an installation of the app reaches more than %d repositories; too many to check", maxReachPages*100)
			}
			var repos struct {
				Total int `json:"total_count"`
				Repos []struct {
					ID       int64  `json:"id"`
					FullName string `json:"full_name"`
					Size     *int64 `json:"size"`
				} `json:"repositories"`
			}
			path := "/user/installations/" + strconv.FormatInt(in.ID, 10) + "/repositories?per_page=100&page=" + strconv.Itoa(page)
			if err := f.getJSON(ctx, path, tok.Secret, &repos); err != nil {
				return nil, err
			}
			if total == -1 {
				total = repos.Total
			}
			if repos.Total != total || len(repos.Repos) == 0 && seen < total {
				return nil, errors.New("GitHub's repository list changed or is malformed while it was read")
			}
			for _, rp := range repos.Repos {
				if len(r.Names) < maxNames && len(rp.FullName) <= maxFullName {
					r.Names = append(r.Names, rp.FullName)
					if rp.Size != nil && *rp.Size == 0 {
						r.Empty = append(r.Empty, rp.FullName)
					}
				}
				if (id > 0 && rp.ID == id) || (id == 0 && strings.EqualFold(rp.FullName, fullName)) {
					r.Includes = true
				}
			}
			seen += len(repos.Repos)
			if seen > total {
				return nil, errors.New("GitHub's repository list is malformed")
			}
		}
		r.Repositories += total
	}
	r.Only = r.Includes && r.Repositories == 1
	return r, nil
}

func (f *Flow) getJSON(ctx context.Context, path string, tok *Secret, v any) error {
	status, _, body, err := f.get(ctx, path, tok)
	if err != nil {
		return err
	}
	defer zero(body)
	if status == http.StatusUnauthorized {
		return ErrNotAccepted
	}
	if status != http.StatusOK {
		return fmt.Errorf("GitHub's API answered HTTP %d", status)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return errors.New("GitHub's API response is not valid JSON")
	}
	return nil
}
