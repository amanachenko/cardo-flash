package httpd

// The per-developer invite path: an owner mints one link, the developer spends it once, and a
// used link cannot open the script or enroll again. Invites are the only way to enroll.

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

func TestInviteEnrollIsOneTime(t *testing.T) {
	srv := startServer(t, "srv-invite")
	raw, id, err := srv.store.MintEnrollInvite(context.Background(), "Sam, backend", time.Hour)
	if err != nil {
		t.Fatalf("mint invite: %v", err)
	}
	if raw == "" || id == "" {
		t.Fatal("mint returned empty token or id")
	}

	scriptURL := srv.ts.URL + "/enroll.sh?i=" + raw
	res, err := http.Get(scriptURL)
	if err != nil {
		t.Fatalf("get invite script: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("invite script status = %d, want 200", res.StatusCode)
	}
	if !strings.Contains(string(body), "?i="+raw) {
		t.Error("the generated script does not carry the invite path")
	}

	machine := newDevMachine(t)
	machine.client.API = NewEnrollClient(srv.ts.URL)
	_, err = machine.client.Enroll(context.Background(), enroll.Options{
		ServerURL:  srv.ts.URL,
		ServerID:   "srv-invite",
		Token:      raw,
		Email:      "sam@example.org",
		AppVersion: "0.2.0",
	})
	if err != nil {
		t.Fatalf("invite enroll: %v", err)
	}

	// The same link is spent for enrollment. Re-running it gets the script an enrolled machine
	// needs (--me and --remove), which carries neither the invite nor any token.
	res, err = http.Get(scriptURL)
	if err != nil {
		t.Fatalf("get spent invite: %v", err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("spent invite script status = %d, want 200 for --me and --remove", res.StatusCode)
	}
	spent := string(body)
	if strings.Contains(spent, raw) {
		t.Error("the script for a spent invite still carries the invite")
	}
	for _, token := range []string{"INVITE=", srv.cfg.IngestToken} {
		if strings.Contains(spent, token) {
			t.Errorf("the script for a spent invite carries %s", token)
		}
	}
	if !strings.Contains(spent, "--me | --remove) ;;") {
		t.Error("the script for a spent invite does not limit itself to --me and --remove")
	}
	if _, err := srv.store.ResolveEnrollInvite(context.Background(), raw); err == nil {
		t.Error("spent invite still resolves for enrollment")
	}

	// Nor does it enroll under the old ?t= name.
	res, err = http.Get(srv.ts.URL + "/enroll.sh?t=" + raw)
	if err != nil {
		t.Fatalf("get spent invite as ?t=: %v", err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(body), "INVITE=") {
		t.Error("a spent invite under ?t= still gets an enrollment script")
	}

	// The owner's list shows the spend without the raw token, and without the label: its use
	// time matches the enrollment's, so a name kept beside it would name the pseudonym.
	rows, err := srv.store.ListEnrollInvites(context.Background())
	if err != nil {
		t.Fatalf("list invites: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != id || rows[0].UsedAt == 0 {
		t.Fatalf("invite list = %+v, want one used row", rows)
	}
	if rows[0].Label != "" {
		t.Errorf("the used invite still carries its label %q", rows[0].Label)
	}
	var reservation sql.NullString
	if err := srv.store.DB().QueryRow(`SELECT reservation FROM enroll_invites WHERE id = ?`, id).Scan(&reservation); err != nil || reservation.Valid {
		t.Errorf("the used invite still holds a reservation %v (%v)", reservation, err)
	}
}
