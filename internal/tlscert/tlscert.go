// Package tlscert gives tintype HTTPS on a home network (ADR 0018): its own
// certificate authority, made once and installed by the owner on each
// device, and a server certificate from it, renewed by itself (before it
// expires, or when the Pi's address changes). Browsers then trust the
// dashboard (no warnings) and allow what they keep for secure pages, like
// copying an image.
//
// The authority is name-constrained to local names and private addresses:
// even its key couldn't make a certificate for a real website.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/atomicfile"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

const (
	leafLife  = 397 * 24 * time.Hour // the most Apple accepts for a server certificate
	renewLeft = 30 * 24 * time.Hour
)

// Local DNS suffixes the authority may sign for, besides the host's names.
var localDomains = []string{"local", "localhost", "lan", "home.arpa", "internal"}

// Private address ranges the authority may sign for.
var privateNets = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16",
	"fc00::/7", "fe80::/10", "::1/128"}

// Manager holds the authority and the current server certificate.
type Manager struct {
	dir   string
	names []string // host names the certificate is for (besides addresses)

	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caPEM  []byte

	mu   sync.Mutex
	leaf *tls.Certificate

	// An owner's own certificate (UseOwn), e.g. Let's Encrypt for a real
	// domain: served to browsers asking for a name it covers.
	ownCert, ownKey string
	own             *tls.Certificate
	ownX509         *x509.Certificate
	ownMod          time.Time
}

// Open loads or creates the authority in dir; names are host names to
// cover (the host's name is added). The authority's constraints are fixed
// when it's created: names added later must be under a local domain.
func Open(dir string, names []string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir}
	if h, err := os.Hostname(); err == nil && h != "" {
		h = strings.ToLower(h)
		names = append(names, h, h+".local")
	}
	names = append(names, "localhost")
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" && !slices.Contains(m.names, n) {
			m.names = append(m.names, n)
		}
	}
	if err := m.loadCA(); err != nil {
		return nil, err
	}
	if err := m.renewIfNeeded(); err != nil {
		return nil, err
	}
	return m, nil
}

// CA is the authority's certificate (PEM), to install on devices.
func (m *Manager) CA() []byte { return m.caPEM }

// CADER is the authority's certificate in DER form.
func (m *Manager) CADER() []byte { return m.caCert.Raw }

// CAName is the authority's name as devices show it.
func (m *Manager) CAName() string { return m.caCert.Subject.CommonName }

// Config is the TLS configuration serving the current certificate: the
// owner's own for a name it covers, the local authority's otherwise.
func (m *Manager) Config() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.own != nil && hello.ServerName != "" && m.ownX509.VerifyHostname(hello.ServerName) == nil {
				return m.own, nil
			}
			return m.leaf, nil
		},
	}
}

// UseOwn serves an owner's own certificate (PEM files, e.g. from Let's
// Encrypt) for the names it covers, besides the local one. The files are
// read again when they change (a renewal), checked every 10 minutes.
func (m *Manager) UseOwn(certFile, keyFile string) error {
	m.mu.Lock()
	m.ownCert, m.ownKey = certFile, keyFile
	m.mu.Unlock()
	return m.loadOwn()
}

// loadOwn (re)reads the own certificate if its files changed.
func (m *Manager) loadOwn() error {
	m.mu.Lock()
	certFile, keyFile, last := m.ownCert, m.ownKey, m.ownMod
	m.mu.Unlock()
	if certFile == "" {
		return nil
	}
	fi, err := os.Stat(certFile)
	if err != nil {
		return fmt.Errorf("own certificate: %w", err)
	}
	if fi.ModTime().Equal(last) {
		return nil
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("own certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return fmt.Errorf("own certificate: %w", err)
	}
	pair.Leaf = leaf
	m.mu.Lock()
	m.own, m.ownX509, m.ownMod = &pair, leaf, fi.ModTime()
	m.mu.Unlock()
	sdlog.Infof("https: own certificate for %s, until %s", strings.Join(leaf.DNSNames, ", "), leaf.NotAfter.Format("2006-01-02"))
	return nil
}

// OwnName is the first name the own certificate covers ("" = none, or
// expired): an address any device trusts.
func (m *Manager) OwnName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ownX509 == nil || time.Now().After(m.ownX509.NotAfter) || len(m.ownX509.DNSNames) == 0 {
		return ""
	}
	return strings.TrimPrefix(m.ownX509.DNSNames[0], "*.")
}

// OwnNames are all the names the own certificate covers, as written in it
// (wildcards too; nil = none): names the owner reaches the camera by.
func (m *Manager) OwnNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ownX509 == nil {
		return nil
	}
	return slices.Clone(m.ownX509.DNSNames)
}

// Watch renews the local certificate when needed and picks up a renewed
// own one (run on its own goroutine).
func (m *Manager) Watch() {
	for range time.Tick(10 * time.Minute) {
		if err := m.renewIfNeeded(); err != nil {
			sdlog.Errorf("https: %v", err)
		}
		if err := m.loadOwn(); err != nil {
			sdlog.Errorf("https: %v", err)
		}
	}
}

func (m *Manager) loadCA() error {
	certPath, keyPath := filepath.Join(m.dir, "ca.crt"), filepath.Join(m.dir, "ca.key")
	certPEM, err1 := os.ReadFile(certPath)
	keyPEM, err2 := os.ReadFile(keyPath)
	if err1 == nil && err2 == nil {
		cert, key, err := parsePair(certPEM, keyPEM)
		if err != nil {
			return fmt.Errorf("https authority in %s: %w", m.dir, err)
		}
		m.caCert, m.caKey, m.caPEM = cert, key, certPEM
		return nil
	}
	if !errors.Is(err1, os.ErrNotExist) || !errors.Is(err2, os.ErrNotExist) {
		return fmt.Errorf("https authority in %s: half of it is missing", m.dir)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	var nets []*net.IPNet
	for _, s := range privateNets {
		_, n, _ := net.ParseCIDR(s)
		nets = append(nets, n)
	}
	host := "tintype"
	if len(m.names) > 0 {
		host = m.names[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: fmt.Sprintf("tintype local CA (%s)", host), Organization: []string{"tintype"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
		// Only local names and private addresses: never a real website.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         permittedNames(m.names),
		PermittedIPRanges:           nets,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writePrivate(keyPath, keyPEM); err != nil {
		return err
	}
	if err := atomicfile.Write(certPath, certPEM); err != nil {
		return err
	}
	m.caCert, _ = x509.ParseCertificate(der)
	m.caKey, m.caPEM = key, certPEM
	sdlog.Infof("https: made a local certificate authority, %q", m.caCert.Subject.CommonName)
	return nil
}

// permittedNames are the names the authority may sign for: the host's
// names and the local domains, once each.
func permittedNames(names []string) []string {
	out := slices.Clone(names)
	for _, d := range localDomains {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// addresses are the host's private addresses (the ones the authority may sign).
func (m *Manager) addresses() []net.IP {
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() && !slices.ContainsFunc(ips, n.IP.Equal) {
			ips = append(ips, n.IP)
		}
	}
	return ips
}

// permitted is whether the authority may sign for a name.
func (m *Manager) permitted(name string) bool {
	for _, d := range m.caCert.PermittedDNSDomains {
		if name == d || strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

func (m *Manager) renewIfNeeded() error {
	leafPath, keyPath := filepath.Join(m.dir, "server.crt"), filepath.Join(m.dir, "server.key")
	ips := m.addresses()
	var names []string
	for _, n := range m.names {
		if m.permitted(n) {
			names = append(names, n)
		}
	}
	m.mu.Lock()
	cur := m.leaf
	m.mu.Unlock()
	if cur == nil { // the one on disk, if any
		certPEM, err1 := os.ReadFile(leafPath)
		keyPEM, err2 := os.ReadFile(keyPath)
		if err1 == nil && err2 == nil {
			if c, err := tls.X509KeyPair(certPEM, keyPEM); err == nil {
				cur = &c
			}
		}
	}
	if cur != nil && covers(cur.Leaf, ips, names) && time.Until(cur.Leaf.NotAfter) > renewLeft && cur.Leaf.CheckSignatureFrom(m.caCert) == nil {
		m.mu.Lock()
		m.leaf = cur
		m.mu.Unlock()
		return nil
	}
	if len(names) == 0 {
		names = []string{"localhost"}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: names[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(leafLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, m.caCert, &key.PublicKey, m.caKey)
	if err != nil {
		return err
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writePrivate(keyPath, keyPEM); err != nil {
		return err
	}
	if err := atomicfile.Write(leafPath, certPEM); err != nil {
		return err
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.leaf = &c
	m.mu.Unlock()
	sdlog.Infof("https: new certificate for %s, %v (until %s)", strings.Join(names, ", "), ips, c.Leaf.NotAfter.Format("2006-01-02"))
	return nil
}

// covers is whether cert is for every one of ips and names.
func covers(cert *x509.Certificate, ips []net.IP, names []string) bool {
	if cert == nil {
		return false
	}
	for _, ip := range ips {
		if !slices.ContainsFunc(cert.IPAddresses, ip.Equal) {
			return false
		}
	}
	for _, n := range names {
		if !slices.Contains(cert.DNSNames, n) {
			return false
		}
	}
	return true
}

func parsePair(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || kb == nil {
		return nil, nil, errors.New("not PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func writePrivate(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	return n
}
