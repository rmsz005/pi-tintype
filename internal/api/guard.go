package api

import (
	"context"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// Protection of the API against web pages: a Host check against
// DNS rebinding on every request, and a cross-origin check on every request
// that changes something. Neither stops a device that calls the API itself
// (curl): that is the optional token's job (layer 3, token.go).

// Guard is how the API checks requests.
type Guard struct {
	HostCheck      string        // "report" (the default: log and count, let pass), "enforce" or "off"
	AllowedHosts   []string      // more host names the dashboard is reached by; "*" alone turns the Host check off
	TLSNames       []string      // the -tls-names, names the owner already gave
	TrustedOrigins []string      // origins that may send changing requests, e.g. a reverse proxy's
	Tailscale      func() string // the own Tailscale name, "" if none (nil: asks `tailscale status`)
	TokenFile      string        // a file with the login token ("" = no token)
	TokenReads     bool          // with a token: reads need it too
}

// Host check modes.
const (
	HostReport  = "report"
	HostEnforce = "enforce"
	HostOff     = "off"
)

type guard struct {
	mode      string
	names     map[string]bool // the fixed names: localhost, the host's, -tls-names, -allowed-hosts
	ownNames  func() []string // the names of the owner's own certificate
	cop       *http.CrossOriginProtection
	tailscale func() string
	tsName    atomic.Pointer[string]
	refused   atomic.Int64 // requests with an unknown Host, since the start

	token      *tokenFile // nil: no token
	tokenReads bool
	tries      tries

	logMu  sync.Mutex
	logged map[string]time.Time // when each reason was last logged
}

func newGuard(g Guard, ownNames func() []string) *guard {
	gd := &guard{mode: g.HostCheck, names: map[string]bool{"localhost": true}, ownNames: ownNames,
		cop: http.NewCrossOriginProtection(), tailscale: g.Tailscale, logged: map[string]time.Time{},
		tokenReads: g.TokenReads, tries: tries{by: map[string]window{}}}
	if g.TokenFile != "" {
		gd.token = &tokenFile{path: g.TokenFile, warnf: gd.warnf}
	}
	if gd.mode == "" {
		gd.mode = HostReport
	}
	if len(g.AllowedHosts) == 1 && strings.TrimSpace(g.AllowedHosts[0]) == "*" {
		gd.mode = HostOff
	}
	if gd.tailscale == nil {
		gd.tailscale = tailscaleName
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		gd.names[hostName(h)] = true
		gd.names[hostName(h)+".local"] = true
	}
	for _, n := range slices.Concat(g.TLSNames, g.AllowedHosts) {
		if n = hostName(n); n != "" && !strings.HasPrefix(n, "*") {
			gd.names[n] = true
		}
	}
	for _, o := range g.TrustedOrigins {
		if o = strings.TrimSpace(o); o != "" {
			if err := gd.cop.AddTrustedOrigin(o); err != nil {
				sdlog.Warnf("trusted origins: %v (ignored)", err)
			}
		}
	}
	return gd
}

// wrap puts the checks in front of next.
func (g *guard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.mode != HostOff && !g.knownHost(r.Host) {
			g.refused.Add(1)
			name := printable(hostOnly(r.Host))
			g.warnf("host", "api: unknown host name %q from %s (%s mode; RFD 0016)", name, clientIP(r), g.mode)
			if g.mode == HostEnforce {
				http.Error(w, "unknown host name "+name+": add it to TINTYPE_ALLOWED_HOSTS", http.StatusForbidden)
				return
			}
		}
		if !isRead(r.Method) && !g.changeOK(w, r) {
			return
		}
		// Not a pure read: each call keeps ocellus measuring and the
		// before-photo hook firing (a fan paused), so not from another site.
		if r.URL.Path == "/api/focus" && crossSite(r) {
			g.warnf("cross-origin", "api: GET /api/focus from %s refused: another site", clientIP(r))
			http.Error(w, "focus assist only from the dashboard itself", http.StatusForbidden)
			return
		}
		// After the checks above, so logging in is also same-origin JSON only.
		if g.token != nil && g.needsToken(r) && !g.checkToken(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// changeOK answers r and is false when a change comes from another site, or
// in a form a web page could send without asking.
func (g *guard) changeOK(w http.ResponseWriter, r *http.Request) bool {
	for _, h := range []string{"X-HTTP-Method-Override", "X-HTTP-Method", "X-Method-Override"} {
		if len(r.Header.Values(h)) > 0 {
			g.warnf("override", "api: %s refused: it has %s", r.URL.Path, h)
			http.Error(w, h+" is not accepted", http.StatusForbidden)
			return false
		}
	}
	// Also without a body: a form or a no-cors fetch can't send this
	// without a preflight, so no route rests on the next check alone.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		g.warnf("content-type", "api: %s %s refused: Content-Type %q", r.Method, r.URL.Path, printable(r.Header.Get("Content-Type")))
		http.Error(w, "send Content-Type: application/json", http.StatusForbidden)
		return false
	}
	if err := g.cop.Check(r); err != nil {
		g.warnf("cross-origin", "api: %s %s from %s refused: %v", r.Method, r.URL.Path, clientIP(r), err)
		http.Error(w, err.Error(), http.StatusForbidden)
		return false
	}
	return true
}

// crossSite is whether a browser says r comes from another site (or another
// port of this host). No browser header: not a browser, not refused.
func crossSite(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s == "cross-site" || s == "same-site" {
		return true
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err != nil || !strings.EqualFold(u.Host, r.Host)
	}
	return false
}

// knownHost is whether a Host header names this camera. A rebinding page
// can't send an IP address: the browser sends the name it resolved.
func (g *guard) knownHost(host string) bool {
	h := hostName(hostOnly(host))
	if h == "" {
		return true // no name at all (HTTP/1.0): not a browser
	}
	if _, err := netip.ParseAddr(h); err == nil || g.names[h] {
		return true
	}
	if ts := g.tsName.Load(); ts != nil && *ts != "" && *ts == h {
		return true
	}
	for _, n := range g.ownNames() {
		if !strings.HasPrefix(n, "*") && hostName(n) == h {
			return true
		}
	}
	return false
}

// watchTailscale reads the own Tailscale name now and every hour (run on
// its own goroutine).
func (g *guard) watchTailscale() {
	for {
		g.lookupTailscale()
		time.Sleep(time.Hour)
	}
}

func (g *guard) lookupTailscale() {
	n := hostName(g.tailscale())
	g.tsName.Store(&n)
}

// tailscaleName is this machine's name on its tailnet, e.g.
// cam.tailnet.example ("" when Tailscale isn't installed or running).
func tailscaleName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--self", "--json").Output()
	if err != nil {
		return ""
	}
	var st struct{ Self struct{ DNSName string } }
	if json.Unmarshal(out, &st) != nil {
		return ""
	}
	return st.Self.DNSName
}

// warnf logs at most once a minute per reason, so a scan can't fill the journal.
func (g *guard) warnf(reason, format string, args ...any) {
	g.logMu.Lock()
	now := time.Now()
	if now.Sub(g.logged[reason]) < time.Minute {
		g.logMu.Unlock()
		return
	}
	g.logged[reason] = now
	g.logMu.Unlock()
	sdlog.Warnf(format, args...)
}

// hostOnly is a Host header without its port ("[::1]:8080" -> "::1").
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// hostName is a name as compared: lower case, no trailing dot.
func hostName(n string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
}

// printable is a caller's text made safe to log and show: at most 100
// characters, each byte that isn't printable ASCII turned into '?'.
func printable(s string) string {
	b := []byte(s[:min(len(s), 100)])
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	return string(b)
}
