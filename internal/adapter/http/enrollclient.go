// The developer-machine half of the enrollment HTTP surface: the two calls a developer machine makes (the
// /healthz gate and the one-time POST /v1/enroll). It satisfies internal/app/enroll.ServerAPI;
// cmd wires it into the enrollment client. Outbound only — this is the developer machine's HTTP.
package httpd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

// EnrollClient talks to exactly one server.
type EnrollClient struct {
	base string
	hc   *http.Client
}

// NewEnrollClient returns an enrollment client for serverURL. The timeout is generous for a loaded LAN
// server and small enough that a dead address fails the gate quickly.
func NewEnrollClient(serverURL string) *EnrollClient {
	return &EnrollClient{
		base: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		// A redirect is answered, not followed: a 307 or 308 would send the email and the invite
		// again to an address CheckServerURL never saw.
		hc: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Health runs the gate: GET /healthz must answer as a healthy cardo-flash server with a salt in
// place. Transport errors come back as errors — "the server is down" is the caller's refusal.
func (c *EnrollClient) Health(ctx context.Context) (enroll.Health, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/healthz", nil)
	if err != nil {
		return enroll.Health{}, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return enroll.Health{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return enroll.Health{}, err
	}
	var got healthResponse
	if err := json.Unmarshal(body, &got); err != nil {
		return enroll.Health{}, fmt.Errorf("not a cardo-flash server at %s", c.base)
	}
	if resp.StatusCode != http.StatusOK {
		return enroll.Health{OK: false, DB: got.DB, ServerID: got.ServerID, SaltVersion: got.SaltVersion, Version: got.Version}, nil
	}
	return enroll.Health{OK: got.OK, DB: got.DB, ServerID: got.ServerID, SaltVersion: got.SaltVersion, Version: got.Version}, nil
}

// Enroll posts the email once with the token. The email exists in exactly one request body and
// is never written anywhere on this side; the token is dropped after this call returns.
func (c *EnrollClient) Enroll(ctx context.Context, email, token, appVersion string) (enroll.Result, error) {
	payload, err := json.Marshal(enrollRequest{Email: email, Token: token, AppVersion: appVersion})
	if err != nil {
		return enroll.Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/enroll", bytes.NewReader(payload))
	if err != nil {
		return enroll.Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return enroll.Result{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return enroll.Result{}, err
	}
	if resp.StatusCode != http.StatusOK {
		// The server's messages carry no email and no token (enroll.go), so echoing them back
		// to the developer who sent the POST is safe.
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return enroll.Result{}, fmt.Errorf("server answered %d: %s", resp.StatusCode, msg)
	}
	var got enrollResponse
	if err := json.Unmarshal(body, &got); err != nil {
		return enroll.Result{}, fmt.Errorf("parse enrollment answer: %w", err)
	}
	return enroll.Result{ServerID: got.ServerID, Name: got.Name, MeURL: got.MeURL, MeKey: got.MeKey, IngestToken: got.IngestToken}, nil
}

// RenewMe presents the key this machine kept at enrollment and returns the new link to its
// person's own page. The key travels in the Authorization header, never in a URL.
func (c *EnrollClient) RenewMe(ctx context.Context, key string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/me", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return "", fmt.Errorf("server answered %d: %s", resp.StatusCode, msg)
	}
	var got meLinkResponse
	if err := json.Unmarshal(body, &got); err != nil || got.MeURL == "" {
		return "", fmt.Errorf("parse the server's answer: no link in it")
	}
	return got.MeURL, nil
}
