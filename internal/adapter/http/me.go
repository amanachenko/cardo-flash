package httpd

// /api/me — the one per-person surface in the product. The caller presents a personal-link
// bearer token; this handler resolves it to the one code that link belongs to and returns that
// person's own figures and nothing else. This is the only handler allowed anywhere near a
// person key: the admin screens never select one (UI.md: no person is a row).

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
)

// meMetricJSON is one /me tile. A rate carries its volume and its unit — the same rule every
// other response follows; a rate without a volume fails the acceptance test.
type meMetricJSON struct {
	Key         string  `json:"key"`
	Value       string  `json:"value"`
	Note        string  `json:"note"`
	Unit        string  `json:"unit"`
	Volume      float64 `json:"volume"`
	VolumeLabel string  `json:"volume_label"`
	NotObserved bool    `json:"not_observed"`
	Rate        bool    `json:"rate"`
}

// meJSON is the /api/me response: one person's own week against their own 8-week median, at
// most one suggestion, and the footer copy the page shows.
type meJSON struct {
	Code    string         `json:"code"`
	Week    string         `json:"week"`
	Metrics []meMetricJSON `json:"metrics"`
	// TrendsHTML is the switch over the person's own weekly lines, drawn on the server; the page
	// puts it in place as it is.
	TrendsHTML string `json:"trends_html"`
	Suggestion string `json:"suggestion,omitempty"`
	Stored     string `json:"stored"`
	Remove     string `json:"remove"`
	// Opens is who opened this page lately: when, and "you" or "admin".
	Opens []meOpenJSON `json:"opens"`
}

type meOpenJSON struct {
	At   string `json:"at"`
	Role string `json:"role"`
}

// OpenLog is the optional /me open log, checked on the LinkStore by type assertion.
type OpenLog interface {
	LogPersonalOpen(ctx context.Context, code, role string) error
	PersonalOpens(ctx context.Context, code string, limit int) ([]ui.PageOpen, error)
}

// openRole is "admin" when the request also carries a valid admin cookie, "you" otherwise.
func (s *UIServer) openRole(r *http.Request) string {
	c, err := r.Cookie(adminCookieName)
	if err != nil {
		return "you"
	}
	want := s.tokenSource()(r.Context())
	if want != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1 {
		return "admin"
	}
	return "you"
}

// apiMe answers GET /api/me with the bearer token from the Authorization header. The token
// never appears in a query string (it lives in the URL fragment, which the browser never sends).
func (s *UIServer) apiMe(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	if token == "" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="cardo-flash"`)
		http.Error(w, "bearer token required", http.StatusUnauthorized)
		return
	}
	code, err := s.deps.Links.ResolvePersonalToken(r.Context(), token)
	if err != nil {
		http.Error(w, "link not valid", http.StatusUnauthorized)
		return
	}
	log, hasLog := s.deps.Links.(OpenLog)
	if hasLog {
		if err := log.LogPersonalOpen(r.Context(), code, s.openRole(r)); err != nil {
			http.Error(w, "me: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	week := s.weekParam(r)
	vm, err := ui.MeView(r.Context(), s.deps.Fetch, s.deps.Settings, week, code)
	if err != nil {
		http.Error(w, "me: "+err.Error(), http.StatusInternalServerError)
		return
	}
	trends, err := renderBlock(pageMe, "metrends", mePage{VM: vm, TrendSVGs: meTrendSVGs(vm.Trends)})
	if err != nil {
		http.Error(w, "me: "+err.Error(), http.StatusInternalServerError)
		return
	}
	out := meJSON{
		Code: vm.Code, Week: vm.WeekLabel, TrendsHTML: trends,
		Stored: vm.Stored, Remove: vm.Remove,
	}
	for _, m := range vm.Metrics {
		out.Metrics = append(out.Metrics, meMetricJSON{
			Key: m.Key, Value: m.Value, Note: m.Note,
			Unit: m.Unit, Volume: m.Volume, VolumeLabel: m.VolumeLabel,
			NotObserved: m.NotObserved, Rate: m.Rate,
		})
	}
	if vm.Suggestion != nil {
		out.Suggestion = string(vm.Suggestion.Text)
	}
	out.Opens = []meOpenJSON{}
	if hasLog {
		if opens, err := log.PersonalOpens(r.Context(), code, 10); err == nil {
			for _, o := range opens {
				out.Opens = append(out.Opens, meOpenJSON{At: o.At.Format("2 Jan 2006, 15:04 UTC"), Role: o.Role})
			}
		}
	}
	writeJSON(w, out)
}
