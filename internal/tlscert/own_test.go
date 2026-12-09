package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeOwn writes a self-signed certificate for name, valid until notAfter.
func writeOwn(t *testing.T, dir, name string, notAfter time.Time) (string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile := filepath.Join(dir, "own.crt"), filepath.Join(dir, "own.key")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600)
	return certFile, keyFile
}

// An owner's own certificate is served for the names it covers, the local
// one for everything else (addresses, local names), and a renewal is read
// again without a restart.
func TestOwnCertificateForItsNames(t *testing.T) {
	m, err := Open(t.TempDir(), []string{"pi"})
	if err != nil {
		t.Fatal(err)
	}
	if m.OwnName() != "" {
		t.Fatal("an own name without an own certificate")
	}
	dir := t.TempDir()
	certFile, keyFile := writeOwn(t, dir, "cam.example.com", time.Now().Add(90*24*time.Hour))
	if err := m.UseOwn(certFile, keyFile); err != nil {
		t.Fatal(err)
	}
	get := m.Config().GetCertificate
	served := func(name string) string {
		c, err := get(&tls.ClientHelloInfo{ServerName: name})
		if err != nil {
			t.Fatal(err)
		}
		leaf, _ := x509.ParseCertificate(c.Certificate[0])
		return leaf.Subject.CommonName + " " + leaf.NotAfter.Format("2006-01-02")
	}
	own := served("cam.example.com")
	if !strings.HasPrefix(own, "cam.example.com") || m.OwnName() != "cam.example.com" {
		t.Fatalf("for its name: %q, OwnName %q", own, m.OwnName())
	}
	if n := m.OwnNames(); len(n) != 1 || n[0] != "cam.example.com" {
		t.Errorf("OwnNames %q", n)
	}
	if local := served("pi"); strings.HasPrefix(local, "cam.example.com") {
		t.Errorf("a local name got the own certificate")
	}
	if local := served(""); strings.HasPrefix(local, "cam.example.com") { // an IP address: no name sent
		t.Errorf("an address got the own certificate")
	}
	// Renewed: new files (a later expiry), picked up by the next check.
	writeOwn(t, dir, "cam.example.com", time.Now().Add(180*24*time.Hour))
	later := time.Now().Add(time.Minute)
	os.Chtimes(certFile, later, later)
	if err := m.loadOwn(); err != nil {
		t.Fatal(err)
	}
	if renewed := served("cam.example.com"); renewed == own {
		t.Errorf("renewal not picked up: %q", renewed)
	}
}
