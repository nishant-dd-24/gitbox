package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/version"
)

// Revocation is what GitHub showed when Gitbox asked it to revoke a
// credential (D-073 b). Only RevokeConfirmed means the credential no
// longer works; RevokeRequested means GitHub accepted the request, which
// it carries out later.
type Revocation int

const (
	// RevokeNotDone: GitHub did not accept the request (refused, rate
	// limited, unreachable). The credential works until it expires.
	RevokeNotDone Revocation = iota
	// RevokeRequested: GitHub answered 202 Accepted, but the credential
	// still worked, or could not be checked, when Gitbox last looked.
	RevokeRequested
	// RevokeConfirmed: after the 202, GitHub refused the credential
	// itself with 401.
	RevokeConfirmed
)

// revokeChecks are the pauses before each look at whether GitHub has
// carried out an accepted revocation; GitHub queues it.
var revokeChecks = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

// Revoke asks GitHub to revoke tok through POST /credentials/revoke, which
// takes the credential itself and no authentication (GitHub refuses an
// authenticated call with 403). GitHub notifies the account's owner each
// time. The request is sent once: GitHub allows 60 an hour per address.
// After a 202 it checks GET /user with the credential and reports
// RevokeConfirmed only on 401. The error says why the result is not
// RevokeConfirmed; it never holds the credential.
func (f *Flow) Revoke(ctx context.Context, tok *Token) (Revocation, error) {
	if f.Endpoints.API == "" {
		return RevokeNotDone, errors.New("no GitHub API address configured")
	}
	if tok == nil || tok.Secret == nil {
		return RevokeNotDone, errors.New("no credential")
	}
	status, err := f.postRevoke(ctx, tok.Secret)
	if err != nil {
		return RevokeNotDone, err
	}
	switch status {
	case http.StatusAccepted:
	case http.StatusUnprocessableEntity:
		return RevokeNotDone, errors.New("GitHub refused the request (HTTP 422: not valid, or too many requests from this address)")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return RevokeNotDone, fmt.Errorf("GitHub refused the request (HTTP %d: limit of 60 an hour from this address, or not allowed)", status)
	default:
		return RevokeNotDone, fmt.Errorf("GitHub answered HTTP %d", status)
	}
	last := errors.New("not checked")
	for _, pause := range revokeChecks {
		if err := f.sleep(ctx, pause); err != nil {
			return RevokeRequested, fmt.Errorf("GitHub accepted it; checking stopped: %w", err)
		}
		status, _, body, err := f.get(ctx, "/user", tok.Secret)
		zero(body)
		switch {
		case err != nil:
			return RevokeRequested, fmt.Errorf("GitHub accepted it; checking failed: %w", err)
		case status == http.StatusUnauthorized:
			return RevokeConfirmed, nil
		case status == http.StatusOK:
			last = errors.New("GitHub accepted it, and the credential still worked when last checked")
		default:
			return RevokeRequested, fmt.Errorf("GitHub accepted it; checking it answered HTTP %d", status)
		}
	}
	return RevokeRequested, last
}

var errBadForm = errors.New("the credential has an unexpected form")

// postRevoke sends {"credentials":["<token>"]} with no Authorization
// header. The body is built in a buffer that is zeroed afterwards.
func (f *Flow) postRevoke(ctx context.Context, s *Secret) (int, error) {
	endpoint := strings.TrimRight(f.Endpoints.API, "/") + "/credentials/revoke"
	var status int
	err := s.Use(func(b []byte) error {
		if !tokenRE.Match(b) {
			// JSON-safe by construction; refuse anything else rather
			// than escape a credential.
			return errBadForm
		}
		body := make([]byte, 0, len(b)+24)
		body = append(body, `{"credentials":["`...)
		body = append(body, b...)
		body = append(body, `"]}`...)
		defer zero(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "gitbox/"+version.Version)
		resp, err := f.HTTP.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		status = resp.StatusCode
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return 0, context.Cause(ctx)
		}
		if errors.Is(err, ErrWiped) {
			return 0, err
		}
		if errors.Is(err, errBadForm) {
			return 0, err
		}
		// The URL holds no secret, and the body is not part of the error.
		return 0, fmt.Errorf("cannot reach GitHub's API: %w", err)
	}
	return status, nil
}
