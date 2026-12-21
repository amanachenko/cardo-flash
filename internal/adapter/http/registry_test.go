package httpd

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// A change to something people already use is recorded with what it changed: an artifact, the
// organization's CLAUDE.md or one repository's. A change that does not say what it touched, or
// says it badly, is refused; a plain hand entry carries no goal.
func TestRecordedChangesNameWhatTheyChanged(t *testing.T) {
	e := newEnv(t)
	base := func(extra map[string]string) map[string]string {
		f := map[string]string{"day": "2026-04-07", "title": "Added a staging check", "back": "/artifacts/rollouts"}
		for k, v := range extra {
			f[k] = v
		}
		return f
	}
	for _, bad := range []map[string]string{
		{"what": "artifact"},
		{"what": "artifact", "artifact": "deploy-check"},
		{"what": "repo"},
		{"what": "team"},
		{"what": "org", "goal": "fewer-bugs"},
		{"target": "claude-md:team"},
	} {
		if rec := e.postForm("/api/timeline", base(bad)); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: status %d, want 400", bad, rec.Code)
		}
	}
	for _, ok := range []map[string]string{
		{"what": "artifact", "artifact": "deploy-check", "kind": "command", "goal": "loops"},
		{"what": "org", "goal": "start"},
		{"what": "settings", "goal": "start"},
		{"what": "repo", "repo": "example/payments-api"},
		{"goal": "cost", "title": "Team event"},
	} {
		rec := e.postForm("/api/timeline", base(ok))
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/artifacts/rollouts?notice=") {
			t.Fatalf("%v: status %d, Location %q", ok, rec.Code, loc)
		}
	}
	rows, err := e.store.DB().Query(`SELECT title, COALESCE(target, ''), COALESCE(goal, '') FROM timeline_entries ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var title, target, goal string
		if err := rows.Scan(&title, &target, &goal); err != nil {
			t.Fatal(err)
		}
		got = append(got, title+"|"+target+"|"+goal)
	}
	want := []string{
		"Added a staging check|artifact:command/deploy-check|loops",
		"Added a staging check|claude-md:org|start",
		"Added a staging check|settings:org|start",
		"Added a staging check|claude-md:repo:example/payments-api|",
		"Team event||",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("stored:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	body := e.get("/artifacts/rollouts").Body.String()
	for _, s := range []string{`href="/artifacts/command/deploy-check`, `the organization&#39;s CLAUDE.md`, `CLAUDE.md in example/payments-api`, `Smaller starting context`} {
		if !strings.Contains(body, s) {
			t.Errorf("the registry lacks %q", s)
		}
	}
	if strings.Contains(body, "Team event") {
		t.Error("the registry lists a hand entry; it belongs on the Timeline")
	}
	if tl := e.get("/timeline").Body.String(); !strings.Contains(tl, `<td class="tl-kind">change</td>`) || !strings.Contains(tl, "Rollouts and changes") {
		t.Error("the Timeline does not show the recorded changes as changes")
	}
}

// Rollouts are registered and edited on Artifacts › Rollouts and changes, which the form returns
// to. Settings no longer carries the rollout table or the hand entries; it points to their pages.
func TestRolloutsLiveOnTheArtifactsPage(t *testing.T) {
	e := newEnv(t)
	rec := e.postForm("/api/rollouts", map[string]string{"artifact": "deploy-check", "kind": "command", "arrived_at": "2026-03-02", "mode": "org", "back": "/artifacts/rollouts"})
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/artifacts/rollouts?notice=") {
		t.Fatalf("add: status %d, Location %q", rec.Code, loc)
	}
	if rec := e.postForm("/api/rollouts", map[string]string{"artifact": "x", "kind": "skill", "arrived_at": "March", "mode": "org"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a day that is not a date: status %d, want 400", rec.Code)
	}
	body := e.get("/artifacts/rollouts").Body.String()
	for _, s := range []string{`aria-current="page">Rollouts and changes`, `deploy-check</b></a><small>command</small>`, `the organization</td>`, `The usual for its kind`, `id="rolloutForm"`, `id="changeForm"`} {
		if !strings.Contains(body, s) {
			t.Errorf("the registry lacks %q", s)
		}
	}
	if strings.Contains(body, "<fieldset disabled>") {
		t.Error("the live registry's forms are disabled")
	}
	if list := e.get("/artifacts").Body.String(); !strings.Contains(list, `href="/artifacts/rollouts"`) {
		t.Error("the Artifacts list has no tab to Rollouts and changes")
	}
	set := e.get("/settings").Body.String()
	for _, gone := range []string{`id="rolloutTable"`, `id="timelineTable"`, `id="settings-timeline"`, `action="/api/rollouts"`} {
		if strings.Contains(set, gone) {
			t.Errorf("Settings still has %s", gone)
		}
	}
	if !strings.Contains(set, `href="/artifacts/rollouts"`) {
		t.Error("Settings does not point to Rollouts and changes")
	}
}

// On a demo the registry and the Timeline show their forms disabled: a write would land in the
// live data, not in the demo on screen.
func TestRegistryFormsAreDisabledOnADemo(t *testing.T) {
	e := newEnv(t)
	if err := e.store.PutRollout(context.Background(), ui.RolloutRow{Artifact: "deploy-check", Kind: "command", Arrived: "2026-03-02", Mode: "org"}); err != nil {
		t.Fatal(err)
	}
	e.demo = DemoInfo{Active: true, Invented: true, Name: "acme", Title: "Acme"}
	e.mux = http.NewServeMux()
	e.wire()
	body := e.get("/artifacts/rollouts").Body.String()
	if strings.Count(body, "<fieldset disabled>") != 2 || !strings.Contains(body, "a demo is never written to") {
		t.Error("the demo registry's forms are not disabled with the reason")
	}
	if strings.Contains(body, `action="/api/rollouts/delete"`) {
		t.Error("the demo registry offers Delete")
	}
	if tl := e.get("/timeline").Body.String(); !strings.Contains(tl, `<fieldset disabled>`) {
		t.Error("the demo Timeline's hand-entry form is not shown disabled")
	}
}

// "Record a change" and "Register as a rollout" open the registry with the form filled in.
func TestRegistryPrefillsFromTheArtifactPage(t *testing.T) {
	e := newEnv(t)
	body := e.get("/artifacts/rollouts?what=artifact&artifact=deploy-check&kind=command").Body.String()
	if !strings.Contains(body, `id="cfArtifact" name="artifact" list="regArtifacts" value="deploy-check"`) || !strings.Contains(body, `<option value="command" selected>command</option>`) {
		t.Error("the change form is not prefilled")
	}
	body = e.get("/artifacts/rollouts?form=rollout&artifact=deploy-check&kind=command").Body.String()
	if !strings.Contains(body, `id="rfArtifact" name="artifact" list="regArtifacts" value="deploy-check"`) || !strings.Contains(body, "Register the rollout") {
		t.Error("the rollout form is not prefilled")
	}
}

// Every recorded change has its own page asking whether it helped, linked from Rollouts and
// changes; the crumb leads back there. A hand entry, an unknown id or no number has none.
func TestEachChangeHasItsOwnPage(t *testing.T) {
	e := newEnv(t)
	e.postForm("/api/timeline", map[string]string{"day": "2026-04-07", "title": "Added a staging check", "what": "artifact", "artifact": "deploy-check", "kind": "command"})
	e.postForm("/api/timeline", map[string]string{"day": "2026-04-08", "title": "Team event"})
	var change, hand string
	if err := e.store.DB().QueryRow(`SELECT id FROM timeline_entries WHERE target IS NOT NULL`).Scan(&change); err != nil {
		t.Fatal(err)
	}
	if err := e.store.DB().QueryRow(`SELECT id FROM timeline_entries WHERE target IS NULL`).Scan(&hand); err != nil {
		t.Fatal(err)
	}
	rec := e.get("/artifacts/rollouts/" + change)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("change page: status %d", rec.Code)
	}
	for _, s := range []string{"Did the change help?", "Added a staging check", `href="/artifacts/rollouts">rollouts and changes</a>`, `href="/artifacts/command/deploy-check`, "nothing to compare yet"} {
		if !strings.Contains(body, s) {
			t.Errorf("the change page lacks %q", s)
		}
	}
	if reg := e.get("/artifacts/rollouts").Body.String(); !strings.Contains(reg, `href="/artifacts/rollouts/`+change+`?week=`) {
		t.Error("Rollouts and changes does not link the change to its page")
	}
	for _, id := range []string{hand, "999", "abc"} {
		if rec := e.get("/artifacts/rollouts/" + id); rec.Code != http.StatusNotFound {
			t.Errorf("/artifacts/rollouts/%s: status %d, want 404", id, rec.Code)
		}
	}
}
