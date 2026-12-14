package certs

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCerts(t *testing.T) {
	dir := t.TempDir()
	ip := net.ParseIP("192.168.1.5")
	m, err := Open(dir, "MyBox", func() []net.IP { return []net.IP{ip, net.ParseIP("8.8.8.8")} })
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(m.CA())
	ok := func(c *x509.Certificate, name string) bool {
		_, err := c.Verify(x509.VerifyOptions{Roots: pool, DNSName: name})
		return err == nil
	}
	leaf, err := m.Get(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"192.168.1.5": true, "mybox": true, "mybox.local": true, "localhost": true, "127.0.0.1": true, "8.8.8.8": false, "google.com": false} {
		if got := ok(leaf.Leaf, name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// Even with its key, it can't vouch for another site.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, bad := range []*x509.Certificate{{DNSNames: []string{"google.com"}}, {IPAddresses: []net.IP{net.ParseIP("8.8.8.8")}}} {
		bad.SerialNumber, bad.NotBefore, bad.NotAfter = serial(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		der, err := x509.CreateCertificate(rand.Reader, bad, m.ca, &key.PublicKey, m.key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := x509.ParseCertificate(der)
		if _, err := c.Verify(x509.VerifyOptions{Roots: pool}); err == nil {
			t.Errorf("vouched for %v %v", c.DNSNames, c.IPAddresses)
		}
	}
	// It moves with the computer, and stays the same authority.
	ip = net.ParseIP("10.0.0.9")
	m.at = time.Time{}
	leaf, _ = m.Get(nil)
	if !ok(leaf.Leaf, "10.0.0.9") || ok(leaf.Leaf, "192.168.1.5") {
		t.Error("did not follow the new address")
	}
	m2, err := Open(dir, "mybox", func() []net.IP { return nil })
	if err != nil || !bytes.Equal(m2.CA(), m.CA()) {
		t.Errorf("not kept: %v", err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "ca.key")); fi.Mode().Perm() != 0o600 {
		t.Error("the key is readable by others")
	}
}
