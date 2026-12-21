package httpd

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/amanachenko/cardo-flash/internal/adapter/pricing"
	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The delivery and pricing endpoints (UI.md: API). Declared as small interfaces by their one
// consumer here (the Prober/Ingestor pattern in server.go): the delivery service and the pricing
// syncer satisfy them, cmd wires them, and no handler reaches past the use cases. The status
// shape is pricing.Status — the adapter type is the API contract here so the syncer satisfies
// these interfaces without a wrapper.
type DeliveryViewer interface {
	View(ctx context.Context, week domain.Week) (delivery.View, error)
}

type GitSyncer interface {
	SyncGit(ctx context.Context) (delivery.GitSyncReport, error)
}

// PricingSyncer is one pricing sync pass and the table's status in one.
type PricingSyncer interface {
	Sync(ctx context.Context) (pricing.Status, error)
}

// PricingStatusReader is the read side behind Settings' pricing panel and the stale badge.
type PricingStatusReader interface {
	Status(ctx context.Context) pricing.Status
}

// RegisterDelivery mounts the delivery, git sync and pricing routes on the server's mux. Every
// route is admin-only, using the same token source as the screens; writes also require POST.
// None of these responses ever carries a token or an email.
func RegisterDelivery(mux *http.ServeMux, views DeliveryViewer, git GitSyncer, pricingSync PricingSyncer, pricingStatus PricingStatusReader, token TokenSource) {
	mux.HandleFunc("GET /api/delivery", requireAdmin(token, func(w http.ResponseWriter, r *http.Request) {
		week := r.URL.Query().Get("week")
		if week == "" {
			http.Error(w, "week required: ISO label, e.g. 2026-W45", http.StatusBadRequest)
			return
		}
		view, err := views.View(r.Context(), domain.Week(week))
		if err != nil {
			http.Error(w, "delivery view: "+err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, view)
	}))
	mux.HandleFunc("POST /api/git/sync", requirePostToken(token, func(w http.ResponseWriter, r *http.Request) {
		rep, err := git.SyncGit(r.Context())
		if err != nil {
			// The pass partially ran or failed; the report carries the honest state and the
			// error string is sanitized by the use case (no token, no address, no body).
			w.WriteHeader(http.StatusBadGateway)
		}
		writeJSON(w, rep)
	}))
	mux.HandleFunc("POST /api/pricing/sync", requirePostToken(token, func(w http.ResponseWriter, r *http.Request) {
		st, err := pricingSync.Sync(r.Context())
		if err != nil {
			// A failed sync keeps the old rows and shows stale — the body says exactly that.
			w.WriteHeader(http.StatusBadGateway)
		}
		writeJSON(w, st)
	}))
	mux.HandleFunc("GET /api/pricing", requireAdmin(token, func(w http.ResponseWriter, r *http.Request) {
		if pricingStatus == nil {
			http.Error(w, "pricing status unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, pricingStatus.Status(r.Context()))
	}))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
