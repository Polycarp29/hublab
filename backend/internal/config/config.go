// Package config reads the API service's settings from flags and LABHUB_* env vars.
package config

import (
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// DefaultAllow: loopback, private LANs, CGNAT/Tailscale (100.64/10), and IPv6
// local ranges. Requests from anywhere else (the public internet) are refused.
const DefaultAllow = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,::1/128,fc00::/7,fe80::/10"

type Config struct {
	Listen        string // address to bind, ideally the VPN address
	DataDir       string // holds labhub.db
	AgentToken    string // optional shared agent secret, for development; real agents enroll with join tokens
	AgentDir      string // folder with labhub-agent-linux-<arch> binaries served to the installer
	AdminUser     string // first owner account name (default "admin")
	AdminPassword string // used only to create the first owner account
	TLSCert       string
	TLSKey        string
	NotifyURL     string
	HTTPS         string         // port of the HTTPS side; "" = none
	DevOrigins    bool           // allow the Vite dev server's origin on WebSockets
	PublicURLs    []string       // how agents and browsers reach this hub, e.g. http://192.168.1.10:8080
	Allow         []netip.Prefix // client networks allowed to talk to the hub
}

func Load() (*Config, error) {
	c := &Config{}
	flag.StringVar(&c.Listen, "listen", env("LABHUB_LISTEN", "127.0.0.1:8080"), "address to listen on")
	flag.StringVar(&c.DataDir, "data", env("LABHUB_DATA", "./data"), "data directory")
	flag.StringVar(&c.TLSCert, "tls-cert", env("LABHUB_TLS_CERT", ""), "TLS certificate file")
	flag.StringVar(&c.TLSKey, "tls-key", env("LABHUB_TLS_KEY", ""), "TLS key file")
	flag.BoolVar(&c.DevOrigins, "dev", os.Getenv("LABHUB_DEV") == "1", "development mode")
	flag.StringVar(&c.AgentDir, "agent-dir", env("LABHUB_AGENT_DIR", "./bin/agents"), "folder with agent binaries for the installer")
	flag.StringVar(&c.NotifyURL, "notify-url", env("LABHUB_NOTIFY_URL", ""), "also send alerts here, as plain text (e.g. an ntfy topic)")
	flag.StringVar(&c.HTTPS, "https", env("LABHUB_HTTPS", "auto"), "port for HTTPS with labhub's own certificate, or off (auto: 8443, if other computers can connect)")
	publicURL := flag.String("public-url", env("LABHUB_PUBLIC_URL", ""), "comma-separated base URLs agents use to reach this hub, most preferred first")
	allow := flag.String("allow", env("LABHUB_ALLOW", DefaultAllow), "comma-separated client networks (CIDR) allowed to connect")
	flag.Parse()

	for _, u := range strings.Split(*publicURL, ",") {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u == "" {
			continue
		}
		p, err := url.Parse(u)
		if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" || (p.Path != "" && p.Path != "/") {
			return nil, fmt.Errorf("-public-url: %q must look like http://host:port", u)
		}
		c.PublicURLs = append(c.PublicURLs, u)
	}
	for _, s := range strings.Split(*allow, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("-allow: %q is not a CIDR range", s)
		}
		c.Allow = append(c.Allow, p.Masked())
	}

	c.AgentToken = os.Getenv("LABHUB_AGENT_TOKEN")
	c.AdminUser = env("LABHUB_ADMIN_USER", "admin")
	c.AdminPassword = os.Getenv("LABHUB_ADMIN_PASSWORD")
	if c.AgentToken != "" && len(c.AgentToken) < 16 {
		return nil, errors.New("LABHUB_AGENT_TOKEN, if set, must be 16+ characters")
	}
	if c.HTTPS == "auto" {
		c.HTTPS = "8443"
		if local := !strings.Contains(","+c.Listen, ",:") && !strings.Contains(c.Listen, "0.0.0.0"); local {
			c.HTTPS = ""
		}
	}
	if c.HTTPS == "off" || c.TLSCert != "" {
		c.HTTPS = ""
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return nil, errors.New("set both -tls-cert and -tls-key, or neither")
	}
	return c, nil
}

func (c *Config) TLS() bool { return c.TLSCert != "" }

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
