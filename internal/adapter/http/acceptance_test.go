package httpd

// The acceptance tests. Each one names the acceptance line it proves:
//
//  1. A test greps every admin handler and fails if it selects a person key, except /api/me.
//  2. The admin sees team totals only: no screen or API lists a person, their code or who used
//     an invite, and no admin route makes a personal link.
//  3. Every rate tile and response carries its volume; a rate without one fails the test.
//  4. Empty, one-person and three-person states render and say what is missing.
//  5. /me resolves from the bearer token only and returns one person's figures.
//  6. Writes are POST + token; the admin surface is behind the admin cookie.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// 1 — the handler-layer grep. The admin surface never names a person key; /api/me resolves it
// from the bearer token and is the single documented exception (me.go).
func TestAdminHandlersNeverSelectAPersonKey(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?i)pseudonym`)
	checked := 0
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "me.go" {
			// The documented exception: /api/me resolves the one person code from the
			// bearer token. It must still be the token resolver.
			if !strings.Contains(string(src), "ResolvePersonalToken") {
				t.Errorf("me.go is the /api/me exception but does not resolve the code from the bearer token")
			}
			continue
		}
		if name == "enroll.go" {
			// The public enrollment surface returns the new enrollment's code so the invite can
			// be spent. It is not an admin screen and never selects a person for display.
			continue
		}
		checked++
		if loc := re.FindIndex(src); loc != nil {
			line := 1 + strings.Count(string(src[:loc[0]]), "\n")
			t.Errorf("%s:%d selects a person key — the admin surface never names one; /api/me is the only exception", name, line)
		}
	}
	if checked == 0 {
		t.Fatal("no handler files checked")
	}
}

// 2 — the admin cannot single out a person. The roster is team totals; the invite table says
// used, not by whom; nothing on Settings or the roster API carries a code, full or short; and
// the routes that let an admin pick a code are gone.
func TestAdminSeesTeamTotalsOnly(t *testing.T) {
	e := newEnv(t)
	e.seedSmall()
	codes := []string{"aaaa1111code", "bbbb2222code", "cccc3333code"}
	ctx := t.Context()
	_, id, err := e.store.MintEnrollInvite(ctx, "Sam, backend", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.ConsumeEnrollInvite(ctx, id, codes[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.MintPersonalToken(ctx, codes[1]); err != nil {
		t.Fatal(err)
	}

	rec := e.get("/api/teams/roster")
	if rec.Code != 200 {
		t.Fatalf("roster status = %d", rec.Code)
	}
	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("roster json: %v", err)
	}
	if len(rows) != 1 || rows[0]["team"] != "Platform" || rows[0]["people"] != float64(3) {
		t.Fatalf("roster = %v, want one row: Platform, 3 people", rows)
	}
	for _, row := range rows {
		for k := range row {
			if k != "team" && k != "people" {
				t.Errorf("roster response carries %q — the admin sees team totals only", k)
			}
		}
	}

	page := e.get("/settings")
	if page.Code != 200 {
		t.Fatalf("settings status = %d", page.Code)
	}
	body := page.Body.String()
	i := strings.Index(body, `id="teamTotals"`)
	if i < 0 {
		t.Fatal("settings has no team totals table")
	}
	head := body[i:]
	if j := strings.Index(head, "</thead>"); j > 0 {
		head = head[:j]
	}
	for _, col := range []string{"Team", "People"} {
		if !strings.Contains(head, col) {
			t.Errorf("team totals table is missing column %q", col)
		}
	}
	if strings.Contains(body, "Used by") {
		t.Error("the invite table still says who used an invite")
	}
	for _, code := range codes {
		for _, form := range []string{code, "p-" + code[:4]} {
			if strings.Contains(body, form) || strings.Contains(rec.Body.String(), form) {
				t.Errorf("an admin surface shows the code %q", form)
			}
		}
	}

	// The routes that took a code from the admin are gone: no link minted for a chosen person,
	// no team set on a chosen code.
	for _, path := range []string{"/api/personal-links", "/api/personal-links/revoke", "/api/teams/roster"} {
		got := e.postForm(path, map[string]string{"code": codes[2], "team": "Solo"})
		if got.Code != http.StatusNotFound && got.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 404 or 405: the admin must not act on a chosen code", path, got.Code)
		}
		if strings.Contains(got.Body.String(), "/me#t=") {
			t.Errorf("POST %s returned a personal link", path)
		}
	}
}

// 3 — every rate carries its volume. The checker itself is negative-tested: a rate without a
// volume must fail it, or the acceptance is not proven.
func TestEveryRateCarriesItsVolume(t *testing.T) {
	// The checker must reject a rate with no volume.
	bad := rateFacts{name: "revert_rate", unit: "share", value: 0.1, volume: 0}
	if errs := rateVolumeErrors([]rateFacts{bad}); len(errs) == 0 {
		t.Fatal("the checker accepted a rate without its volume — the acceptance is not proven")
	}

	e := newEnv(t)
	e.seedFull()

	// The overview's eight tiles.
	ov, err := ui.OverviewView(t.Context(), fixedClock{t: testNow}, e.store, e.store, e.store, testWeek)
	if err != nil {
		t.Fatal(err)
	}
	rates := make([]rateFacts, 0, len(ov.Measures))
	for _, m := range ov.Measures {
		rates = append(rates, rateFacts{name: m.Key, unit: m.Unit, value: m.Value,
			volume: m.Volume, volumeLabel: m.VolumeLabel, notObserved: m.NotObserved})
	}
	if errs := rateVolumeErrors(rates); len(errs) > 0 {
		t.Errorf("overview rates without volumes: %v", errs)
	}

	// The delivery response: every rate in the summary and every row.
	*e.del.v = fullDeliveryView()
	var walk func(ms ...delivery.Measure)
	var got []rateFacts
	walk = func(ms ...delivery.Measure) {
		for _, m := range ms {
			got = append(got, rateFacts{name: m.Name, unit: m.Unit, value: m.Value,
				volume: m.Volume, volumeLabel: m.VolumeLabel, notObserved: m.NotObserved})
		}
	}
	s := e.del.v.Summary
	walk(s.Commits, s.PROpened, s.PRMerged, s.MedianMergeHours, s.RevertRate, s.CostPerCommit, s.ClaudeAssisted)
	for _, row := range e.del.v.Rows {
		walk(row.Commits, row.PROpened, row.PRMerged, row.MedianMergeHours, row.RevertRate, row.CostPerCommit, row.ClaudeAssisted)
	}
	if errs := rateVolumeErrors(got); len(errs) > 0 {
		t.Errorf("delivery rates without volumes: %v", errs)
	}

	// /me: the person's own rates carry their volumes in the JSON (seedFull enrolled the code).
	code := "aaaa1111code"
	token, err := e.store.MintPersonalToken(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	rec := meRequest(e, token)
	if rec.Code != 200 {
		t.Fatalf("/api/me status = %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		TrendsHTML string `json:"trends_html"`
		Metrics    []struct {
			Key         string  `json:"key"`
			Unit        string  `json:"unit"`
			Volume      float64 `json:"volume"`
			VolumeLabel string  `json:"volume_label"`
			NotObserved bool    `json:"not_observed"`
			Rate        bool    `json:"rate"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("/api/me json: %v", err)
	}
	// The switch over the person's own lines arrives drawn, opening on cost per session.
	for _, want := range []string{`id="me-cost" value="cost" checked`, "Cost per session", "Failed calls per 100", "<svg"} {
		if !strings.Contains(payload.TrendsHTML, want) {
			t.Errorf("/api/me trends_html lacks %q", want)
		}
	}
	meRates := []rateFacts{}
	for _, m := range payload.Metrics {
		if m.Rate {
			meRates = append(meRates, rateFacts{name: m.Key, unit: m.Unit, volume: m.Volume,
				volumeLabel: m.VolumeLabel, notObserved: m.NotObserved})
		}
	}
	if len(meRates) == 0 {
		t.Fatal("/api/me returned no rates to check")
	}
	if errs := rateVolumeErrors(meRates); len(errs) > 0 {
		t.Errorf("/api/me rates without volumes: %v", errs)
	}
}

// 4 — the designed states say what is missing: "below the floor", "not observed", "unpriced
// models", and the empty state points at the one-time developer invite.
func TestDesignedStatesSayWhatIsMissing(t *testing.T) {
	// Empty: no session yet — the invite path, no grid of zeros.
	empty := newEnv(t)
	body := mustPage(t, empty, "/")
	for _, want := range []string{"No session yet", "/settings#settings-invites", "one-time developer invite"} {
		if !strings.Contains(body, want) {
			t.Errorf("empty overview is missing %q", want)
		}
	}

	// Three people: every name below the floor folds into other, and the page says so.
	small := newEnv(t)
	small.seedSmall()
	art := mustPage(t, small, "/artifacts")
	for _, want := range []string{"other", "folded", "below the floor"} {
		if !strings.Contains(art, want) {
			t.Errorf("three-person artifacts page is missing %q", want)
		}
	}
	agg := mustPage(t, small, "/artifacts/aggregate/other")
	for _, want := range []string{"below the floor", "Before/after is not computed"} {
		if !strings.Contains(agg, want) {
			t.Errorf("the folded aggregate page is missing %q", want)
		}
	}
	active := mustPage(t, small, "/measure/active")
	if !strings.Contains(active, "a team below the floor has no row at all") {
		t.Error("three-person measure page does not say why a team has no row")
	}

	// One person: the same floor, said once, with the person count visible.
	one := newEnv(t)
	one.enroll("aaaa1111code", "")
	one.personWeek(testWeek, "aaaa1111code", 2, 10, 8, 1, 0, 0, 3.0, 1.0, 1, 0)
	one.teamWeek(testWeek, "Platform", 1, 2)
	oneBody := mustPage(t, one, "/measure/active")
	if !strings.Contains(oneBody, "a team below the floor has no row at all") {
		t.Error("one-person state does not say what is missing")
	}

	// Not observed: the adapter-off delivery page says "not observed", never 0%.
	off := newEnv(t)
	off.seedSmall()
	*off.del.v = countsOnlyDeliveryView()
	del := mustPage(t, off, "/delivery")
	for _, want := range []string{"not observed", delivery.CountsOnlyNote} {
		if !strings.Contains(del, want) {
			t.Errorf("adapter-off delivery page is missing %q", want)
		}
	}
	if strings.Contains(withoutCopy(del), "0%") {
		t.Error("adapter-off delivery page shows 0% — not observed is not zero")
	}

	// Unpriced models: zero money with tokens reads "unpriced models", never $0.00.
	up := newEnv(t)
	up.enroll("aaaa1111code", "")
	up.personWeek(testWeek, "aaaa1111code", 2, 120, 8, 1, 0, 0, 0, 0, 4, 0) // cost 0, turns 120
	*up.del.v = unpricedDeliveryView()
	upBody := mustPage(t, up, "/")
	if !strings.Contains(upBody, "unpriced models") {
		t.Error("zero cost with tokens does not read 'unpriced models'")
	}
	if strings.Contains(withoutCopy(upBody), "$0.00") {
		t.Error("zero cost rendered as $0.00 — unpriced is never zero money")
	}
	delBody := mustPage(t, up, "/delivery")
	if !strings.Contains(delBody, "unpriced models") {
		t.Error("delivery cost per commit does not read 'unpriced models' when money is zero")
	}
	if strings.Contains(withoutCopy(delBody), "$0.00") {
		t.Error("delivery rendered $0.00 for unpriced models")
	}
}

// 5 — /me: the bearer token resolves to exactly one person and returns only their figures.
func TestMeResolvesOnlyFromTheBearerToken(t *testing.T) {
	e := newEnv(t)
	mine, other := "aaaa1111code", "bbbb2222code"
	e.enroll(mine, "")
	e.enroll(other, "")
	e.personWeek(testWeek, mine, 4, 40, 30, 3, 1, 1, 12.25, 2.0, 2, 1)
	e.personWeek(testWeek, other, 77, 770, 50, 9, 4, 3, 99.0, 0, 7, 5)

	token, err := e.store.MintPersonalToken(t.Context(), mine)
	if err != nil {
		t.Fatal(err)
	}

	// No token, no data.
	if rec := e.raw(meRequestRaw("")); rec.Code != 401 {
		t.Errorf("no bearer token: status = %d, want 401", rec.Code)
	}
	if rec := e.raw(meRequestRaw("wrong-token")); rec.Code != 401 {
		t.Errorf("wrong bearer token: status = %d, want 401", rec.Code)
	}

	rec := meRequest(e, token)
	if rec.Code != 200 {
		t.Fatalf("/api/me status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	// My figures are there; the other person's unique figures are not.
	for _, want := range []string{"12.25", "p-aaaa"} {
		if !strings.Contains(body, want) {
			t.Errorf("/api/me is missing own figure %q", want)
		}
	}
	for _, forbidden := range []string{"99.00", "77", "p-bbbb"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("/api/me leaked another person's figure %q", forbidden)
		}
	}
}

// 6 — auth: the admin surface is behind the admin token, writes are POST + token, and the bind
// guard refuses a public bind without one.
func TestAdminGateAndWriteToken(t *testing.T) {
	e := newEnv(t)

	if rec := e.raw(httptest.NewRequest("GET", "/", nil)); rec.Code != 401 {
		t.Errorf("no token: status = %d, want 401", rec.Code)
	}

	// A browser without the cookie is sent to the login form.
	browse := httptest.NewRequest("GET", "/", nil)
	browse.Header.Set("Accept", "text/html,application/xhtml+xml")
	if rec := e.raw(browse); rec.Code != 303 || rec.Header().Get("Location") != "/login" {
		t.Errorf("browser without cookie: status %d to %q, want 303 to /login", rec.Code, rec.Header().Get("Location"))
	}

	// A token in the address is not a login: the form comes back and no cookie is set.
	viaURL := e.raw(httptest.NewRequest("GET", "/login?t="+testToken, nil))
	if viaURL.Code != 200 || len(viaURL.Result().Cookies()) != 0 || !strings.Contains(viaURL.Body.String(), `type="password" name="token"`) {
		t.Errorf("GET /login?t=: status %d, cookies %v; want the form and no cookie", viaURL.Code, viaURL.Result().Cookies())
	}

	// The form posts the token; the answer is the HttpOnly cookie and a redirect.
	login := e.raw(loginRequest(testToken))
	if login.Code != 303 {
		t.Fatalf("login status = %d, want 303", login.Code)
	}
	found := false
	for _, c := range login.Result().Cookies() {
		if c.Name == adminCookieName && c.Value == testToken && c.HttpOnly {
			found = true
		}
	}
	if !found {
		t.Error("login did not set the HttpOnly admin cookie")
	}
	if rec := e.raw(loginRequest("nope")); rec.Code != 401 || !strings.Contains(rec.Body.String(), "loginFailed") || len(rec.Result().Cookies()) != 0 {
		t.Errorf("bad token login: status = %d, want 401 with the form and no cookie", rec.Code)
	}

	// A write without the token is refused; with it, the change is audited.
	if rec := e.raw(httptest.NewRequest("POST", "/api/settings/floor", nil)); rec.Code != 401 {
		t.Errorf("write without token: status = %d, want 401", rec.Code)
	}
	if rec := e.get("/api/settings/floor"); rec.Code != 405 && rec.Code != 401 {
		t.Errorf("write as GET: status = %d, want 405", rec.Code)
	}
	rec := e.postForm("/api/settings/floor", map[string]string{"min_group_size": "5", "retention_days": "120"})
	if rec.Code != 303 {
		t.Fatalf("write with token: status = %d, body %s", rec.Code, rec.Body.String())
	}
	var auditN int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM settings_audit WHERE key = 'retention_days'`).Scan(&auditN); err != nil {
		t.Fatal(err)
	}
	if auditN != 1 {
		t.Errorf("settings_audit rows for retention_days = %d, want 1 — every change is audited", auditN)
	}

	// The bind guard: loopback without a token is fine; a public bind without one is refused.
	if err := LoopbackOrToken("127.0.0.1", ""); err != nil {
		t.Errorf("loopback bind refused: %v", err)
	}
	if err := LoopbackOrToken("0.0.0.0", ""); err == nil {
		t.Error("public bind without a token was allowed")
	}
	if err := LoopbackOrToken("0.0.0.0", "some-token"); err != nil {
		t.Errorf("public bind with a token refused: %v", err)
	}
}

// ---- helpers ------------------------------------------------------------------------------

// rateFacts is one rate as the checker sees it, from any of the three surfaces.
type rateFacts struct {
	name        string
	unit        string
	value       float64
	volume      float64
	volumeLabel string
	notObserved bool
}

// isRate mirrors ui.IsRate: a share, a per-100, a time rate, or money per unit.
func isRate(f rateFacts) bool {
	switch f.unit {
	case "per-100", "share", "hours":
		return true
	}
	return f.name == "cpc" || f.name == "cost_per_commit"
}

// rateVolumeErrors returns one error per rate that lost its volume.
func rateVolumeErrors(rates []rateFacts) []string {
	var errs []string
	for _, r := range rates {
		if !isRate(r) {
			continue
		}
		if r.volumeLabel == "" {
			errs = append(errs, r.name+": no volume label")
			continue
		}
		if !r.notObserved && r.volume <= 0 {
			errs = append(errs, r.name+": rate without its volume")
		}
	}
	return errs
}

// withoutCopy strips the honest copy that literally names the forbidden renderings ("never
// $0.00", "never 0%") so the assertion tests rendered VALUES, not the captions.
func withoutCopy(body string) string {
	for _, copy := range []string{"never $0.00", "never 0%"} {
		body = strings.ReplaceAll(body, copy, "")
	}
	return body
}

func mustPage(t *testing.T, e *env, path string) string {
	t.Helper()
	rec := e.get(path)
	if rec.Code != 200 {
		t.Fatalf("GET %s: status = %d, body %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func meRequest(e *env, token string) *httptest.ResponseRecorder {
	return e.raw(meRequestRaw(token))
}

func meRequestRaw(token string) *http.Request {
	req := httptest.NewRequest("GET", "/api/me", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}
