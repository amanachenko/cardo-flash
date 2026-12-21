package httpd

// No cardo-flash hook can approve anything. Claude Code acts on a PermissionRequest hook's answer
// (allow, deny, or a changed tool input), so enroll never registers that hook, the server never
// asks a machine to, and Settings offers no switch for it. A machine that registered it under an
// earlier release has it taken out on its next enrollment; the developer's own PermissionRequest
// hook stays.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

// A server whose database still holds the switch from an earlier release, set to on, does not
// pass it on: the enroll answer names no permission hook.
func TestEnrollAnswerNeverAsksForThePermissionHook(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings enrollSettings
	}{
		{"no settings", nil},
		{"unset", fakeSettingsStore{}},
		{"left on by an earlier release", fakeSettingsStore{"permission_hook": "on"}},
	} {
		mux := enrollMux(&recordingEnroller{}, enrollConfig(), tc.settings)
		rec := do(mux, httptest.NewRequest(http.MethodPost, "/v1/enroll",
			strings.NewReader(`{"email": "dev.person@example.org", "token": "test-token", "app_version": "0.2.0"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", tc.name, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "permission") {
			t.Errorf("%s: the enroll answer names a permission hook: %s", tc.name, rec.Body)
		}
	}
}

func TestSettingsHasNoPermissionHookSwitch(t *testing.T) {
	e := newEnv(t)
	if page := mustPage(t, e, "/settings"); strings.Contains(page, "permission_hook") || strings.Contains(page, "Permission hook") {
		t.Error("/settings still shows a permission hook switch")
	}
	if rec := e.postForm("/api/settings/developers", map[string]string{"permission_hook": "on"}); rec.Code != http.StatusBadRequest {
		t.Errorf("POST /api/settings/developers: status = %d, want 400 (no such settings group)", rec.Code)
	}
	if got, _ := e.store.Get(context.Background(), "permission_hook"); got != "" {
		t.Errorf("stored permission_hook = %q, want nothing saved", got)
	}
}

// A machine whose settings hold our PermissionRequest hook (an enrollment from a release that
// could register it) loses it on the next enrollment and keeps the eight others, while the
// developer's own PermissionRequest hook stays where it was.
func TestEnrollTakesOutAnEarlierPermissionHook(t *testing.T) {
	srv := startServer(t, "srv-1")
	ctx := context.Background()
	machine := newDevMachine(t)
	if err := os.WriteFile(machine.settingsPath, []byte(unrelatedSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	machine.client.API = NewEnrollClient(srv.ts.URL)
	opts := enroll.Options{ServerURL: srv.ts.URL, ServerID: "srv-1", Token: srv.invite(t),
		Email: "dev.person@example.org", AppVersion: "0.2.0"}
	if _, err := machine.client.Enroll(ctx, opts); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	doc, _ := readSettings(t, machine.settingsPath)
	if events, _, _ := serverHookGroups(t, doc); events != 8 {
		t.Fatalf("first enrollment: our events = %d, want 8", events)
	}
	hooks := doc["hooks"].(map[string]any)
	if _, ok := hooks["PermissionRequest"]; ok {
		t.Fatal("first enrollment registered PermissionRequest")
	}

	// What an earlier release wrote with its switch on: our group under PermissionRequest,
	// beside the developer's own hook for that event.
	ours := hooks["SessionEnd"].([]any)
	theirs := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "their-permission-hook.sh"}}}
	hooks["PermissionRequest"] = []any{theirs, ours[len(ours)-1]}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(machine.settingsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	opts.Token = srv.invite(t)
	if _, err := machine.client.Enroll(ctx, opts); err != nil {
		t.Fatalf("enroll again: %v", err)
	}
	doc, _ = readSettings(t, machine.settingsPath)
	if events, _, _ := serverHookGroups(t, doc); events != 8 {
		t.Errorf("after enrolling again: our events = %d, want 8", events)
	}
	left, _ := doc["hooks"].(map[string]any)["PermissionRequest"].([]any)
	if len(left) != 1 {
		t.Fatalf("PermissionRequest after enrolling again = %v, want only the developer's own hook", left)
	}
	if enc, _ := json.Marshal(left[0]); !strings.Contains(string(enc), "their-permission-hook.sh") {
		t.Errorf("PermissionRequest after enrolling again = %s, want the developer's own hook", enc)
	}
}
