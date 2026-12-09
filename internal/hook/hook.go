// Package hook calls a URL before photos: a generic, best-effort
// "before photo" hook. Whatever is on the other end (the owner's: pausing a
// fan whose wind shakes the camera) is its business; a hook that fails or is
// slow never delays or stops a photo.
package hook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Timeout bounds every call (the Pi Zero takes 1-2 s to set up TLS).
const Timeout = 5 * time.Second

// FocusEvery is how often the hook is called while focus assist runs.
const FocusEvery = 20 * time.Second

type Hook struct {
	URL   string
	Body  string
	Token string             // a fixed bearer token, or
	Auth  *ClientCredentials // tokens from an OAuth2 token endpoint (nil = none)
	Lead  time.Duration      // how long before a photo it's called
	HTTP  *http.Client       // nil = a client with Timeout

	mu       sync.Mutex
	busy     bool
	last     Result
	lastPing time.Time
}

// Result is the last call, for the dashboard.
type Result struct {
	At      int64   `json:"at"`      // unix seconds; 0 = never called
	For     string  `json:"for"`     // timelapse, manual, focus
	Status  int     `json:"status"`  // HTTP status; 0 = no answer
	Error   string  `json:"error"`   // when there was no answer (timeout, refused): the far end may still have acted
	Reason  string  `json:"reason"`  // the answer's "reason" or "error" field, if it's JSON with one
	Seconds float64 `json:"seconds"` // how long it took
}

// Info is what the dashboard shows about the hook.
type Info struct {
	Where string  `json:"where"` // host and path (never the token)
	Lead  float64 `json:"lead"`  // seconds
	Token bool    `json:"token"` // one is sent
	Last  Result  `json:"last"`
}

func (h *Hook) Info() Info {
	where := h.URL
	if u, err := url.Parse(h.URL); err == nil {
		where = u.Host + u.Path
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return Info{Where: where, Lead: h.Lead.Seconds(), Token: h.Token != "" || h.Auth != nil, Last: h.last}
}

// Fire calls the hook in the background (at most one call in flight; one
// still running isn't stacked) and returns at once.
func (h *Hook) Fire(reason string) {
	h.mu.Lock()
	if h.busy {
		h.mu.Unlock()
		return
	}
	h.busy = true
	h.mu.Unlock()
	go h.call(reason)
}

// Warm gets a token ahead (when the hook uses a token endpoint and the one
// kept is about to expire), so the call itself doesn't wait for it. It runs
// in the background. A miss is only a warning: the call fetches the token
// again when it really has to, and a failure there is the error.
func (h *Hook) Warm() {
	if h.Auth == nil {
		return
	}
	go h.warm()
}

func (h *Hook) warm() {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	if _, err := h.Auth.get(ctx, h.client(), false); err != nil {
		sdlog.Warnf("hook: %v (will be tried again before the next photo)", err)
	}
}

func (h *Hook) client() *http.Client {
	if h.HTTP != nil {
		return h.HTTP
	}
	return &http.Client{Timeout: Timeout}
}

// Ping is focus assist's: it fires at most every FocusEvery.
func (h *Hook) Ping() {
	h.mu.Lock()
	due := time.Since(h.lastPing) >= FocusEvery
	if due {
		h.lastPing = time.Now()
	}
	h.mu.Unlock()
	if due {
		h.Fire("focus")
	}
}

func (h *Hook) call(reason string) {
	start := time.Now()
	status, why, err := h.post()
	r := Result{At: start.Unix(), For: reason, Status: status, Reason: why, Seconds: time.Since(start).Seconds()}
	if err != nil {
		r.Error = err.Error()
		sdlog.Errorf("hook (%s): %v", reason, err)
	} else if status/100 != 2 {
		sdlog.Errorf("hook (%s): HTTP %d %s", reason, status, why)
	}
	h.mu.Lock()
	h.busy, h.last = false, r
	h.mu.Unlock()
}

// post sends the request and returns the answer's status and reason (0 and
// an error when there was none: a timeout, a refused connection). With a
// token endpoint, a 401 gets one more try with a fresh token.
func (h *Hook) post() (int, string, error) {
	status, why, err := h.send(false)
	if err == nil && status == http.StatusUnauthorized && h.Auth != nil {
		return h.send(true)
	}
	return status, why, err
}

func (h *Hook) send(freshToken bool) (int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	hc := h.client()
	token := h.Token
	if h.Auth != nil {
		var err error
		if token, err = h.Auth.get(ctx, hc, freshToken); err != nil {
			return 0, "", err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, strings.NewReader(h.Body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var body struct{ Reason, Error string }
	json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	why := body.Reason
	if why == "" {
		why = body.Error
	}
	return resp.StatusCode, why, nil
}
