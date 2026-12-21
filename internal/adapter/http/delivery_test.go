package httpd

// The delivery/pricing endpoints (UI.md: API): the week parameter is validated, a failed sync
// answers with the honest body (old rows kept, stale shown), and no response ever carries a
// token.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/adapter/pricing"
	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

type stubView struct{ view delivery.View }

func (s stubView) View(_ context.Context, _ domain.Week) (delivery.View, error) { return s.view, nil }

type stubGit struct {
	rep delivery.GitSyncReport
	err error
}

func (s stubGit) SyncGit(context.Context) (delivery.GitSyncReport, error) { return s.rep, s.err }

type stubPricing struct {
	st  pricing.Status
	err error
}

func (s stubPricing) Sync(context.Context) (pricing.Status, error) { return s.st, s.err }
func (s stubPricing) Status(context.Context) pricing.Status        { return s.st }

func deliveryMux(v DeliveryViewer, g GitSyncer, ps PricingSyncer, pr PricingStatusReader) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterDelivery(mux, v, g, ps, pr, func(context.Context) string { return "test-admin" })
	return mux
}

// adminRequest is the test-side browser/admin call: the delivery API is admin-only now.
// adminRequest is the test-side browser/admin call: the delivery API is admin-only now.
func adminRequest(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Cardo-Token", "test-admin")
	return req
}

func doAdmin(t *testing.T, method, url string, body io.Reader) *http.Response {
	t.Helper()
	resp, err := http.DefaultClient.Do(adminRequest(t, method, url, body))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestDeliveryEndpointServesTheView(t *testing.T) {
	view := delivery.View{
		Week:       "2026-W45",
		RevertNote: delivery.RevertNote,
		Summary: delivery.Summary{
			Commits:       delivery.Measure{Name: "commits", Value: 4, Volume: 2, VolumeLabel: "sessions"},
			CostPerCommit: delivery.Measure{Name: "cost_per_commit", NotObserved: true, Label: delivery.LabelUnpriced},
		},
	}
	mux := deliveryMux(stubView{view: view}, stubGit{}, stubPricing{}, stubPricing{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp := doAdmin(t, http.MethodGet, srv.URL+"/api/delivery?week=2026-W45", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	body := string(raw)
	for _, want := range []string{
		"Revert detection from the PR title is approximate.",
		"unpriced models",
		"2026-W45",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("response missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "$0.00") {
		t.Error("unpriced money renders 'unpriced models', never $0.00")
	}
}

func TestDeliveryEndpointNeedsAWeek(t *testing.T) {
	mux := deliveryMux(stubView{}, stubGit{}, stubPricing{}, stubPricing{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp := doAdmin(t, http.MethodGet, srv.URL+"/api/delivery", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestPricingSyncFailureShowsStaleAndKeepsQuiet(t *testing.T) {
	failed := pricing.Status{Source: "openrouter", Stale: true, Rows: 18, LastError: "openrouter price list: status 500"}
	mux := deliveryMux(stubView{}, stubGit{}, stubPricing{st: failed, err: errors.New("sync failed")}, stubPricing{st: failed})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp := doAdmin(t, http.MethodPost, srv.URL+"/api/pricing/sync", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502 for a failed sync", resp.StatusCode)
	}
	var st pricing.Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if !st.Stale || st.Rows != 18 {
		t.Errorf("status = %+v: a failed sync keeps the old rows and shows stale", st)
	}

	resp2 := doAdmin(t, http.MethodGet, srv.URL+"/api/pricing", nil)
	defer resp2.Body.Close()
	var shown pricing.Status
	if err := json.NewDecoder(resp2.Body).Decode(&shown); err != nil {
		t.Fatal(err)
	}
	if !shown.Stale {
		t.Errorf("the read side must show the stale badge too: %+v", shown)
	}
}

func TestGitSyncEndpointReportsAndNeverLeaks(t *testing.T) {
	rep := delivery.GitSyncReport{Provider: "github", Active: true, Repos: 2, Commits: 10, PRs: 3, At: 123}
	mux := deliveryMux(stubView{}, stubGit{rep: rep}, stubPricing{}, stubPricing{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp := doAdmin(t, http.MethodPost, srv.URL+"/api/git/sync", nil)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	body := string(raw)
	if !strings.Contains(body, `"commits":10`) {
		t.Errorf("report = %s", body)
	}
	for _, secret := range []string{"ghp_", "token", "@"} {
		if strings.Contains(body, secret) {
			t.Errorf("response contains %q: %s", secret, body)
		}
	}
}
