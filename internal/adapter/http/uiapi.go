package httpd

// The JSON/form API behind the screens (UI.md: API). Every write is POST plus the admin token,
// every change is audited by the store, and secrets are write-only: a response never carries a
// token value back. Form posts redirect back to Settings with a notice; API clients get JSON.

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// wantsHTML says whether the caller is a browser form post (redirect back) or an API client
// (JSON body).
func wantsHTML(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	return strings.HasPrefix(ct, "application/x-www-form-urlencoded") ||
		strings.HasPrefix(ct, "multipart/form-data") ||
		strings.Contains(r.Header.Get("Accept"), "text/html")
}

func redirectSettings(w http.ResponseWriter, r *http.Request, notice string) {
	target := "/settings"
	if notice != "" {
		target += "?notice=" + url.QueryEscape(notice)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// redirectBack is redirectSettings for a form that sits on another page: a form field back= names
// the page to return to, the Timeline or Rollouts and changes. No other target is accepted, so
// the field cannot send the browser anywhere else.
func redirectBack(w http.ResponseWriter, r *http.Request, notice string) {
	switch back := r.FormValue("back"); back {
	case "/timeline", "/artifacts/rollouts":
		http.Redirect(w, r, back+"?notice="+url.QueryEscape(notice), http.StatusSeeOther)
	default:
		redirectSettings(w, r, notice)
	}
}

// oncePage shows a secret exactly once, in a page that is never cached and carries no other
// data: a new developer invite or the rotated admin login (UI.md: shown once).
func oncePage(w http.ResponseWriter, headline, secretLine, note string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>%s</title>
<link rel="stylesheet" href="/assets/app.css"></head><body><div class="main" style="max-width:860px">
<div class="view-head"><h1>%s</h1></div>
<div class="cmd"><code>%s</code></div>
<p class="note">%s</p>
<p class="note"><a class="btn" href="/settings">Back to Settings</a></p>
</div></body></html>`, esc.Replace(headline), esc.Replace(headline), esc.Replace(secretLine), esc.Replace(note))
}

// ---- read endpoints ------------------------------------------------------------------------

func (s *UIServer) apiOverview(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	vm, err := ui.OverviewView(r.Context(), s.deps.Clock, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, vm)
}

func (s *UIServer) apiArtifacts(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	q := r.URL.Query()
	dir := 1
	if q.Get("dir") == "-1" {
		dir = -1
	}
	vm, err := ui.ArtifactsView(r.Context(), s.deps.Fetch, s.deps.Settings, week, ui.ArtifactsOpts{
		Filter: q.Get("filter"), Search: q.Get("q"), Sort: q.Get("sort"), Dir: dir,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, vm)
}

func (s *UIServer) apiArtifactDetail(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	vm, err := ui.ArtifactDetailView(r.Context(), s.deps.Clock, s.deps.Fetch, s.deps.Settings, week,
		r.PathValue("kind"), r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, vm)
}

func (s *UIServer) apiMeasure(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	vm, err := ui.MeasureDetailView(r.Context(), s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week, r.PathValue("key"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, vm)
}

// apiEnrollmentsSummary returns counts only — who enrolled, who is active, who sent nothing.
func (s *UIServer) apiEnrollmentsSummary(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	sum, err := s.deps.Enroll.EnrollmentSummary(r.Context(), week)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, sum)
}

// apiRoster returns the roster as the admin sees it: each team label and how many enrolled
// people carry it, and nothing per person. No code, no last seen, no cost: a test fails the
// moment one appears.
func (s *UIServer) apiRoster(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Enroll.Roster(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	type row struct {
		Team   string `json:"team"` // "" is the people no team label reached
		People int    `json:"people"`
	}
	out := []row{}
	for _, t := range ui.TeamTotals(rows) {
		out = append(out, row{Team: t.Team, People: t.People})
	}
	writeJSON(w, out)
}

// apiRollouts returns the rollout table.
func (s *UIServer) apiRollouts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.deps.Rollouts.Rollouts(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, rows)
}

// ---- write endpoints -----------------------------------------------------------------------

// apiTeamsCSV reads an email,team[,area] CSV: every address is hashed at receipt, matched to an
// enrollment and labeled — the rows are never stored and an unknown address is simply skipped.
func (s *UIServer) apiTeamsCSV(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("csv")
	if err != nil {
		http.Error(w, "csv file required", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if err := s.note(r.Context(), "teams_csv", "uploaded"); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	read, matched, unmatched, err := s.applyTeamCSV(r, file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	notice := fmt.Sprintf("CSV: %d rows read, %d matched, %d not enrolled", read, matched, unmatched)
	if wantsHTML(r) {
		redirectSettings(w, r, notice)
		return
	}
	writeJSON(w, map[string]int{"read": read, "matched": matched, "not_enrolled": unmatched})
}

func (s *UIServer) applyTeamCSV(r *http.Request, rd io.Reader) (read, matched, unmatched int, err error) {
	rows := csv.NewReader(rd)
	for {
		rec, err := rows.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return read, matched, unmatched, err
		}
		if len(rec) == 0 || strings.TrimSpace(rec[0]) == "" || strings.HasPrefix(rec[0], "#") {
			continue
		}
		read++
		addr := strings.ToLower(strings.TrimSpace(rec[0]))
		team, area := "", ""
		if len(rec) > 1 {
			team = strings.TrimSpace(rec[1])
		}
		if len(rec) > 2 {
			area = strings.TrimSpace(rec[2])
		}
		code, err := s.deps.Hasher.Hash(addr)
		if err != nil {
			unmatched++
			continue
		}
		if err := s.deps.Teams.AssignTeam(r.Context(), code, team); err != nil {
			unmatched++
			continue
		}
		// A two-column file still works: the area is only written when the column is there.
		if len(rec) > 2 {
			if err := s.deps.Teams.AssignArea(r.Context(), code, area); err != nil {
				unmatched++
				continue
			}
		}
		matched++
	}
	return read, matched, unmatched, nil
}

func (s *UIServer) apiRolloutPut(w http.ResponseWriter, r *http.Request) {
	row := ui.RolloutRow{
		Artifact: formOrJSON(r, "artifact", "artifact"),
		Kind:     formOrJSON(r, "kind", "kind"),
		Arrived:  formOrJSON(r, "arrived_at", "arrived_at"),
		Mode:     formOrJSON(r, "mode", "mode"),
		Note:     formOrJSON(r, "note", "note"),
		Goal:     formOrJSON(r, "goal", "goal"),
	}
	if row.Artifact == "" || row.Kind == "" {
		http.Error(w, "artifact and kind required", http.StatusBadRequest)
		return
	}
	if row.Mode != "org" && row.Mode != "chosen" {
		http.Error(w, "mode must be org or chosen", http.StatusBadRequest)
		return
	}
	if !ui.ValidGoal(row.Goal) {
		http.Error(w, "goal must be empty, loops, failed, compactions, cost, start or unseen", http.StatusBadRequest)
		return
	}
	if !ui.ValidDay(row.Arrived) {
		http.Error(w, "arrived_at must be a day, YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	if err := s.deps.Rollouts.PutRollout(r.Context(), row); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if wantsHTML(r) {
		redirectBack(w, r, "Rollout saved · one settings_audit row")
		return
	}
	writeJSON(w, row)
}

func (s *UIServer) apiRolloutDeleteForm(w http.ResponseWriter, r *http.Request) {
	artifact := formOrJSON(r, "artifact", "artifact")
	kind := formOrJSON(r, "kind", "kind")
	if err := s.deps.Rollouts.DeleteRollout(r.Context(), artifact, kind); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if wantsHTML(r) {
		redirectBack(w, r, "Rollout deleted · one settings_audit row")
		return
	}
	writeJSON(w, map[string]string{"status": "deleted"})
}

func (s *UIServer) apiRolloutDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Rollouts.DeleteRollout(r.Context(), r.PathValue("artifact"), r.PathValue("kind")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "deleted"})
}

// apiMintInvite creates one one-time developer enrollment link. The raw invite is shown once
// here and is never stored; only its SHA-256 reaches SQLite.
func (s *UIServer) apiMintInvite(w http.ResponseWriter, r *http.Request) {
	if s.deps.Invites == nil {
		http.Error(w, "invites are not configured", http.StatusInternalServerError)
		return
	}
	label := formOrJSON(r, "label", "label")
	raw, id, err := s.deps.Invites.MintEnrollInvite(r.Context(), label, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	link := s.linkBase(r) + "/enroll.sh?i=" + raw
	if wantsHTML(r) {
		oncePage(w, "Developer invite — shown once", link,
			"One-time link. Send it to the developer; it expires in 7 days and can be revoked in Settings. Only its hash is stored.")
		return
	}
	writeJSON(w, map[string]string{"link": link, "id": id, "note": "shown once; expires in 7 days"})
}

func (s *UIServer) apiRevokeInviteForm(w http.ResponseWriter, r *http.Request) {
	if s.deps.Invites == nil {
		http.Error(w, "invites are not configured", http.StatusInternalServerError)
		return
	}
	id := formOrJSON(r, "id", "id")
	if strings.TrimSpace(id) == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	if err := s.deps.Invites.RevokeEnrollInvite(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if wantsHTML(r) {
		redirectSettings(w, r, "Invite revoked")
		return
	}
	writeJSON(w, map[string]string{"status": "revoked"})
}

// auditNoter records an admin action that changes no setting. Checked on the settings store by
// type assertion: a store without it still serves.
type auditNoter interface {
	Note(ctx context.Context, key, value, actor string) error
}

// note writes key and value to the audit before the action runs; if the audit cannot be
// written, the action does not run either.
func (s *UIServer) note(ctx context.Context, key, value string) error {
	if n, ok := s.deps.Settings.(auditNoter); ok {
		return n.Note(ctx, key, value, "admin")
	}
	return nil
}

// apiExport writes one consistent database copy (VACUUM INTO) next to the database.
func (s *UIServer) apiExport(w http.ResponseWriter, r *http.Request) {
	path := filepath.Join(s.deps.Cfg.DataDir, "export.db")
	if err := s.note(r.Context(), "export", path); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.deps.Exporter.ExportDB(r.Context(), path); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if wantsHTML(r) {
		redirectSettings(w, r, "Exported · "+path)
		return
	}
	writeJSON(w, map[string]string{"exported": path})
}

// apiSettingsGroup writes one settings group. Every key goes through Set, so every change lands
// in settings_audit; secret values are recorded as set/unset only (the store redacts them).
func (s *UIServer) apiSettingsGroup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	group := r.PathValue("group")
	set := func(key, value string) error {
		return s.deps.Settings.Set(ctx, key, value, "admin")
	}
	switch group {
	case "server":
		if formOrJSON(r, "admin_token", "admin_token") == "rotate" {
			token := newToken()
			if err := set(keyAdminToken, token); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			loginURL := s.linkBase(r) + "/login"
			if wantsHTML(r) {
				oncePage(w, "Admin token rotated — shown once", token,
					"Shown once. Log in again at "+loginURL+" with this token. The old admin token stops working immediately. Developers' existing enrollments are unaffected.")
				return
			}
			writeJSON(w, map[string]string{"admin_token": token, "login_url": loginURL, "note": "shown once"})
			return
		}
		if v, ok := formOrJSONOK(r, "public_url"); ok {
			if err := enroll.CheckPublicURL(v); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := set(keyPublicURL, strings.TrimRight(strings.TrimSpace(v), "/")); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if v, ok := formOrJSONOK(r, ui.KeyUIDesign); ok {
			design, valid := ui.ParseDesign(v)
			if !valid {
				http.Error(w, "ui_design must be classic or studio", http.StatusBadRequest)
				return
			}
			if err := set(ui.KeyUIDesign, design); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	case "floor":
		if v := formOrJSON(r, ui.KeyMinGroupSize, ui.KeyMinGroupSize); v != "" {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < rollup.MinAllowedGroupSize {
				http.Error(w, fmt.Sprintf("min_group_size must be a whole number of at least %d", rollup.MinAllowedGroupSize), http.StatusBadRequest)
				return
			}
			if err := set(ui.KeyMinGroupSize, strconv.Itoa(n)); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if v := formOrJSON(r, ui.KeyRetention, ui.KeyRetention); v != "" {
			if err := set(ui.KeyRetention, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	case "artifacts":
		if v, ok := formOrJSONOK(r, keyOrgArtifacts); ok {
			if err := set(keyOrgArtifacts, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if v, ok := formOrJSONOK(r, ui.KeyThirdParty); ok {
			v = strings.TrimSpace(v)
			if _, err := regexp.Compile(v); err != nil {
				http.Error(w, "third_party_artifacts is not a valid pattern: "+err.Error(), http.StatusBadRequest)
				return
			}
			if err := set(ui.KeyThirdParty, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	case "costs":
		if v := formOrJSON(r, "pricing_source", "pricing_source"); v != "" {
			if v != "bundled" && v != "openrouter" {
				http.Error(w, "pricing_source must be bundled or openrouter", http.StatusBadRequest)
				return
			}
			if err := set("pricing_source", v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	case "github":
		if v := formOrJSON(r, keyGitToken, keyGitToken); v != "" {
			// Write-only: the value is stored, never read back to a page.
			if err := set(keyGitToken, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if v, ok := formOrJSONOK(r, keyGitRepos); ok {
			if err := set(keyGitRepos, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if v, ok := formOrJSONOK(r, "commit_source"); ok {
			if v != "otel" && v != "git" {
				http.Error(w, "commit_source must be otel or git", http.StatusBadRequest)
				return
			}
			if err := set("commit_source", v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if err := set(keyGitProvider, "github"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "overview":
		// The Overview layout: one JSON list of {id, size}, validated against the widget registry
		// and stored in canonical form. "" or "default" goes back to the default layout.
		if v, ok := formOrJSONOK(r, ui.KeyOverviewLayout); ok {
			stored := ""
			if t := strings.TrimSpace(v); t != "" && t != "default" {
				items, err := ui.ParseLayout(t)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				stored = ui.LayoutJSON(items)
			}
			if err := set(ui.KeyOverviewLayout, stored); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	default:
		http.Error(w, "unknown settings group", http.StatusBadRequest)
		return
	}
	if wantsHTML(r) {
		redirectSettings(w, r, "Saved · one settings_audit row")
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

// formOrJSON reads one field from a form post or a flat JSON body.
func formOrJSON(r *http.Request, formKey, jsonKey string) string {
	v, _ := formOrJSONOK(r, formKey)
	return v
}

func formOrJSONOK(r *http.Request, key string) (string, bool) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		body := jsonFields(r)
		value, ok := body[key]
		if !ok {
			return "", false
		}
		switch v := value.(type) {
		case string:
			return v, true
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64), true
		case bool:
			return strconv.FormatBool(v), true
		}
		return "", false
	}
	if strings.HasPrefix(ct, "multipart/form-data") {
		_ = r.ParseMultipartForm(1 << 20)
	} else {
		_ = r.ParseForm()
	}
	v := r.FormValue(key)
	_, present := r.Form[key]
	return v, present
}

type jsonFieldsKey struct{}

// jsonFields parses a flat JSON body once per request. Several settings groups read more than one
// field from the same body; re-reading r.Body would silently drop everything after the first key.
func jsonFields(r *http.Request) map[string]any {
	if cached, ok := r.Context().Value(jsonFieldsKey{}).(map[string]any); ok {
		return cached
	}
	var body map[string]any
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		body = map[string]any{}
	}
	*r = *r.WithContext(context.WithValue(r.Context(), jsonFieldsKey{}, body))
	return body
}

// apiTimelineAdd stores one hand entry: a day, a title and an optional note. With what=
// (artifact, org or repo) it records a change to something Cardo tracks instead (Rollouts and
// changes): the target is built from artifact and kind, or repo, and a goal may say what the change
// should improve. An API client may send target itself.
func (s *UIServer) apiTimelineAdd(w http.ResponseWriter, r *http.Request) {
	ts, ok := s.deps.Rollouts.(TimelineStore)
	if !ok {
		http.NotFound(w, r)
		return
	}
	e := ui.TimelineEntry{
		Day:   formOrJSON(r, "day", "day"),
		Title: strings.TrimSpace(formOrJSON(r, "title", "title")),
		Note:  strings.TrimSpace(formOrJSON(r, "note", "note")),
		Goal:  formOrJSON(r, "goal", "goal"),
	}
	if _, err := time.Parse("2006-01-02", e.Day); err != nil || e.Title == "" {
		http.Error(w, "day (YYYY-MM-DD) and title required", http.StatusBadRequest)
		return
	}
	target, msg := changeTarget(r)
	if msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	e.Target = target
	if !ui.ValidGoal(e.Goal) {
		http.Error(w, "goal must be empty, loops, failed, compactions, cost, start or unseen", http.StatusBadRequest)
		return
	}
	if e.Target == "" {
		e.Goal = "" // an event has nothing to improve on a chart
	}
	id, err := ts.AddTimelineEntry(r.Context(), e)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if wantsHTML(r) {
		notice := "Timeline entry added · one settings_audit row"
		if e.Target != "" {
			notice = "Change recorded · one settings_audit row"
		}
		redirectBack(w, r, notice)
		return
	}
	e.ID = id
	writeJSON(w, e)
}

// changeTarget reads what a change touched from the form: what=artifact with artifact and kind,
// what=org, what=settings, or what=repo with repo; or target as stored. Neither is an event: "". msg says what is
// missing.
func changeTarget(r *http.Request) (target, msg string) {
	if t := strings.TrimSpace(formOrJSON(r, "target", "target")); t != "" {
		if _, ok := ui.ParseTarget(t); !ok {
			return "", "target must be artifact:<kind>/<name>, claude-md:org, settings:org or claude-md:repo:<repository>"
		}
		return t, ""
	}
	switch formOrJSON(r, "what", "what") {
	case "":
		return "", ""
	case "artifact":
		name := strings.TrimSpace(formOrJSON(r, "artifact", "artifact"))
		kind := strings.TrimSpace(formOrJSON(r, "kind", "kind"))
		if name == "" || kind == "" || strings.Contains(kind, "/") {
			return "", "a change to an artifact needs its name and kind"
		}
		return ui.ArtifactTarget(kind, name), ""
	case "org":
		return ui.TargetOrgClaudeMD, ""
	case "settings":
		return ui.TargetOrgSettings, ""
	case "repo":
		repo := strings.TrimSpace(formOrJSON(r, "repo", "repo"))
		if repo == "" || strings.ContainsAny(repo, " \t\n") {
			return "", "a change to a repository's CLAUDE.md needs the repository, such as example/payments-api"
		}
		return ui.RepoTarget(repo), ""
	}
	return "", "what must be artifact, org, settings or repo"
}

// apiTimelineDelete removes one hand entry or recorded change.
func (s *UIServer) apiTimelineDelete(w http.ResponseWriter, r *http.Request) {
	ts, ok := s.deps.Rollouts.(TimelineStore)
	if !ok {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(formOrJSON(r, "id", "id"), 10, 64)
	if err != nil {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	if err := ts.DeleteTimelineEntry(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if wantsHTML(r) {
		redirectBack(w, r, "Entry deleted · one settings_audit row")
		return
	}
	writeJSON(w, map[string]string{"status": "deleted"})
}
