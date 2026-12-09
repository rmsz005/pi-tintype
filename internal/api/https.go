package api

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
)

// HTTPS (ADR 0018): the local certificate authority to install on devices,
// and what the dashboard needs to offer it and to move to HTTPS once a
// device trusts it.

// HTTPS is the dashboard's HTTPS side.
type HTTPS interface {
	CA() []byte    // the authority's certificate, PEM
	CADER() []byte // the same, DER
	CAName() string
	OwnName() string    // a name with the owner's own (publicly trusted) certificate, or ""
	OwnNames() []string // every name that certificate covers (nil: none)
}

// GET /api/https -> {"port": 443, "ca": name, "trusted": "cam.example.com"}
// or {} when HTTPS is off. trusted: a name with the owner's own certificate,
// which any device trusts as it is (omitted if none).
func (s *Server) handleHTTPS(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	out := map[string]any{"port": s.HTTPSPort, "httpPort": s.HTTPPort, "ca": s.TLS.CAName()}
	if n := s.TLS.OwnName(); n != "" {
		out["trusted"] = n
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /tls/tintype-ca.crt: the authority, for Macs, Windows and Android.
// GET /tls/tintype.mobileconfig: the same as an iPhone/iPad profile.
func (s *Server) handleCA(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		http.NotFound(w, r)
		return
	}
	switch r.URL.Path {
	case "/tls/tintype-ca.crt":
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="tintype-ca.crt"`)
		w.Write(s.TLS.CA())
	case "/tls/tintype.mobileconfig":
		w.Header().Set("Content-Type", "application/x-apple-aspen-config")
		w.Header().Set("Content-Disposition", `attachment; filename="tintype.mobileconfig"`)
		w.Write(mobileconfig(s.TLS.CADER(), s.TLS.CAName()))
	default:
		http.NotFound(w, r)
	}
}

// mobileconfig is an iOS configuration profile holding the authority as a
// root certificate (iOS then asks to trust it in Certificate Trust Settings).
func mobileconfig(der []byte, name string) []byte {
	sum := sha256.Sum256(der)
	uuid := func(salt byte) string {
		b := sha256.Sum256(append(sum[:], salt))
		return fmt.Sprintf("%X-%X-%X-%X-%X", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	}
	id := fmt.Sprintf("%x", sum[:6])
	n := html.EscapeString(name)
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>PayloadCertificateFileName</key><string>tintype-ca.cer</string>
			<key>PayloadContent</key><data>` + base64.StdEncoding.EncodeToString(der) + `</data>
			<key>PayloadDescription</key><string>Lets this device trust the tintype dashboard over HTTPS.</string>
			<key>PayloadDisplayName</key><string>` + n + `</string>
			<key>PayloadIdentifier</key><string>tintype.ca.` + id + `</string>
			<key>PayloadType</key><string>com.apple.security.root</string>
			<key>PayloadUUID</key><string>` + uuid(1) + `</string>
			<key>PayloadVersion</key><integer>1</integer>
		</dict>
	</array>
	<key>PayloadDescription</key><string>The tintype dashboard's own certificate authority. It can only vouch for local names and private addresses.</string>
	<key>PayloadDisplayName</key><string>` + n + `</string>
	<key>PayloadIdentifier</key><string>tintype.profile.` + id + `</string>
	<key>PayloadRemovalDisallowed</key><false/>
	<key>PayloadType</key><string>Configuration</string>
	<key>PayloadUUID</key><string>` + uuid(2) + `</string>
	<key>PayloadVersion</key><integer>1</integer>
</dict>
</plist>
`)
}

// ListenAndServeTLS serves the dashboard over HTTPS.
func (s *Server) ListenAndServeTLS(addr string, cfg *tls.Config) error {
	srv := s.httpServer(addr)
	srv.TLSConfig = cfg
	return srv.ListenAndServeTLS("", "")
}
