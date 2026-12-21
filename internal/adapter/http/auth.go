// Token auth for the UI surface (UI.md: auth). The admin token lives in an HttpOnly cookie
// (minted at install, printed once), every write is POST plus the token, and the private page
// authenticates with its own bearer token instead. Nothing here reads or writes person data.
package httpd

import (
	"context"
	"crypto/subtle"
	"html/template"
	"net/http"
	"strings"
)

// Cookie and header names. The bearer forms exist so curl and the /me page can authenticate
// without a cookie; the cookie is what the owner's browser gets at /login.
const (
	adminCookieName = "cf_admin"
	tokenHeaderName = "X-Cardo-Token"
)

// TokenSource returns the effective admin token (the settings override when rotated, else the
// install-time token). Declared by its consumer here; cmd wires it.
type TokenSource func(ctx context.Context) string

// requireAdmin wraps an admin handler with the token check: cookie, bearer or header. A browser
// opening a page without the cookie is sent to the login form; any other caller gets 401.
func requireAdmin(token TokenSource, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !adminAuthorized(r, token(r.Context())) {
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.Contains(r.Header.Get("Accept"), "text/html") {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="cardo-flash"`)
			http.Error(w, "admin token required", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// adminAuthorized compares the presented token with the effective one in constant time.
func adminAuthorized(r *http.Request, want string) bool {
	if want == "" {
		return false
	}
	got := ""
	if c, err := r.Cookie(adminCookieName); err == nil {
		got = c.Value
	}
	if got == "" {
		got = bearer(r)
	}
	if got == "" {
		got = r.Header.Get(tokenHeaderName)
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// bearer extracts an Authorization: Bearer value.
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if strings.HasPrefix(h, p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}

// requestHTTPS reports whether the browser reached this handler over TLS, either directly or
// through a proxy. The admin cookie gets Secure only in that case; a loopback HTTP install would
// otherwise lose its login cookie.
func requestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// loginForm is the admin login: one password field. The token is typed or pasted into the form
// and posted, so it never sits in an address, a browser history or a proxy log.
var loginForm = template.Must(template.New("login").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Log in · cardo-flash</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="/assets/app.css"></head><body><div class="main" style="max-width:520px">
<div class="view-head"><h1>Log in</h1></div>
<div><form method="post" action="/login">
<div class="field"><label for="token">Admin token</label><input class="input" id="token" type="password" name="token" autocomplete="current-password" autofocus required></div>
{{if .Failed}}<p class="hint" id="loginFailed">That token was not accepted.</p>{{end}}
<button class="btn sm" type="submit">Log in</button>
</form>
<p class="hint">The admin token was printed once by <code>cardo-flash init</code> (<code>admin_token:</code>), or by Settings when it was last rotated.</p></div>
</div></body></html>`))

func renderLogin(w http.ResponseWriter, status int, failed bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginForm.Execute(w, struct{ Failed bool }{failed})
}

// loginPage shows the form. A token in the address is not accepted: the form is the only way
// in for a browser.
func loginPage(w http.ResponseWriter, _ *http.Request) { renderLogin(w, http.StatusOK, false) }

// loginPost takes the token from the form, compares it in constant time, and on a match sets the
// HttpOnly admin cookie and sends the browser to the page.
func loginPost(token TokenSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		got := strings.TrimSpace(r.PostFormValue("token"))
		want := token(r.Context())
		if want == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			renderLogin(w, http.StatusUnauthorized, true)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     adminCookieName,
			Value:    got,
			Path:     "/",
			HttpOnly: true,
			Secure:   requestHTTPS(r),
			SameSite: http.SameSiteStrictMode,
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// requirePostToken enforces "every write is POST + token" on an API handler. The mux pattern
// already pins the method; DELETE routes use this too (the method check admits both write
// verbs), so a write can never arrive as a GET.
func requirePostToken(token TokenSource, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodDelete {
			http.Error(w, "writes are POST or DELETE", http.StatusMethodNotAllowed)
			return
		}
		requireAdmin(token, next)(w, r)
	}
}

// LoopbackOrToken is the bind guard (UI.md: bind loopback by default; --bind 0.0.0.0 requires
// --token). cmd calls it before ListenAndServe and refuses to start otherwise.
func LoopbackOrToken(bind, token string) error {
	if isLoopback(bind) {
		return nil
	}
	if strings.TrimSpace(token) == "" {
		return errPublicBindNeedsToken
	}
	return nil
}

// errPublicBindNeedsToken is the refusal message install.sh and the owner see.
var errPublicBindNeedsToken = errPublicBind("bind " + "0.0.0.0" + " requires --token: the UI would otherwise be open to the network")

type errPublicBind string

func (e errPublicBind) Error() string { return string(e) }

func isLoopback(bind string) bool {
	switch strings.TrimSpace(bind) {
	case "", "127.0.0.1", "localhost", "::1", "[::1]":
		return true
	}
	return strings.HasPrefix(bind, "127.")
}
