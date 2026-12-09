package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"net"
	"testing"
	"time"
)

func TestServerCertificateIsTrustedThroughTheAuthority(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir, []string{"pi"})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(m.caCert)
	leaf := m.leaf.Leaf
	for _, name := range []string{"pi", "localhost", "127.0.0.1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d := time.Until(leaf.NotAfter); d > 398*24*time.Hour || d < 390*24*time.Hour {
		t.Errorf("server certificate lasts %v, want 397 days (Apple's limit)", d)
	}

	// Reopened: the same authority (devices keep trusting it) and certificate.
	again, err := Open(dir, []string{"pi"})
	if err != nil {
		t.Fatal(err)
	}
	if !again.caCert.Equal(m.caCert) || !again.leaf.Leaf.Equal(leaf) {
		t.Error("reopening made a new authority or certificate")
	}
}

// The authority can't vouch for a real website, even with its key.
func TestAuthorityOnlySignsLocalNames(t *testing.T) {
	m, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(m.caCert)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, c := range []struct {
		name string
		ip   net.IP
	}{{"www.google.com", nil}, {"", net.ParseIP("8.8.8.8")}} {
		tmpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "x"},
			NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		host := c.name
		if c.ip != nil {
			tmpl.IPAddresses, host = []net.IP{c.ip}, c.ip.String()
		} else {
			tmpl.DNSNames = []string{c.name}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, m.caCert, &key.PublicKey, m.caKey)
		if err != nil {
			t.Fatal(err)
		}
		cert, _ := x509.ParseCertificate(der)
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: host}); err == nil {
			t.Errorf("a certificate for %s from the local authority verifies", host)
		}
	}
}
