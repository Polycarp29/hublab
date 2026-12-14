package main

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The hub makes its own HTTPS certificate. It tells its agents, when they
// connect, which authority signed it; from then on they use it.

var hubTLS struct {
	sync.Mutex
	ca     string
	conf   *tls.Config
	client *http.Client
}

// trust sets the hub's own authority (PEM), on top of the usual ones.
func trust(ca string) {
	t := &hubTLS
	t.Lock()
	defer t.Unlock()
	if t.conf != nil && t.ca == ca {
		return
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM([]byte(ca))
	t.ca = ca
	t.conf = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	t.client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: dialHub, TLSClientConfig: t.conf.Clone()}}
}

func tlsConf() *tls.Config {
	trust(currentCA())
	hubTLS.Lock()
	defer hubTLS.Unlock()
	return hubTLS.conf.Clone()
}

func hubClient() *http.Client {
	trust(currentCA())
	hubTLS.Lock()
	defer hubTLS.Unlock()
	return hubTLS.client
}

func currentCA() string {
	hubTLS.Lock()
	defer hubTLS.Unlock()
	return hubTLS.ca
}

// secureWorks tries an encrypted connection to a wss:// address.
func secureWorks(hub string) bool {
	u, err := url.Parse(hub)
	if err != nil || u.Scheme != "wss" {
		return false
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), "443")
	}
	c := tlsConf()
	c.ServerName = u.Hostname()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr, c)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// saveConfig survives a power cut halfway, where the folder allows it.
func saveConfig(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".agent-")
	if err != nil { // the installer gives the agent the file, not its folder
		return os.WriteFile(path, b, 0o600)
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path) // CreateTemp makes it 0600
}
