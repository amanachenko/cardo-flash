package httpd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A server that answers the enrollment POST with a redirect does not get the email and the
// invite sent on to the new address: enrollment stops at the redirect and reports it.
func TestEnrollClientDoesNotFollowARedirect(t *testing.T) {
	var reached atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/v1/enroll", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	_, err := NewEnrollClient(srv.URL).Enroll(context.Background(), "sam@example.com", "invite-token", "test")
	if err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("err = %v, want the 307 reported", err)
	}
	if reached.Load() {
		t.Error("the POST was sent on to the redirect's address")
	}
}
