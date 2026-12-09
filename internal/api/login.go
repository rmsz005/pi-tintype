package api

import (
	"encoding/json"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Logging in with the token (RFD 0016, layer 3). Without a token there is
// nothing to log in to: both answer 404.

// GET /login: the login page. POST /login {"token": "…"}: a right token
// sets the cookie (204); a wrong one is 401 and counts as a wrong try.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	g := s.guard
	if g.token == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.loginPage(w, r)
		return
	}
	if !methods(w, r, http.MethodPost) {
		return
	}
	var in struct{ Token string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad JSON: "+err.Error())
		return
	}
	switch g.tokenStatus(r, in.Token) {
	case http.StatusTooManyRequests:
		writeError(w, http.StatusTooManyRequests, "too many wrong tokens: wait a minute")
		return
	case http.StatusUnauthorized:
		writeError(w, http.StatusUnauthorized, "wrong token")
		return
	}
	setTokenCookie(w, r, in.Token, 365*24*3600)
	w.WriteHeader(http.StatusNoContent)
}

// POST /logout drops the cookie.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.guard.token == nil {
		http.NotFound(w, r)
		return
	}
	if !methods(w, r, http.MethodPost) {
		return
	}
	setTokenCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// setTokenCookie is the cookie only this site's own pages send, and no
// script can read; over HTTPS only on HTTPS.
func setTokenCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: tokenCookie, Value: tok, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	page := struct {
		Next, HTTPS string
		Plain       bool
	}{Next: next, Plain: r.TLS == nil}
	// Over plain HTTP, the same page on the HTTPS side.
	if page.Plain && s.TLS != nil && s.HTTPSPort > 0 {
		host := hostOnly(r.Host)
		if s.HTTPSPort != 443 {
			host = net.JoinHostPort(host, strconv.Itoa(s.HTTPSPort))
		} else if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		page.HTTPS = (&url.URL{Scheme: "https", Host: host, Path: "/login", RawQuery: url.Values{"next": {next}}.Encode()}).String()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	loginTemplate.Execute(w, page)
}

// safeNext is where to go after logging in: next when it is a path on this
// site, else "/". No open redirect: to a browser "//host" and "/\host" are
// other sites, and it drops tabs and newlines first.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	for _, c := range []byte(next) {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	return next
}

var loginTemplate = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="color-scheme" content="dark">
<meta name="theme-color" content="#111413">
<title>tintype: log in</title>
<link rel="icon" href="/icons/icon.svg" type="image/svg+xml"><link rel="stylesheet" href="/app.css">
<style>
.login { max-width: 360px; margin: 15vh auto 0; padding: 20px; display: grid; gap: 12px; }
.login input { width: 100%; font: inherit; padding: 9px; border-radius: 8px; border: 1px solid var(--line); background: var(--bg); color: var(--text); }
.login p { margin: 0; color: var(--muted); }
.login p.err { color: var(--bad); }
</style>
</head>
<body>
<form class="login card" id="login" data-next="{{.Next}}">
  <h2>tintype</h2>
  <label for="token">Login token</label>
  <input id="token" type="password" autocomplete="current-password" required autofocus>
  <button class="primary">Log in</button>
  <p class="err" id="err" role="alert"></p>
  {{- if .Plain}}
  <p>This page is plain HTTP: the token crosses the network in clear.{{if .HTTPS}} <a href="{{.HTTPS}}">Log in over HTTPS</a>.{{end}}</p>
  {{- end}}
</form>
<script>
const form = document.getElementById("login");
form.onsubmit = async (e) => {
  e.preventDefault();
  const res = await fetch("/login", { method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token: document.getElementById("token").value }) }).catch(() => null);
  if (res && res.ok) { location.href = form.dataset.next; return; }
  document.getElementById("err").textContent = res ? (await res.json().catch(() => ({}))).error || "HTTP " + res.status : "The camera does not answer.";
};
</script>
</body>
</html>
`))
