// labhub-api is the backend service: REST + WebSocket API, auth, agent
// gateway and audit log. It also serves the built frontend.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/alerts"
	"labhub/internal/api"
	"labhub/internal/auth"
	"labhub/internal/certs"
	"labhub/internal/config"
	"labhub/internal/demo"
	"labhub/internal/lab"
	"labhub/internal/phones"
	"labhub/internal/proto"
	"labhub/internal/reach"
	"labhub/internal/runner"
	"labhub/internal/secret"
	"labhub/internal/store"
	"labhub/internal/syncjobs"
	"labhub/internal/uptime"
	"labhub/internal/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "install-service" {
		installService(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "set-password" {
		setPassword(os.Args[2:])
		return
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := bootstrapOwner(ctx, st, cfg.AdminUser, cfg.AdminPassword); err != nil {
		log.Fatal(err)
	}

	authSvc := auth.New(st, cfg.TLS())
	where := reach.New(cfg.PublicURLs, cfg.Listen)
	gw := agentgw.New(cfg.AgentToken, st, where.URLs, cfg.AgentDir)
	secure, err := startSecure(cfg)
	if err != nil {
		log.Printf("no HTTPS: %v", err) // worth having, not worth failing over
	} else if secure != nil {
		gw.SetSecure(cfg.HTTPS, string(secure.maker.CA()))
	}
	go gw.WatchAddresses(ctx.Done())
	syncMgr, err := syncjobs.New(ctx, st, gw)
	if err != nil {
		log.Fatal(err)
	}
	defer syncMgr.Wait() // runs end when ctx does; let them save their result
	box, err := secret.Open(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	runs, err := runner.New(ctx, st, gw, box)
	if err != nil {
		log.Fatal(err)
	}
	defer runs.Wait()
	up := uptime.New(st)
	go up.Run(ctx)
	router := phones.NewRouter()
	go router.Run(ctx)
	phoneLab := lab.New(cfg.DataDir)
	watcher := alerts.New(st, gw, up, router, cfg.NotifyURL)
	watcher.SetLab(phoneLab)
	go watcher.Run(ctx)
	app := api.New(st, authSvc, gw, syncMgr, runs, up, web.FS(), cfg.DevOrigins, cfg.AgentDir, where.URLs, cfg.Allow)

	pretend := demo.New(ctx, st, cfg.DataDir, cfg.Listen, cfg.TLS())
	app.SetRouter(router)
	app.SetLab(phoneLab)
	app.SetPhoneCache(phones.NewCache(filepath.Join(cfg.DataDir, "phones")))
	app.SetDemo(pretend.Add)

	go func() { // housekeeping: sessions every 10 min, a database backup once a day (keep 7)
		backup := func() {
			if path, err := st.Backup(ctx, filepath.Join(cfg.DataDir, "backups"), 7); err != nil {
				log.Printf("backup failed: %v", err)
			} else if path != "" {
				log.Printf("database backed up to %s", path)
			}
		}
		backup()
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				authSvc.Sweep(ctx)
				if err := st.PruneAudit(ctx, 180*24*time.Hour, 200_000); err != nil {
					log.Printf("audit: %v", err)
				}
				st.PruneHistory(ctx, 95*24*time.Hour)
				st.PruneAlerts(ctx, 90*24*time.Hour)
				backup() // no-op unless the day changed
			}
		}
	}()

	if secure != nil {
		app.SetSecure(cfg.HTTPS, secure.maker.CA())
	}

	// -listen takes one or more comma-separated addresses, e.g.
	// "127.0.0.1:8080,192.168.1.10:8080" (local + LAN/VPN, not every interface).
	handler := app.Handler()
	errc := make(chan error, 1)
	var servers []*http.Server
	for _, addr := range strings.Split(cfg.Listen, ",") {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			continue
		}
		srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, srv)
		go func() {
			var err error
			if cfg.TLS() {
				err = srv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
			} else {
				err = srv.ListenAndServe()
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s: %w", addr, err)
			}
		}()
		log.Printf("labhub-api %s listening on %s (tls=%v, dev=%v)", proto.Version, addr, cfg.TLS(), cfg.DevOrigins)
	}

	if secure != nil {
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0), // browsers that don't trust it yet
			TLSConfig:    &tls.Config{GetCertificate: secure.maker.Get, MinVersion: tls.VersionTLS12},
			TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}} // HTTP/1.1, which the WebSockets need
		servers = append(servers, srv)
		go func() {
			if err := srv.ServeTLS(secure.ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("HTTPS: %v", err)
			}
		}()
		log.Printf("HTTPS on port %s", cfg.HTTPS)
	}

	pretend.Resume()

	select {
	case err := <-errc:
		log.Fatal(err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, srv := range servers {
		srv.Shutdown(shutdown)
	}
}

type secureSide struct {
	maker *certs.Maker
	ln    net.Listener
}

// startSecure prepares HTTPS, or returns nil if it is off.
func startSecure(cfg *config.Config) (*secureSide, error) {
	if cfg.HTTPS == "" {
		return nil, nil
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	m, err := certs.Open(filepath.Join(cfg.DataDir, "tls"), host, reach.Local)
	if err != nil {
		return nil, err
	}
	// To the same networks as -listen.
	first, _, _ := strings.Cut(cfg.Listen, ",")
	on, _, err := net.SplitHostPort(strings.TrimSpace(first))
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(on, cfg.HTTPS))
	if err != nil {
		return nil, err
	}
	return &secureSide{m, ln}, nil
}

// installService registers the hub with systemd (starts at boot, restarts on
// crash). Every argument after "install-service" is passed to the service, e.g.
//
//	labhub-api install-service -listen :8080 -data ~/.local/share/labhub -public-url http://10.8.0.1:8080
//
// LABHUB_AGENT_TOKEN (if set now) goes into a private env file next to the unit.
// As root: a system service. As a normal user: a systemd --user service.
func installService(args []string) {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	exe, _ = filepath.EvalSymlinks(exe)
	for i, a := range args { // make relative paths absolute: the service runs from /
		if (strings.HasPrefix(a, "./") || strings.HasPrefix(a, "../")) && i > 0 {
			if abs, err := filepath.Abs(a); err == nil {
				args[i] = abs
			}
		}
	}

	root := os.Geteuid() == 0
	unitDir, envDir, wantedBy, ctl := "/etc/systemd/system", "/etc/labhub", "multi-user.target", []string{"systemctl"}
	if !root {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		unitDir, envDir, wantedBy, ctl = filepath.Join(cfgDir, "systemd", "user"), filepath.Join(cfgDir, "labhub"), "default.target", []string{"systemctl", "--user"}
	}
	for _, d := range []string{unitDir, envDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			log.Fatal(err)
		}
	}
	envPath := filepath.Join(envDir, "api.env")
	var env strings.Builder
	for _, k := range []string{"LABHUB_AGENT_TOKEN"} {
		if v := os.Getenv(k); v != "" {
			fmt.Fprintf(&env, "%s=%s\n", k, v)
		}
	}
	if err := os.WriteFile(envPath, []byte(env.String()), 0o600); err != nil {
		log.Fatal(err)
	}

	quoted := make([]string, 0, len(args)+1)
	for _, a := range append([]string{exe}, args...) {
		quoted = append(quoted, strconv.Quote(a))
	}
	unit := fmt.Sprintf(`[Unit]
Description=labhub hub (API + web app)
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=-%s
ExecStart=%s
Restart=always
RestartSec=3

[Install]
WantedBy=%s
`, envPath, strings.Join(quoted, " "), wantedBy)
	unitPath := filepath.Join(unitDir, "labhub-api.service")
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		log.Fatal(err)
	}
	for _, c := range [][]string{append(ctl, "daemon-reload"), append(ctl, "enable", "--now", "labhub-api"), append(ctl, "restart", "labhub-api")} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			log.Fatalf("%s: %v", strings.Join(c, " "), err)
		}
	}
	fmt.Printf("labhub hub is now a %s service: %s\n", map[bool]string{true: "system", false: "user"}[root], unitPath)
	fmt.Printf("Status and logs: %s status labhub-api   /   journalctl %s-u labhub-api -f\n", strings.Join(ctl, " "), map[bool]string{true: "", false: "--user "}[root])
	if !root {
		fmt.Println("To start it at boot (before anyone logs in), run once:")
		fmt.Printf("  sudo loginctl enable-linger %s\n", os.Getenv("USER"))
	}
}

// bootstrapOwner creates the first owner account on an empty database, named
// LABHUB_ADMIN_USER (default "admin"), with LABHUB_ADMIN_PASSWORD or a random
// password printed once.
func bootstrapOwner(ctx context.Context, st *store.Store, username, password string) error {
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	generated := password == ""
	if generated {
		password = auth.RandomPassword()
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := st.CreateUser(ctx, username, hash, "owner"); err != nil {
		return err
	}
	if generated {
		log.Printf("created owner account: %s / %s  (shown once: change it after signing in)", username, password)
	} else {
		log.Printf("created owner account: %s (password from LABHUB_ADMIN_PASSWORD)", username)
	}
	return nil
}
