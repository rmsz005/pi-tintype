package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testToken = "test-token-0123456789"
	testHost  = "192.0.2.10:8080"
)

// withToken is a test server whose token is testToken, from a file.
func withToken(t *testing.T, reads bool) (*Server, http.Handler, string) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, h := guarded(t, Guard{TokenFile: path, TokenReads: reads})
	return s, h, path
}

// from is a request from the client address ip, with these headers and
// the dashboard's JSON content type on changes.
func from(h http.Handler, ip, method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host, r.RemoteAddr = testHost, ip+":40000"
	if !isRead(method) {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestNoTokenChangesPass(t *testing.T) {
	_, h := guarded(t, Guard{})
	if w := from(h, "192.0.2.1", "POST", "/api/dashboards/stop", `{"ids":[]}`); w.Code != 200 {
		t.Errorf("change: %d %s", w.Code, w.Body)
	}
	for _, m := range []string{"GET", "POST"} {
		if w := from(h, "192.0.2.1", m, "/login", `{"token":"x"}`); w.Code != 404 {
			t.Errorf("%s /login without a token: %d", m, w.Code)
		}
	}
}

func TestTokenGuardsChanges(t *testing.T) {
	_, h, _ := withToken(t, false)
	const body = `{"ids":[]}`
	for _, c := range []struct {
		name   string
		header []string
		want   int
	}{
		{"no token", nil, 401},
		{"wrong header", []string{"Authorization", "Bearer wrong-token-0123456789"}, 401},
		{"wrong cookie", []string{"Cookie", "tintype_token=wrong"}, 401},
		{"not Bearer", []string{"Authorization", "Basic " + testToken}, 401},
		{"right header", []string{"Authorization", "Bearer " + testToken}, 200},
		{"right cookie", []string{"Cookie", "tintype_token=" + testToken}, 200},
	} {
		w := from(h, "192.0.2.1", "POST", "/api/dashboards/stop", body, c.header...)
		if w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
		if c.want == 401 && strings.TrimSpace(w.Body.String()) != `{"error":"login needed"}` {
			t.Errorf("%s: %s", c.name, w.Body)
		}
	}
	// Reads stay open by default: the dashboard loads without a cookie.
	for _, path := range []string{"/", "/api/dashboards", "/api/settings"} {
		if w := from(h, "192.0.2.1", "GET", path, ""); w.Code != 200 {
			t.Errorf("GET %s: %d", path, w.Code)
		}
	}
}

func TestTokenWrongTriesLimited(t *testing.T) {
	s, h, _ := withToken(t, false)
	wrong := []string{"Authorization", "Bearer wrong-token-0123456789"}
	right := []string{"Authorization", "Bearer " + testToken}
	for i := 1; i <= 10; i++ {
		if w := from(h, "192.0.2.1", "POST", "/api/dashboards/stop", `{}`, wrong...); w.Code != 401 {
			t.Fatalf("wrong try %d: %d", i, w.Code)
		}
	}
	if w := from(h, "192.0.2.1", "POST", "/api/dashboards/stop", `{}`, wrong...); w.Code != 429 {
		t.Errorf("11th wrong try: %d, want 429", w.Code)
	}
	// Not even the right token: a right guess must look like a wrong one.
	if w := from(h, "192.0.2.1", "POST", "/login", `{"token":"`+testToken+`"}`); w.Code != 429 {
		t.Errorf("right token while limited: %d, want 429", w.Code)
	}
	if w := from(h, "192.0.2.2", "POST", "/api/dashboards/stop", `{}`, right...); w.Code != 200 {
		t.Errorf("another address: %d", w.Code)
	}
	// The minute is over: tries again; a new address drops the old entries.
	s.guard.tries.by["192.0.2.1"] = window{start: time.Now().Add(-61 * time.Second), n: 10}
	s.guard.tries.by["192.0.2.3"] = window{start: time.Now().Add(-2 * time.Minute), n: 3}
	if w := from(h, "192.0.2.1", "POST", "/api/dashboards/stop", `{}`, right...); w.Code != 200 {
		t.Errorf("after the minute: %d", w.Code)
	}
	from(h, "192.0.2.4", "POST", "/api/dashboards/stop", `{}`, wrong...)
	if _, ok := s.guard.tries.by["192.0.2.3"]; ok || len(s.guard.tries.by) != 1 {
		t.Errorf("old entries kept: %v", s.guard.tries.by)
	}
}

func TestTokenReads(t *testing.T) {
	_, h, _ := withToken(t, true)
	if w := from(h, "192.0.2.1", "GET", "/api/state", ""); w.Code != 401 {
		t.Errorf("read without the token: %d", w.Code)
	}
	if w := from(h, "192.0.2.1", "GET", "/photos?x=1", "", "Accept", "text/html,*/*"); w.Code != 303 || w.Header().Get("Location") != "/login?next=%2Fphotos%3Fx%3D1" {
		t.Errorf("page without the token: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := from(h, "192.0.2.1", "GET", "/api/dashboards", "", "Cookie", "tintype_token="+testToken); w.Code != 200 {
		t.Errorf("read with the token: %d", w.Code)
	}
	for _, path := range []string{"/login", "/tls/tintype-ca.crt", "/metrics", "/fonts/plex.woff2"} {
		if w := from(h, "192.0.2.1", "GET", path, ""); w.Code != 200 {
			t.Errorf("GET %s without the token: %d", path, w.Code)
		}
	}
}

func TestLogin(t *testing.T) {
	_, h, _ := withToken(t, false)
	right := `{"token":"` + testToken + `"}`
	w := from(h, "192.0.2.1", "POST", "/login", right)
	c := w.Result().Cookies()
	if w.Code != 204 || len(c) != 1 || c[0].Name != "tintype_token" || c[0].Value != testToken || !c[0].HttpOnly ||
		c[0].SameSite != http.SameSiteStrictMode || c[0].Secure || c[0].Path != "/" || c[0].MaxAge != 365*24*3600 {
		t.Errorf("login: %d %v", w.Code, w.Header()["Set-Cookie"])
	}
	// Over HTTPS the cookie is HTTPS only.
	r := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(right))
	r.Host, r.TLS = testHost, &tls.ConnectionState{}
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if c := w.Result().Cookies(); w.Code != 204 || len(c) != 1 || !c[0].Secure {
		t.Errorf("login over HTTPS: %d %v", w.Code, w.Header()["Set-Cookie"])
	}
	if w := from(h, "192.0.2.1", "POST", "/login", `{"token":"wrong-token-0123456789"}`); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Errorf("wrong token: %d %v", w.Code, w.Header()["Set-Cookie"])
	}
	// Layer 1 still applies: no login from another site, or as a form.
	if w := from(h, "192.0.2.1", "POST", "/login", right, "Sec-Fetch-Site", "cross-site"); w.Code != 403 {
		t.Errorf("cross-site login: %d", w.Code)
	}
	if w := from(h, "192.0.2.1", "POST", "/login", "token="+testToken, "Content-Type", "application/x-www-form-urlencoded"); w.Code != 403 {
		t.Errorf("form login: %d", w.Code)
	}
	w = from(h, "192.0.2.1", "POST", "/logout", "")
	if c := w.Result().Cookies(); w.Code != 204 || len(c) != 1 || c[0].Name != "tintype_token" || c[0].MaxAge >= 0 {
		t.Errorf("logout: %d %v", w.Code, w.Header()["Set-Cookie"])
	}
}

func TestLoginPage(t *testing.T) {
	s, h, _ := withToken(t, false)
	s.HTTPSPort = 8443
	for next, want := range map[string]string{
		"":                     `data-next="/"`,
		"/photos/2026-10-03":   `data-next="/photos/2026-10-03"`,
		"//evil.example":       `data-next="/"`,
		`/\evil.example`:       `data-next="/"`,
		"/\t/evil.example":     `data-next="/"`,
		"https://evil.example": `data-next="/"`,
	} {
		r := httptest.NewRequest(http.MethodGet, "/login", nil)
		r.URL.RawQuery = "next=" + url.QueryEscape(next)
		r.Host = testHost
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, want) || strings.Contains(b, "evil.example") {
			t.Errorf("next %q: %d, want %s in\n%s", next, w.Code, want, b)
		}
	}
	// Over plain HTTP: the note, and the way to HTTPS.
	b := from(h, "192.0.2.1", "GET", "/login?next=/live", "").Body.String()
	if !strings.Contains(b, "crosses the network in clear") || !strings.Contains(b, `href="https://192.0.2.10:8443/login?next=%2Flive"`) {
		t.Errorf("plain HTTP page:\n%s", b)
	}
}

func TestTokenFileReloaded(t *testing.T) {
	s, h, path := withToken(t, false)
	auth := func(tok string) int {
		return from(h, "192.0.2.1", "POST", "/api/dashboards/stop", `{}`, "Authorization", "Bearer "+tok).Code
	}
	if c := auth(testToken); c != 200 {
		t.Fatalf("first token: %d", c)
	}
	const newToken = "new-token-9876543210"
	if err := os.WriteFile(path, []byte(newToken), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(path, later, later)
	if c := auth(newToken); c != 401 {
		t.Errorf("new token before the next look at the file: %d", c)
	}
	s.guard.token.checked = time.Time{} // as if 10 s had passed
	if a, b := auth(newToken), auth(testToken); a != 200 || b != 401 {
		t.Errorf("after the change: new %d, old %d", a, b)
	}
	// A file that turns bad keeps the token.
	os.WriteFile(path, []byte("short"), 0o600)
	os.Chtimes(path, later.Add(time.Minute), later.Add(time.Minute))
	s.guard.token.checked = time.Time{}
	if c := auth(newToken); c != 200 {
		t.Errorf("after a bad file: %d", c)
	}
}

func TestReadToken(t *testing.T) {
	dir := t.TempDir()
	for content, ok := range map[string]bool{
		"  " + testToken + "\n":  true,
		"":                       false,
		"\n":                     false,
		"0123456789abcde":        false, // 15 characters
		"two words 0123456789":   false,
		"line\n0123456789abcdef": false,
		`quote"0123456789abcdef`: false,
	} {
		path := filepath.Join(dir, "token")
		os.WriteFile(path, []byte(content), 0o600)
		if tok, err := ReadToken(path); (err == nil) != ok || ok && tok != testToken {
			t.Errorf("%q: %q %v", content, tok, err)
		}
	}
	if _, err := ReadToken(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file: no error")
	}
	open := filepath.Join(dir, "open")
	os.WriteFile(open, []byte(testToken), 0o600)
	os.Chmod(open, 0o640)
	if _, err := ReadToken(open); err == nil {
		t.Error("a file the group may read: no error")
	}
}
