package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// The optional login token (RFD 0016, layer 3). With -token-file set, every
// change needs it (with -token-reads every read too), as an
// "Authorization: Bearer" header or the cookie that /login sets. This stops
// devices on the LAN, which the first two layers let through.

const (
	tokenCookie  = "tintype_token"
	minTokenLen  = 16
	wrongPerMin  = 10               // wrong tokens a minute per client address; then 429
	tokenRecheck = 10 * time.Second // how often the file's mtime is looked at
)

// ReadToken is the token in a file: its one line, trimmed. An error when the
// file can't be read, other users may read it, or the token is short or
// can't be sent as a cookie.
func ReadToken(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s: other users may read the token (mode %v): chmod 600 it", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if len(tok) < minTokenLen {
		return "", fmt.Errorf("%s: the token is empty or shorter than %d characters", path, minTokenLen)
	}
	for _, c := range []byte(tok) {
		if c <= ' ' || c >= 0x7f || c == '"' || c == ',' || c == ';' || c == '\\' {
			return "", fmt.Errorf("%s: the token is one line of printable ASCII, without spaces, quotes, commas, semicolons or backslashes", path)
		}
	}
	return tok, nil
}

// tokenFile is the token, read again when its file changes, so a new token
// needs no restart. Until the first good read nothing matches.
type tokenFile struct {
	path  string
	warnf func(reason, format string, args ...any)

	mu      sync.Mutex
	sum     [32]byte // the token's sha256: compared at a fixed length, so the length doesn't leak
	mtime   time.Time
	checked time.Time
}

// matches is whether tok is the token, in constant time.
func (t *tokenFile) matches(tok string) bool {
	sum, want := sha256.Sum256([]byte(tok)), t.current()
	return subtle.ConstantTimeCompare(sum[:], want[:]) == 1
}

// current is the token's hash. The file is looked at once every
// tokenRecheck at most, and read when its mtime changed; a file that turns
// bad keeps the old token.
func (t *tokenFile) current() [32]byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now := time.Now(); now.Sub(t.checked) >= tokenRecheck {
		t.checked = now
		fi, err := os.Stat(t.path)
		if err == nil && !fi.ModTime().Equal(t.mtime) {
			var tok string
			if tok, err = ReadToken(t.path); err == nil {
				t.sum, t.mtime = sha256.Sum256([]byte(tok)), fi.ModTime()
			}
		}
		if err != nil {
			t.warnf("token-file", "api: token: %v (keeping the old token)", err)
		}
	}
	return t.sum
}

// tries counts each client address's wrong tokens, in windows of a minute.
type tries struct {
	mu sync.Mutex
	by map[string]window
}

type window struct {
	start time.Time
	n     int
}

// limited is whether ip has used up its wrong tries this minute.
func (t *tries) limited(ip string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	w, ok := t.by[ip]
	return ok && time.Since(w.start) < time.Minute && w.n >= wrongPerMin
}

// wrong counts a wrong token from ip. Windows that are over are dropped, so
// the map holds only the last minute's addresses.
func (t *tries) wrong(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w, ok := t.by[ip]
	if !ok || time.Since(w.start) >= time.Minute {
		for k, o := range t.by {
			if time.Since(o.start) >= time.Minute {
				delete(t.by, k)
			}
		}
		w = window{start: time.Now()}
	}
	w.n++
	t.by[ip] = w
}

// needsToken is whether r must carry the token: every change but logging in
// and out, and with -token-reads every read but the login page's own files,
// the certificate authority and the metrics.
func (g *guard) needsToken(r *http.Request) bool {
	p := r.URL.Path
	switch {
	case p == "/login" || p == "/logout":
		return false
	case !isRead(r.Method):
		return true
	case !g.tokenReads:
		return false
	}
	return p != "/app.css" && p != "/metrics" &&
		!strings.HasPrefix(p, "/fonts/") && !strings.HasPrefix(p, "/icons/") && !strings.HasPrefix(p, "/tls/")
}

// checkToken answers r and is false when its token is missing or wrong.
func (g *guard) checkToken(w http.ResponseWriter, r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		c, err := r.Cookie(tokenCookie)
		if err != nil {
			loginNeeded(w, r)
			return false
		}
		tok = c.Value
	}
	switch g.tokenStatus(r, tok) {
	case http.StatusTooManyRequests:
		writeError(w, http.StatusTooManyRequests, "too many wrong tokens: wait a minute")
		return false
	case http.StatusUnauthorized:
		loginNeeded(w, r)
		return false
	}
	return true
}

// tokenStatus is 0 when tok is the token, else the answer: 401, or 429 once
// the client's wrong tries are used up. Then the token isn't compared at
// all, so a right guess can't be told from a wrong one.
func (g *guard) tokenStatus(r *http.Request, tok string) int {
	ip := clientIP(r)
	if g.tries.limited(ip) {
		g.warnf("token-limit", "api: %s: too many wrong tokens, refused for a minute", ip)
		return http.StatusTooManyRequests
	}
	if g.token.matches(tok) {
		return 0
	}
	g.tries.wrong(ip)
	g.warnf("token", "api: wrong token from %s for %s %s", ip, r.Method, r.URL.Path)
	return http.StatusUnauthorized
}

// loginNeeded is 401, which the dashboard answers with the login page. A
// page opened in the browser (with -token-reads) goes there at once.
func loginNeeded(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	writeError(w, http.StatusUnauthorized, "login needed")
}

func isRead(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}
