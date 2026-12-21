package httpd

import (
	"context"
	"strings"
	"testing"
)

// A rollout can say what should improve: the goal is stored with the row, shown on its row in
// Rollouts and changes and selected when the row is edited, and a value that is not one of the
// choices is refused.
func TestRolloutGoalIsStoredAndChecked(t *testing.T) {
	e := newEnv(t)
	row := map[string]string{"artifact": "acme-review", "kind": "skill", "arrived_at": "2026-02-16", "mode": "org"}
	row["goal"] = "fewer-bugs"
	if rec := e.postForm("/api/rollouts", row); rec.Code != 400 {
		t.Errorf("goal fewer-bugs: status %d, want 400", rec.Code)
	}
	row["goal"] = "unseen"
	if rec := e.postForm("/api/rollouts", row); rec.Code != 303 {
		t.Fatalf("goal unseen: status %d, want 303", rec.Code)
	}
	rs, err := e.store.Rollouts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].Goal != "unseen" {
		t.Fatalf("rollouts = %+v, want acme-review with goal unseen", rs)
	}
	if body := e.get("/artifacts/rollouts").Body.String(); !strings.Contains(body, "<td>Something Cardo Flash can&#39;t see</td>") {
		t.Error("Rollouts and changes does not show the stored goal on the row")
	}
	body := e.get("/artifacts/rollouts?form=rollout&artifact=acme-review&kind=skill").Body.String()
	if !strings.Contains(body, `<option value="unseen" selected>`) || !strings.Contains(body, "What should improve") || !strings.Contains(body, "Save the rollout") {
		t.Error("editing the rollout does not offer the goal with the stored one selected")
	}
}
