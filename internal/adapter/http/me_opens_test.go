package httpd

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Minting a link is audited, and every open of /api/me is logged and shown back on the
// page: "you" for the link alone, "admin" when the browser also holds the admin cookie.
func TestMeListsWhoOpenedIt(t *testing.T) {
	e := newEnv(t)
	code := "aaaa1111code"
	e.enroll(code, "")
	token, err := e.store.MintPersonalToken(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	var minted int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM settings_audit WHERE key = 'personal_link' AND new_value = 'minted'`).Scan(&minted); err != nil {
		t.Fatal(err)
	}
	if minted != 1 {
		t.Errorf("mint audit rows = %d, want 1", minted)
	}

	if rec := meRequest(e, token); rec.Code != 200 {
		t.Fatalf("/api/me: %d", rec.Code)
	}
	req := meRequestRaw(token)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: testToken})
	rec := e.raw(req)
	if rec.Code != 200 {
		t.Fatalf("/api/me as admin: %d", rec.Code)
	}
	var out meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Opens) != 2 {
		t.Fatalf("opens = %+v, want 2", out.Opens)
	}
	roles := map[string]bool{out.Opens[0].Role: true, out.Opens[1].Role: true}
	if !roles["you"] || !roles["admin"] {
		t.Errorf("roles = %v, want one you and one admin", roles)
	}

	// A wrong admin cookie is not the admin.
	req = meRequestRaw(token)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: "not-the-token"})
	e.raw(req)
	var admins int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM personal_token_opens WHERE role = 'admin'`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if admins != 1 {
		t.Errorf("admin opens = %d, want 1", admins)
	}
}
