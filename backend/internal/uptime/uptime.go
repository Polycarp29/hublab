// Package uptime checks that websites and ports answer.
package uptime

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"labhub/internal/store"
)

const (
	tooLong  = 10 * time.Second
	failures = 2 // in a row before it counts as down
	certSoon = 14 * 24 * time.Hour
)

// State is how a check stands.
type State struct {
	At    time.Time // last looked; zero = not yet
	OK    bool
	Took  time.Duration
	Msg   string
	Since time.Time // when it became up or down
	Cert  time.Time // when its HTTPS certificate ends; zero = none
	fails int
}

// Down: it has failed often enough to say so.
func (s State) Down() bool { return !s.OK && s.fails >= failures }

type Watcher struct {
	st   *store.Store
	slot chan struct{}

	mu    sync.Mutex
	state map[int64]State
	going map[int64]bool
}

func New(st *store.Store) *Watcher {
	return &Watcher{st: st, slot: make(chan struct{}, 10), state: map[int64]State{}, going: map[int64]bool{}}
}

func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			list, err := w.st.Checks(ctx)
			if err != nil {
				continue
			}
			w.forget(list)
			for _, c := range list {
				if !c.Paused && now.Sub(w.State(c.ID).At) >= time.Duration(c.Every)*time.Second {
					w.start(ctx, c)
				}
			}
		}
	}
}

func (w *Watcher) forget(list []store.Check) {
	keep := map[int64]bool{}
	for _, c := range list {
		keep[c.ID] = !c.Paused
	}
	w.mu.Lock()
	for id := range w.state {
		if !keep[id] {
			delete(w.state, id)
		}
	}
	w.mu.Unlock()
}

func (w *Watcher) State(id int64) State {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state[id]
}

// Reset forgets how a check stood, as when it was changed.
func (w *Watcher) Reset(id int64) {
	w.mu.Lock()
	delete(w.state, id)
	w.mu.Unlock()
}

func (w *Watcher) start(ctx context.Context, c store.Check) {
	w.mu.Lock()
	if w.going[c.ID] {
		w.mu.Unlock()
		return
	}
	w.going[c.ID] = true
	w.mu.Unlock()
	go func() {
		defer func() { w.mu.Lock(); delete(w.going, c.ID); w.mu.Unlock() }()
		w.slot <- struct{}{}
		defer func() { <-w.slot }()
		began := time.Now()
		cert, err := Try(ctx, c)
		if ctx.Err() != nil {
			return
		}
		took := time.Since(began)
		w.mu.Lock()
		s := w.state[c.ID]
		if s.At.IsZero() || s.OK != (err == nil) {
			s.Since = began
		}
		s.At, s.OK, s.Took, s.Cert, s.Msg = began, err == nil, took, cert, ""
		if err != nil {
			s.Msg = words(err)
			s.fails++
		} else {
			s.fails = 0
		}
		w.state[c.ID] = s
		w.mu.Unlock()
		if err := w.st.AddCheckResult(context.WithoutCancel(ctx), c.ID, began, err == nil, took); err != nil {
			log.Printf("uptime: %v", err)
		}
	}()
}

// Valid reports what is wrong with a target, or nil.
func Valid(target string) error {
	if len(target) > 500 || strings.ContainsAny(target, " \t\r\n\x00") {
		return errors.New("that isn't an address")
	}
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return errors.New("a website starts with http:// or https://")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || port == "" {
		return errors.New("write a website as https://example.com, or a port as host:port")
	}
	return nil
}

// Try looks once. It also tells when an HTTPS certificate ends.
func Try(ctx context.Context, c store.Check) (cert time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, tooLong)
	defer cancel()
	if !strings.Contains(c.Target, "://") {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.Target)
		if err == nil {
			conn.Close()
		}
		return cert, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Target, nil)
	if err != nil {
		return cert, err
	}
	req.Header.Set("User-Agent", "labhub")
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: c.Insecure}}}
	resp, err := client.Do(req)
	if err != nil {
		return cert, err
	}
	defer resp.Body.Close()
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 && !c.Insecure {
		cert = resp.TLS.PeerCertificates[0].NotAfter
	}
	if resp.StatusCode >= 400 {
		return cert, fmt.Errorf("it answers with error %d", resp.StatusCode)
	}
	if c.Keyword != "" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return cert, err
		}
		if !strings.Contains(string(body), c.Keyword) {
			return cert, fmt.Errorf("the page doesn't say %q", c.Keyword)
		}
	}
	return cert, nil
}

func words(err error) string {
	var dns *net.DNSError
	var unknown x509.UnknownAuthorityError
	var expired x509.CertificateInvalidError
	var name x509.HostnameError
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer within 10 seconds"
	case errors.As(err, &dns):
		return "its name can't be found"
	case errors.As(err, &expired) && expired.Reason == x509.Expired:
		return "its certificate has expired"
	case errors.As(err, &unknown), errors.As(err, &name), errors.As(err, &expired):
		return "its certificate isn't trusted"
	case strings.Contains(err.Error(), "connection refused"):
		return "it refuses connections"
	case errors.As(err, &op):
		return "can't connect: " + op.Err.Error()
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return err.Error()
}

// Problem is something an alert should say.
type Problem struct {
	ID   int64
	Kind string // down, cert
	Text string
}

func (w *Watcher) Problems(ctx context.Context) []Problem {
	list, err := w.st.Checks(ctx)
	if err != nil {
		return nil
	}
	var out []Problem
	for _, c := range list {
		s := w.State(c.ID)
		if c.Paused || s.At.IsZero() {
			continue
		}
		if s.Down() {
			out = append(out, Problem{c.ID, "down", fmt.Sprintf("%s is down: %s", c.Name, s.Msg)})
		}
		if !s.Cert.IsZero() && time.Until(s.Cert) < certSoon {
			out = append(out, Problem{c.ID, "cert", fmt.Sprintf("%s: its HTTPS certificate ends on %s", c.Name, s.Cert.Local().Format("2 January"))})
		}
	}
	return out
}

// Known reports whether a check has been looked at since the hub started.
func (w *Watcher) Known(id int64) bool { return !w.State(id).At.IsZero() }
