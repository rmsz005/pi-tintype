package hook

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func wait(t *testing.T, h *Hook) Result {
	t.Helper()
	for deadline := time.Now().Add(Timeout + 2*time.Second); time.Now().Before(deadline); {
		h.mu.Lock()
		busy, last := h.busy, h.last
		h.mu.Unlock()
		if !busy && last.At != 0 {
			return last
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the call never ended")
	return Result{}
}

func TestCallsWithBodyTokenAndJSON(t *testing.T) {
	var got struct{ method, ctype, auth, origin, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.method, got.ctype, got.auth, got.origin, got.body = r.Method, r.Header.Get("Content-Type"), r.Header.Get("Authorization"), r.Header.Get("Origin"), string(b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	h := &Hook{URL: srv.URL + "/api/devices/x/outputs/circulation_fan/pause", Body: `{"seconds":30}`, Token: "s3cret", Lead: 15 * time.Second}
	h.Fire("timelapse")
	r := wait(t, h)
	if r.Status != 202 || r.Error != "" || r.For != "timelapse" {
		t.Fatalf("result %+v", r)
	}
	if got.method != "POST" || got.ctype != "application/json" || got.auth != "Bearer s3cret" || got.origin != "" || got.body != `{"seconds":30}` {
		t.Fatalf("request %+v", got)
	}
	if info := h.Info(); info.Where == "" || !info.Token || info.Lead != 15 {
		t.Fatalf("info %+v", info)
	}
	if info := h.Info(); len(info.Where) > 0 && (contains(info.Where, "s3cret") || contains(info.Where, "http")) {
		t.Fatalf("info shows too much: %q", info.Where)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Failures are recorded, never raised; a slow server is cut off at Timeout.
func TestFailuresAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(Timeout + time.Second)
		}
		w.WriteHeader(http.StatusLocked)
		w.Write([]byte(`{"error":"commands paused"}`))
	}))
	defer srv.Close()
	h := &Hook{URL: srv.URL + "/locked"}
	h.Fire("manual")
	if r := wait(t, h); r.Status != 423 || r.Error != "" || r.Reason != "commands paused" {
		t.Fatalf("423: %+v", r)
	}
	h = &Hook{URL: srv.URL + "/slow"}
	start := time.Now()
	h.Fire("timelapse")
	r := wait(t, h)
	if r.Status != 0 || r.Error == "" || time.Since(start) > Timeout+500*time.Millisecond {
		t.Fatalf("slow: %+v after %s", r, time.Since(start))
	}
	h = &Hook{URL: "http://127.0.0.1:1/nothing"}
	h.Fire("timelapse")
	if r := wait(t, h); r.Status != 0 || r.Error == "" {
		t.Fatalf("refused: %+v", r)
	}
}

// One call at a time (a call still running isn't stacked); focus pings at
// most every FocusEvery.
func TestNoStackingAndPingRate(t *testing.T) {
	var calls int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		<-release
	}))
	defer srv.Close()
	h := &Hook{URL: srv.URL}
	h.Fire("timelapse")
	time.Sleep(100 * time.Millisecond)
	h.Fire("timelapse")
	h.Fire("manual")
	close(release)
	wait(t, h)
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("%d calls while one was running, want 1", n)
	}
	h.Ping()
	wait(t, h)
	h.Ping()
	h.Ping()
	time.Sleep(200 * time.Millisecond)
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("%d calls after 3 pings in a row, want 2 (one ping)", n)
	}
	h.mu.Lock()
	h.lastPing = time.Now().Add(-FocusEvery)
	h.mu.Unlock()
	h.Ping()
	wait(t, h)
	if n := atomic.LoadInt32(&calls); n != 3 {
		t.Fatalf("a ping after %s didn't call", FocusEvery)
	}
}

// fakeAuth is an OAuth2 token endpoint that checks the client's
// credentials and hands out numbered tokens.
func fakeAuth(t *testing.T, expiresIn int) (*httptest.Server, *atomic.Int32) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		r.ParseForm()
		if !ok || id != "tintype-pi" || secret != "s3cret" || r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("scope") != "authelia.bearer.authz" || r.Form.Get("resource") != "https://fan.example/api/devices/" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid_client","error_description":"bad credentials"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"access_token":"tok`+itoa(int(n.Add(1)))+`","token_type":"bearer","expires_in":`+itoa(expiresIn)+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func itoa(n int) string {
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	if s == "" {
		s = "0"
	}
	return s
}

// With a token endpoint: the token is fetched once and reused while it's
// valid, sent as a bearer token; a 401 gets a fresh token and one more try.
func TestClientCredentials(t *testing.T) {
	auth, fetched := fakeAuth(t, 3600)
	var accept atomic.Value // the token the far end accepts
	accept.Store("tok1")
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer "+accept.Load().(string) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	cc := &ClientCredentials{URL: auth.URL, ID: "tintype-pi", Secret: "s3cret", Scope: "authelia.bearer.authz", Resource: "https://fan.example/api/devices/"}
	h := &Hook{URL: srv.URL, Body: `{}`, Auth: cc, Lead: 12 * time.Second}
	h.Warm()
	time.Sleep(200 * time.Millisecond)
	h.Fire("timelapse")
	if r := wait(t, h); r.Status != 202 {
		t.Fatalf("first call %+v", r)
	}
	h.mu.Lock()
	h.last = Result{}
	h.mu.Unlock()
	h.Fire("timelapse")
	if r := wait(t, h); r.Status != 202 || fetched.Load() != 1 {
		t.Fatalf("second call %+v, %d token fetches (want 1: kept)", r, fetched.Load())
	}
	// The far end stops taking the old token (revoked): a fresh one, a retry.
	accept.Store("tok2")
	h.mu.Lock()
	h.last = Result{}
	h.mu.Unlock()
	h.Fire("timelapse")
	if r := wait(t, h); r.Status != 202 || fetched.Load() != 2 {
		t.Fatalf("after revoking %+v, %d fetches; seen %v", r, fetched.Load(), seen)
	}
	if !h.Info().Token {
		t.Fatal("info says no token")
	}
}

// Wrong credentials: the hook says why, and the photo isn't held up.
func TestClientCredentialsRefused(t *testing.T) {
	auth, _ := fakeAuth(t, 3600)
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	h := &Hook{URL: srv.URL, Auth: &ClientCredentials{URL: auth.URL, ID: "tintype-pi", Secret: "wrong"}}
	h.Fire("timelapse")
	r := wait(t, h)
	if called || r.Status != 0 || !contains(r.Error, "invalid_client") {
		t.Fatalf("result %+v, far end called %v", r, called)
	}
}

// A short-lived token is fetched again before it runs out.
func TestClientCredentialsExpiry(t *testing.T) {
	auth, fetched := fakeAuth(t, 1) // 1 s: kept half of it
	cc := &ClientCredentials{URL: auth.URL, ID: "tintype-pi", Secret: "s3cret", Scope: "authelia.bearer.authz", Resource: "https://fan.example/api/devices/"}
	hc := &http.Client{Timeout: Timeout}
	a, _ := cc.get(t.Context(), hc, false)
	b, _ := cc.get(t.Context(), hc, false)
	time.Sleep(600 * time.Millisecond)
	c, _ := cc.get(t.Context(), hc, false)
	if a != b || b == c || fetched.Load() != 2 {
		t.Fatalf("tokens %s %s %s, %d fetches", a, b, c, fetched.Load())
	}
}

// A token that can't be fetched ahead (a booting Pi, a slow network) is a
// warning, not an error, and doesn't hold anything up; the next fetch works.
func TestWarmMissIsWarningNotError(t *testing.T) {
	var up atomic.Bool
	auth, _ := fakeAuth(t, 3600)
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		auth.Config.Handler.ServeHTTP(w, r)
	}))
	defer flaky.Close()
	var logged syncBuf
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	cc := &ClientCredentials{URL: flaky.URL, ID: "tintype-pi", Secret: "s3cret", Scope: "authelia.bearer.authz", Resource: "https://fan.example/api/devices/"}
	h := &Hook{URL: "http://unused.invalid", Auth: cc}
	start := time.Now()
	h.Warm() // returns at once
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("Warm waited for the token")
	}
	for deadline := time.Now().Add(2 * time.Second); logged.String() == "" && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	out := logged.String()
	if !contains(out, "will be tried again") || contains(out, "<3>") {
		t.Fatalf("log %q: want a warning that it is tried again, no error", out)
	}
	// Later the endpoint answers: the next fetch works.
	up.Store(true)
	if tok, err := cc.get(t.Context(), &http.Client{Timeout: Timeout}, false); err != nil || tok == "" {
		t.Fatalf("later fetch: %q %v", tok, err)
	}
}

// The hook's own call can't get a token: that stays an error (and the photo
// carries on).
func TestCallTokenFailureIsError(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer down.Close()
	var logged syncBuf
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	h := &Hook{URL: "http://unused.invalid", Auth: &ClientCredentials{URL: down.URL, ID: "x", Secret: "y"}}
	h.Fire("timelapse")
	if r := wait(t, h); r.Status != 0 || !contains(r.Error, "token") {
		t.Fatalf("result %+v", r)
	}
	if !contains(logged.String(), "hook (timelapse): token") {
		t.Fatalf("log %q", logged.String())
	}
}

// syncBuf is a log sink safe to read while a goroutine writes.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
