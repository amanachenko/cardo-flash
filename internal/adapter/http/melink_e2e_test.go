package httpd

// A person's own page, end to end: the link goes only to the machine that enrolled, that machine
// keeps a key that can ask for a new link, and nothing the admin holds can do either.

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

func TestOnlyThePersonGetsTheirPage(t *testing.T) {
	srv := startServer(t, "srv-me")
	ctx := context.Background()
	invite, _, err := srv.store.MintEnrollInvite(ctx, "Sam", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	machine := newDevMachine(t)
	machine.client.API = NewEnrollClient(srv.ts.URL)
	rep, err := machine.client.Enroll(ctx, enroll.Options{
		ServerURL: srv.ts.URL, ServerID: "srv-me", Token: invite,
		Email: "sam@example.org", AppVersion: "0.2.0",
	})
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}

	// The enrolling machine gets the link, and it opens this person's page.
	prefix := srv.ts.URL + "/me#t="
	if !strings.HasPrefix(rep.MeURL, prefix) {
		t.Fatalf("enrollment gave no page link: %q", rep.MeURL)
	}
	first := strings.TrimPrefix(rep.MeURL, prefix)
	code, err := srv.store.ResolvePersonalToken(ctx, first)
	if err != nil || code == "" {
		t.Fatalf("the link from enrollment does not open a page: %v", err)
	}

	// The machine keeps the key and no other secret: not the invite, the email or the link.
	bind, ok, err := enroll.ReadBinding(machine.statePath)
	if err != nil || !ok || bind.MeKey == "" {
		t.Fatalf("client.json has no key to ask for a new link: %+v, %v", bind, err)
	}
	state, err := os.ReadFile(machine.statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{invite, "sam@example.org", first} {
		if strings.Contains(string(state), secret) {
			t.Errorf("client.json carries %q", secret)
		}
	}

	// --me: a new link opens the same page, and the old one stops opening.
	again, err := machine.client.Me(ctx)
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	second := strings.TrimPrefix(again, prefix)
	if !strings.HasPrefix(again, prefix) || second == first {
		t.Fatalf("--me gave %q, want a new link", again)
	}
	if _, err := srv.store.ResolvePersonalToken(ctx, first); err == nil {
		t.Error("the old link still opens after --me")
	}
	if got, err := srv.store.ResolvePersonalToken(ctx, second); err != nil || got != code {
		t.Errorf("the new link opens %q, %v; want the same person's page", got, err)
	}

	// No other secret on the server gets a link: not the admin token, the ingest token, the
	// spent invite, the old link or a made-up key.
	for name, key := range map[string]string{
		"no key": "", "made-up key": strings.Repeat("0", 64), "admin token": srv.cfg.AdminToken,
		"ingest token": srv.cfg.IngestToken, "spent invite": invite, "old link": first,
	} {
		req, _ := http.NewRequest(http.MethodPost, srv.ts.URL+"/v1/me", nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: POST /v1/me = %d, want 401", name, res.StatusCode)
		}
	}

	// The database holds hashes only: no raw link and no raw key.
	for _, path := range []string{srv.dbPath, srv.dbPath + "-wal"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for name, secret := range map[string]string{"key": bind.MeKey, "first link": first, "second link": second} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds the raw %s", path, name)
			}
		}
	}

	// Enrolling the same person again, from a second machine, moves the key there: the first
	// machine's key stops working and says what to do.
	invite2, _, err := srv.store.MintEnrollInvite(ctx, "Sam, laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	other := newDevMachine(t)
	other.client.API = NewEnrollClient(srv.ts.URL)
	if _, err := other.client.Enroll(ctx, enroll.Options{
		ServerURL: srv.ts.URL, ServerID: "srv-me", Token: invite2,
		Email: "sam@example.org", AppVersion: "0.2.0",
	}); err != nil {
		t.Fatalf("second machine: %v", err)
	}
	if _, err := machine.client.Me(ctx); err == nil || !strings.Contains(err.Error(), "enroll it again") {
		t.Errorf("first machine after the second enrolled: %v, want the unknown-key answer", err)
	}
	if _, err := other.client.Me(ctx); err != nil {
		t.Errorf("second machine: %v", err)
	}
}
