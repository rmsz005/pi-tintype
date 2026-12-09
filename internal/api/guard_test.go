package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// fakeTLS is HTTPS with an own certificate for ownNames.
type fakeTLS struct{ ownNames []string }

func (fakeTLS) CA() []byte           { return nil }
func (fakeTLS) CADER() []byte        { return nil }
func (fakeTLS) CAName() string       { return "tintype test CA" }
func (fakeTLS) OwnName() string      { return "" }
func (f fakeTLS) OwnNames() []string { return f.ownNames }

// guarded is a test server's handler behind g, with the Tailscale name
// already read.
func guarded(t *testing.T, g Guard) (*Server, http.Handler) {
	s := newTestServer(t)
	if g.Tailscale == nil {
		g.Tailscale = func() string { return "" }
	}
	s.Guard = g
	s.TLS = fakeTLS{ownNames: []string{"own.example.net", "*.wild.example.net"}}
	h := s.Handler()
	s.guard.lookupTailscale()
	return s, h
}

// send is a request to host with exactly these headers (no default content type).
func send(h http.Handler, method, host, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGuardRefusesCrossOriginChanges(t *testing.T) {
	_, h := guarded(t, Guard{TrustedOrigins: []string{"https://proxy.example"}})
	const host, body = "192.0.2.10:8080", `{"ids":[]}`
	json := []string{"Content-Type", "application/json"}
	for _, c := range []struct {
		name   string
		body   string
		header []string
		want   int
	}{
		{"cross-site", body, append(json, "Sec-Fetch-Site", "cross-site"), 403},
		{"same-site (another port)", body, append(json, "Sec-Fetch-Site", "same-site"), 403},
		{"same-origin", body, append(json, "Sec-Fetch-Site", "same-origin"), 200},
		{"typed by the user", body, append(json, "Sec-Fetch-Site", "none"), 200},
		{"old browser, another host", body, append(json, "Origin", "http://evil.example"), 403},
		{"old browser, same host", body, append(json, "Origin", "http://"+host), 200},
		{"not a browser", body, json, 200},
		{"trusted origin", body, append(json, "Sec-Fetch-Site", "cross-site", "Origin", "https://proxy.example"), 200},
		{"charset", body, []string{"Content-Type", "application/json; charset=utf-8"}, 200},
		{"text/plain body", body, []string{"Content-Type", "text/plain"}, 403},
		{"form", "ids=1", []string{"Content-Type", "application/x-www-form-urlencoded"}, 403},
		{"no body, no content type", "", nil, 403},
		{"bad content type", body, []string{"Content-Type", "application/json; ;"}, 403},
		{"X-HTTP-Method-Override", body, append(json, "X-HTTP-Method-Override", "GET"), 403},
		{"X-HTTP-Method", body, append(json, "X-HTTP-Method", "GET"), 403},
		{"X-Method-Override", body, append(json, "X-Method-Override", "GET"), 403},
	} {
		if w := send(h, "POST", host, "/api/dashboards/stop", c.body, c.header...); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	// Reads need neither.
	if w := send(h, "GET", host, "/api/dashboards", "", "Sec-Fetch-Site", "cross-site"); w.Code != 200 {
		t.Errorf("cross-site read: %d", w.Code)
	}
}

func TestGuardHostNames(t *testing.T) {
	_, h := guarded(t, Guard{HostCheck: HostEnforce, AllowedHosts: []string{"cam.example.org"}, TLSNames: []string{"Camera.lan"},
		Tailscale: func() string { return "cam.tailnet.example." }})
	me, _ := os.Hostname()
	ok := []string{"192.0.2.10", "192.0.2.10:8080", "[2001:db8::1]:8080", "[::1]", "localhost:8080", "LOCALHOST",
		me, me + ".local", me + ".local.:8080", "cam.tailnet.example", "CAM.tailnet.example:443",
		"camera.lan", "cam.example.org", "own.example.net", ""}
	refused := []string{"evil.example", "evil.example:8080", "x.tailnet.example", "x.cam.example.org", "x.wild.example.net",
		"wild.example.net", "cam.tailnet.example.evil.example", "localhost.evil.example"}
	for _, host := range ok {
		if w := send(h, "GET", host, "/api/dashboards", ""); w.Code != 200 {
			t.Errorf("Host %q: %d %s", host, w.Code, w.Body)
		}
	}
	for _, host := range refused {
		if w := send(h, "GET", host, "/api/dashboards", ""); w.Code != 403 || !strings.Contains(w.Body.String(), "TINTYPE_ALLOWED_HOSTS") {
			t.Errorf("Host %q: %d %s, want 403", host, w.Code, w.Body)
		}
	}
}

func TestGuardHostModes(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	for _, c := range []struct {
		g      Guard
		want   int
		metric string
	}{
		{Guard{}, 200, `tintype_host_refused_total{mode="report"} 1`},
		{Guard{HostCheck: HostEnforce}, 403, `tintype_host_refused_total{mode="enforce"} 1`},
		{Guard{HostCheck: HostEnforce, AllowedHosts: []string{"*"}}, 200, ""},
		{Guard{HostCheck: HostOff}, 200, ""},
	} {
		logged.Reset()
		_, h := guarded(t, c.g)
		w := send(h, "GET", "evil.example", "/api/dashboards", "")
		if w.Code != c.want {
			t.Errorf("%+v: %d, want %d", c.g, w.Code, c.want)
		}
		if w.Code == 403 && strings.TrimSpace(w.Body.String()) != "unknown host name evil.example: add it to TINTYPE_ALLOWED_HOSTS" {
			t.Errorf("refusal text %q", w.Body)
		}
		if got := strings.Contains(logged.String(), `"evil.example"`); got != (c.metric != "") {
			t.Errorf("%+v: logged %q", c.g, logged.String())
		}
		m := send(h, "GET", "localhost", "/metrics", "").Body.String()
		if c.metric != "" && !strings.Contains(m, c.metric+"\n") || c.metric == "" && strings.Contains(m, "tintype_host_refused_total") {
			t.Errorf("%+v: metrics\n%s", c.g, m)
		}
	}
}

// The refused name is the caller's text: cut and made printable in the log
// and the answer.
func TestGuardRefusedNameIsCleaned(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	_, h := guarded(t, Guard{HostCheck: HostEnforce})
	host := "evil" + strings.Repeat("\x00\x1b[31m\xffé", 50)
	w := send(h, "GET", host, "/", "")
	name, ok := strings.CutPrefix(strings.TrimSpace(w.Body.String()), "unknown host name ")
	name, _, _ = strings.Cut(name, ": add it")
	if w.Code != 403 || !ok || len(name) != 100 || !strings.HasPrefix(name, "evil??[31m??") {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	var line string
	for l := range strings.Lines(logged.String()) {
		if strings.Contains(l, "unknown host name") {
			line = strings.TrimSuffix(l, "\n")
		}
	}
	for _, s := range []string{name, line} {
		for _, c := range []byte(s) {
			if c < 0x20 || c > 0x7e {
				t.Fatalf("not printable: %q", s)
			}
		}
	}
	if !strings.Contains(line, `"`+name+`"`) {
		t.Errorf("log %q: want the cut name", line)
	}
}

// GET /api/focus keeps ocellus measuring and the hook firing: not from
// another site.
func TestGuardFocusSameOriginOnly(t *testing.T) {
	_, h := guarded(t, Guard{})
	const host = "192.0.2.10:8080"
	for _, c := range []struct {
		name   string
		header []string
		want   int
	}{
		{"cross-site", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"same-site (another port)", []string{"Sec-Fetch-Site", "same-site"}, 403},
		{"Origin of another host", []string{"Origin", "http://evil.example"}, 403},
		{"Origin of another port", []string{"Origin", "http://192.0.2.10:9000"}, 403},
		{"Origin null", []string{"Origin", "null"}, 403},
		{"same-origin", []string{"Sec-Fetch-Site", "same-origin"}, 200},
		{"typed by the user", []string{"Sec-Fetch-Site", "none"}, 200},
		{"Origin of this host", []string{"Origin", "http://" + host}, 200},
		{"not a browser", nil, 200},
	} {
		if w := send(h, "GET", host, "/api/focus", "", c.header...); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	// Other reads stay open to other sites (an <img> of a photo, say).
	if w := send(h, "GET", host, "/api/state", "", "Sec-Fetch-Site", "cross-site"); w.Code != 200 {
		t.Errorf("cross-site /api/state: %d", w.Code)
	}
}

// No GET changes anything: every changing route answers GET with 405.
func TestChangingRoutesRefuseGet(t *testing.T) {
	h := newTestServer(t).Handler()
	// Not here, as GET reads them: /api/settings (PATCH), /api/photos/<name>
	// (PATCH, DELETE), /api/moves/<name> (PATCH), /api/storage/orphans (POST).
	// /api/focus is GET only: a read that keeps focus assist measuring.
	for _, path := range []string{"/api/settings/reset", "/api/settings/undo", "/api/photo", "/api/lock", "/api/autofocus",
		"/api/photos/batch", "/api/presets/preview", "/api/storage/test", "/api/dashboards/stop"} {
		if w := do(h, "GET", path, ""); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d, want 405", path, w.Code)
		}
	}
}
