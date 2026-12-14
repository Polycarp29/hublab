// Package certs gives the hub an HTTPS certificate for its home-network
// addresses, signed by a small authority of its own that people can install.
//
// That authority can only vouch for private addresses and home-network names
// (X.509 name constraints). So even if its key were stolen, it couldn't be
// used to impersonate other websites to those who trust it.
package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type Maker struct {
	caPEM []byte
	ca    *x509.Certificate
	key   *ecdsa.PrivateKey
	ips   func() []net.IP
	names []string

	mu   sync.Mutex
	at   time.Time // when the addresses were last looked at
	have []string
	leaf *tls.Certificate
}

var ranges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8", "fc00::/7", "::1/128"}
var domains = []string{"localhost", "local", "lan", "home.arpa", "internal", "ts.net"}

// Open loads the authority kept in dir, or makes one. ips lists the addresses to cover.
func Open(dir, host string, ips func() []net.IP) (*Maker, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Maker{ips: ips}
	host = strings.ToLower(host)
	m.names = []string{"localhost"}
	if host != "" && host != "localhost" {
		m.names = append(m.names, host, host+".local")
	}
	crt, kf := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	err := m.load(crt, kf)
	if errors.Is(err, os.ErrNotExist) {
		err = m.create(crt, kf, host)
	}
	if err != nil {
		return nil, err
	}
	// A name it may not vouch for would make the whole certificate invalid.
	m.names = slices.DeleteFunc(m.names, func(n string) bool {
		return !slices.ContainsFunc(m.ca.PermittedDNSDomains, func(d string) bool { return n == d || strings.HasSuffix(n, "."+d) })
	})
	return m, nil
}

func (m *Maker) load(crt, kf string) error {
	kb, err := os.ReadFile(kf)
	if err != nil {
		return err
	}
	cb, err := os.ReadFile(crt)
	if err != nil {
		return err
	}
	k, _ := pem.Decode(kb)
	c, _ := pem.Decode(cb)
	if k == nil || c == nil {
		return errors.New("certs: the saved certificate can't be read")
	}
	if m.key, err = x509.ParseECPrivateKey(k.Bytes); err != nil {
		return err
	}
	if m.ca, err = x509.ParseCertificate(c.Bytes); err != nil {
		return err
	}
	m.caPEM = cb
	return nil
}

func (m *Maker) create(crt, kf, host string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "labhub on " + host, Organization: []string{"labhub"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: slices.Clone(domains),
	}
	if host != "" && !strings.Contains(host, ".") {
		t.PermittedDNSDomains = append(t.PermittedDNSDomains, host)
	}
	for _, r := range ranges {
		_, n, _ := net.ParseCIDR(r)
		t.PermittedIPRanges = append(t.PermittedIPRanges, n)
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	m.caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	// The certificate first: a key without one would never be usable.
	if err := os.WriteFile(crt, m.caPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(kf, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	m.key = key
	m.ca, err = x509.ParseCertificate(der)
	return err
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

// CA is the authority's certificate, in PEM.
func (m *Maker) CA() []byte { return m.caPEM }

// Get is for tls.Config.GetCertificate. It keeps up with changing addresses.
func (m *Maker) Get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaf != nil && time.Since(m.at) < 5*time.Second {
		return m.leaf, nil
	}
	m.at = time.Now()
	ips := []net.IP{net.IPv4(127, 0, 0, 1).To4(), net.IPv6loopback}
	for _, ip := range m.ips() {
		if slices.ContainsFunc(m.ca.PermittedIPRanges, func(n *net.IPNet) bool { return n.Contains(ip) }) {
			ips = append(ips, ip)
		}
	}
	want := slices.Clone(m.names)
	for _, ip := range ips {
		want = append(want, ip.String())
	}
	slices.Sort(want)
	if m.leaf != nil && slices.Equal(want, m.have) && time.Until(m.leaf.Leaf.NotAfter) > 30*24*time.Hour {
		return m.leaf, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "labhub"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: m.names, IPAddresses: ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, m.ca, &key.PublicKey, m.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	m.leaf, m.have = &tls.Certificate{Certificate: [][]byte{der, m.ca.Raw}, PrivateKey: key, Leaf: leaf}, want
	log.Printf("HTTPS certificate made for %s", strings.Join(want, ", "))
	return m.leaf, nil
}
