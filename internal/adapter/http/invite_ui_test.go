package httpd

// The Settings side of the invite flow: minting returns a one-time link, the settings page lists
// the invite without the raw token, and revocation makes it unusable. This is the admin path a
// real owner uses; the developer path is covered by TestInviteEnrollIsOneTime.

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestSettingsMintsAndRevokesDeveloperInvites(t *testing.T) {
	e := newEnv(t)

	// A shared enrollment token left in an old config.json is not an admin credential.
	if rec := e.raw(loginRequest("old-enroll-token")); rec.Code != http.StatusUnauthorized {
		t.Errorf("old enroll token login status = %d, want 401", rec.Code)
	}

	rec := e.postForm("/api/enroll-invites", map[string]string{"label": "Sam, backend"})
	if rec.Code != http.StatusOK {
		t.Fatalf("mint status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Developer invite") {
		t.Fatalf("mint response is not the once page: %s", body)
	}
	m := regexp.MustCompile(`enroll\.sh\?i=([0-9a-f]{64})`).FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("mint response does not carry a raw invite: %s", body)
	}
	raw := m[1]

	rows, err := e.store.ListEnrollInvites(context.Background())
	if err != nil {
		t.Fatalf("list invites: %v", err)
	}
	if len(rows) != 1 || rows[0].Label != "Sam, backend" || rows[0].UsedAt != 0 {
		t.Fatalf("invite rows = %+v, want one active row", rows)
	}
	page := mustPage(t, e, "/settings")
	if !strings.Contains(page, "Sam, backend") || !strings.Contains(page, "settings-invites") {
		t.Fatal("settings page does not show the invite group or the label")
	}
	if strings.Contains(page, raw) {
		t.Fatal("settings page leaked the raw invite token")
	}

	rec = e.postForm("/api/enroll-invites/revoke", map[string]string{"id": rows[0].ID})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("revoke status = %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := e.store.ResolveEnrollInvite(context.Background(), raw); err == nil {
		t.Fatal("revoked invite still resolves")
	}
}
