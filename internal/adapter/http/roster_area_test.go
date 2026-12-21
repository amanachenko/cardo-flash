package httpd

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The roster CSV takes email,team,area; a two-column file still works and leaves the area.
func TestTeamCSVTakesAnArea(t *testing.T) {
	e := newEnv(t)
	e.enroll("code-ana@example.com", "")
	e.enroll("code-bo@example.com", "")

	upload := func(csv string) {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("csv", "roster.csv")
		_, _ = fw.Write([]byte(csv))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/teams", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+testToken)
		rec := e.raw(req)
		if rec.Code != 200 && rec.Code != 303 { // a multipart form is answered with a redirect
			t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
		}
	}
	area := func(code string) string {
		var a *string
		if err := e.store.DB().QueryRow(`SELECT area FROM enrollments WHERE pseudonym = ?`, code).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if a == nil {
			return ""
		}
		return *a
	}

	upload("ana@example.com,checkout,Payments\nbo@example.com,ios,Mobile\n")
	if area("code-ana@example.com") != "Payments" || area("code-bo@example.com") != "Mobile" {
		t.Fatalf("areas = %q, %q", area("code-ana@example.com"), area("code-bo@example.com"))
	}
	upload("ana@example.com,ledger\n")
	if area("code-ana@example.com") != "Payments" {
		t.Errorf("a two-column file must leave the area, got %q", area("code-ana@example.com"))
	}
}
