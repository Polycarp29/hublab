// Package api serves labhub's REST and WebSocket endpoints and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/agentgw"
	"labhub/internal/auth"
	"labhub/internal/lab"
	"labhub/internal/phones"
	"labhub/internal/proto"
	"labhub/internal/runner"
	"labhub/internal/store"
	"labhub/internal/syncjobs"
	"labhub/internal/uptime"
)

type API struct {
	store      *store.Store
	auth       *auth.Service
	gw         *agentgw.Gateway
	sync       *syncjobs.Manager
	runner     *runner.Manager
	uptime     *uptime.Watcher
	web        fs.FS // built frontend (index.html at the root)
	dev        bool
	agentDir   string          // agent binaries for the installer
	public     func() []string // base URLs that work now, best first (may be empty)
	securePort string          // of HTTPS with our own certificate; "" = none
	ca         []byte          // who signed that
	allow      []netip.Prefix  // client networks allowed in
	pairings   pairings
	lab        *lab.Lab
	phoneFiles *phones.Files
	phoneCache *phones.Cache // nil = nothing is kept
	router     *phones.Router
	demo       func(context.Context) error // adds the demo computer
}

func New(st *store.Store, a *auth.Service, gw *agentgw.Gateway, sync *syncjobs.Manager, run *runner.Manager, up *uptime.Watcher, web fs.FS, dev bool, agentDir string, public func() []string, allow []netip.Prefix) *API {
	return &API{phoneFiles: phones.NewFiles(), store: st, auth: a, gw: gw, sync: sync, runner: run, uptime: up, web: web, dev: dev, agentDir: agentDir, public: public, allow: allow}
}

// SetSecure says where HTTPS is and which authority signed its certificate. Call before Handler.
func (api *API) SetSecure(port string, ca []byte) { api.securePort, api.ca = port, ca }

// SetDemo says how to add the demo computer. Call before Handler.
func (api *API) SetDemo(add func(context.Context) error) { api.demo = add }

func (api *API) Handler() http.Handler {
	mux := http.NewServeMux()
	req := api.auth.Require

	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": proto.Version, "https_port": api.securePort})
	})

	mux.HandleFunc("GET /labhub-ca.crt", func(w http.ResponseWriter, r *http.Request) {
		if len(api.ca) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="labhub-ca.crt"`)
		w.Write(api.ca)
	})

	// auth
	mux.HandleFunc("POST /api/v1/auth/login", api.login)
	mux.HandleFunc("POST /api/v1/auth/totp", api.loginTOTP)
	mux.Handle("POST /api/v1/auth/logout", req("viewer", http.HandlerFunc(api.logout)))
	mux.Handle("GET /api/v1/me", req("viewer", http.HandlerFunc(api.me)))
	mux.Handle("POST /api/v1/me/totp/setup", req("viewer", http.HandlerFunc(api.totpSetup)))
	mux.Handle("POST /api/v1/me/totp/enable", req("viewer", http.HandlerFunc(api.totpEnable)))

	// servers
	mux.Handle("GET /api/v1/servers", req("viewer", http.HandlerFunc(api.listServers)))
	mux.Handle("GET /api/v1/servers/{name}", req("viewer", http.HandlerFunc(api.getServer)))
	mux.Handle("GET /api/v1/servers/{name}/metrics", req("viewer", http.HandlerFunc(api.metrics)))
	mux.Handle("GET /api/v1/servers/{name}/services", req("viewer", http.HandlerFunc(api.listServices)))
	mux.Handle("GET /api/v1/servers/{name}/control", req("operator", http.HandlerFunc(api.getControl)))
	mux.Handle("GET /api/v1/servers/{name}/tasks", req("operator", http.HandlerFunc(api.listTasks)))
	mux.Handle("POST /api/v1/servers/{name}/tasks/end", req("operator", http.HandlerFunc(api.endTask)))
	mux.Handle("POST /api/v1/servers/{name}/services", req("operator", http.HandlerFunc(api.controlService)))
	// devops
	op := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, req("operator", f)) }
	op("GET /api/v1/jobs", api.listJobs)
	op("POST /api/v1/jobs", api.createJob)
	op("PUT /api/v1/jobs/{id}", api.updateJob)
	op("DELETE /api/v1/jobs/{id}", api.deleteJob)
	op("GET /api/v1/jobs/{id}/env", api.getEnv)
	op("PUT /api/v1/jobs/{id}/env", api.putEnv)
	op("GET /api/v1/servers/{name}/git", api.gitInfo)
	op("POST /api/v1/jobs/{id}/run", api.runJob)
	op("GET /api/v1/jobs/{id}/runs", api.listRuns)
	op("GET /api/v1/runs/{id}", api.getRun)
	op("POST /api/v1/runs/{id}/stop", api.stopRun)
	mux.Handle("GET /api/v1/checks", req("viewer", http.HandlerFunc(api.listChecks)))
	op("POST /api/v1/checks", api.saveCheck)
	op("PUT /api/v1/checks/{id}", api.saveCheck)
	op("DELETE /api/v1/checks/{id}", api.deleteCheck)
	mux.Handle("GET /api/v1/servers/{name}/history", req("viewer", http.HandlerFunc(api.history)))
	mux.Handle("GET /api/v1/alerts", req("viewer", http.HandlerFunc(api.listAlerts)))
	mux.Handle("GET /api/v1/servers/{name}/containers", req("operator", http.HandlerFunc(api.listContainers)))
	mux.Handle("POST /api/v1/servers/{name}/containers", req("operator", http.HandlerFunc(api.controlContainer)))
	mux.Handle("GET /api/v1/servers/{name}/containers/stats", req("operator", http.HandlerFunc(api.containerStats)))
	mux.Handle("GET /api/v1/servers/{name}/containers/logs", req("operator", http.HandlerFunc(api.containerLogs)))
	mux.Handle("GET /api/v1/servers/{name}/storage", req("operator", http.HandlerFunc(api.storage)))
	mux.Handle("POST /api/v1/servers/{name}/storage/clear", req("operator", http.HandlerFunc(api.clearStorage)))
	mux.Handle("GET /api/v1/servers/{name}/storage/usage", req("operator", http.HandlerFunc(api.usage)))
	mux.Handle("GET /api/v1/servers/{name}/terminals", req("operator", http.HandlerFunc(api.listTerminals)))
	mux.Handle("POST /api/v1/servers/{name}/agent/update", req("owner", http.HandlerFunc(api.updateAgent)))
	mux.Handle("GET /api/v1/servers/{name}/shell", req("operator", http.HandlerFunc(api.shell)))
	mux.Handle("POST /api/v1/servers/{name}/wake", req("operator", http.HandlerFunc(api.wake)))
	mux.Handle("PUT /api/v1/servers/{name}/mac", req("owner", http.HandlerFunc(api.setMAC)))
	mux.Handle("DELETE /api/v1/servers/{name}", req("owner", http.HandlerFunc(api.deleteServer)))

	// files (phase 3)
	mux.Handle("GET /api/v1/servers/{name}/files", req("operator", http.HandlerFunc(api.listFiles)))
	mux.Handle("DELETE /api/v1/servers/{name}/files", req("operator", http.HandlerFunc(api.deleteFile)))
	mux.Handle("POST /api/v1/servers/{name}/files/mkdir", req("operator", http.HandlerFunc(api.makeFolder)))
	mux.Handle("POST /api/v1/servers/{name}/files/rename", req("operator", http.HandlerFunc(api.renameFile)))
	mux.Handle("GET /api/v1/servers/{name}/files/content", req("operator", http.HandlerFunc(api.downloadFile)))
	mux.Handle("PUT /api/v1/servers/{name}/files/content", req("operator", http.HandlerFunc(api.uploadFile)))

	// sync (phase 4)
	mux.Handle("GET /api/v1/sync", req("viewer", http.HandlerFunc(api.listSync)))
	mux.Handle("POST /api/v1/sync", req("operator", http.HandlerFunc(api.createSync)))
	mux.Handle("PUT /api/v1/sync/{id}", req("operator", http.HandlerFunc(api.scheduleSync)))
	mux.Handle("DELETE /api/v1/sync/{id}", req("operator", http.HandlerFunc(api.deleteSync)))
	mux.Handle("POST /api/v1/sync/{id}/run", req("operator", http.HandlerFunc(api.runSync)))
	mux.Handle("POST /api/v1/sync/{id}/stop", req("operator", http.HandlerFunc(api.stopSync)))

	// remote desktop (phase 5)
	mux.Handle("GET /api/v1/servers/{name}/desktop", req("operator", http.HandlerFunc(api.desktop)))
	mux.Handle("POST /api/v1/servers/{name}/desktop", req("operator", http.HandlerFunc(api.startDesktop)))
	mux.Handle("PUT /api/v1/servers/{name}/desktop", req("operator", http.HandlerFunc(api.keepDesktop)))
	mux.Handle("DELETE /api/v1/servers/{name}/desktop", req("operator", http.HandlerFunc(api.stopDesktop)))

	// enrollment (phase 2)
	if api.lab != nil {
		api.labRoutes(mux)
	}
	// phones
	mux.Handle("GET /api/v1/phones", req("viewer", http.HandlerFunc(api.listPhones)))
	mux.Handle("POST /api/v1/phones/pair", req("owner", http.HandlerFunc(api.pairPhone)))
	mux.Handle("DELETE /api/v1/phones/{id}", req("owner", http.HandlerFunc(api.deletePhone)))
	mux.Handle("POST /api/v1/phones/{id}/ports", req("owner", http.HandlerFunc(api.phonePorts)))
	mux.HandleFunc("POST /api/v1/phone/enroll", api.enrollPhone)
	mux.HandleFunc("POST /api/v1/phone/report", api.phoneReport)
	mux.HandleFunc("POST /api/v1/phone/files/wait", api.phoneWait)
	mux.HandleFunc("POST /api/v1/phone/job/{job}/done", api.phoneDone)
	mux.HandleFunc("PUT /api/v1/phone/job/{job}/files/content", api.phoneSends)
	mux.HandleFunc("GET /api/v1/phone/job/{job}/files/content", api.phoneGets)
	mux.HandleFunc("GET /api/v1/phone/labhub.apk", api.downloadApp)

	mux.Handle("POST /api/v1/demo", req("owner", http.HandlerFunc(api.addDemo)))
	mux.Handle("POST /api/v1/enroll-tokens", req("owner", http.HandlerFunc(api.createJoinToken)))
	mux.HandleFunc("POST /api/v1/agent/enroll", api.enrollAgent)
	mux.HandleFunc("GET /api/v1/agent/install.sh", api.installScript)
	mux.HandleFunc("GET /api/v1/agent/install.ps1", api.installWindows)
	mux.HandleFunc("GET /api/v1/agent/download/{arch}", api.downloadAgent)

	// audit + users
	mux.Handle("GET /api/v1/audit", req("viewer", http.HandlerFunc(api.listAudit)))
	mux.Handle("GET /api/v1/users", req("owner", http.HandlerFunc(api.listUsers)))
	mux.Handle("POST /api/v1/users", req("owner", http.HandlerFunc(api.createUser)))

	// unknown API paths are JSON 404s, not the SPA
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no such endpoint")
	})

	// agents
	mux.HandleFunc("GET /agent/v1/connect", api.gw.HandleAgent)
	mux.HandleFunc("GET /agent/v1/transfer/{id}", api.gw.HandleTransfer)
	mux.HandleFunc("POST /agent/v1/transfer/{id}", api.gw.HandleTransfer)

	// web app (SPA): real files, else index.html for client-side routes
	mux.Handle("/", api.spa())

	return api.allowlist(securityHeaders(jsonOnlyWrites(mux)))
}

// allowlist refuses clients outside the allowed networks (by TCP peer address).
func (api *API) allowlist(next http.Handler) http.Handler {
	if len(api.allow) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, err := netip.ParseAddr(auth.ClientIP(r))
		if err == nil {
			ip = ip.Unmap()
			for _, p := range api.allow {
				if p.Contains(ip) {
					next.ServeHTTP(w, r)
					return
				}
			}
		}
		log.Printf("refused %s: not in -allow networks", r.RemoteAddr)
		http.Error(w, "forbidden", http.StatusForbidden)
	})
}

// ---- auth handlers ----

type userView struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	TOTPEnabled bool   `json:"totp_enabled"`
	LastSeenAt  string `json:"last_seen_at"` // RFC 3339, empty if never
}

func view(u *store.User) userView {
	return userView{ID: u.ID, Username: u.Username, Role: u.Role, TOTPEnabled: u.TOTPEnabled(), LastSeenAt: rfc3339(u.LastSeenAt)}
}

func (api *API) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	ip := auth.ClientIP(r)
	u, challenge, err := api.auth.Login(r.Context(), ip, strings.TrimSpace(in.Username), in.Password)
	switch {
	case errors.Is(err, auth.ErrTooMany):
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	case err != nil:
		api.audit(r, in.Username, "", "login", "Sign-in failed: wrong username or password")
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	case challenge != "":
		writeJSON(w, http.StatusOK, map[string]any{"totp_required": true, "challenge": challenge})
		return
	}
	api.finishLogin(w, r, u, "Signed in")
}

func (api *API) loginTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct{ Challenge, Code string }
	if !readJSON(w, r, &in) {
		return
	}
	u, err := api.auth.CompleteTOTP(r.Context(), auth.ClientIP(r), in.Challenge, strings.TrimSpace(in.Code))
	if errors.Is(err, auth.ErrTooMany) {
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if err != nil {
		api.audit(r, "", "", "login", "Sign-in failed: wrong 2FA code")
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	api.finishLogin(w, r, u, "Signed in with 2FA")
}

func (api *API) finishLogin(w http.ResponseWriter, r *http.Request, u *store.User, msg string) {
	if err := api.auth.StartSession(w, r, u); err != nil {
		serverErr(w, err)
		return
	}
	if fresh, err := api.store.UserByID(r.Context(), u.ID); err == nil {
		u = fresh // picks up last_seen_at set by StartSession
	}
	api.audit(r, u.Username, "", "login", msg)
	writeJSON(w, http.StatusOK, map[string]any{"user": view(u)})
}

func (api *API) logout(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	api.auth.EndSession(w, r)
	api.audit(r, u.Username, "", "login", "Signed out")
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, view(auth.UserFrom(r.Context())))
}

func (api *API) totpSetup(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	secret, otpURL, err := api.auth.SetupTOTP(r.Context(), u)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauth_url": otpURL})
}

func (api *API) totpEnable(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !readJSON(w, r, &in) {
		return
	}
	u := auth.UserFrom(r.Context())
	if err := api.auth.EnableTOTP(r.Context(), u, strings.TrimSpace(in.Code)); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	api.audit(r, u.Username, "", "security", "Turned on 2FA")
	w.WriteHeader(http.StatusNoContent)
}

// ---- servers ----

type serverView struct {
	Name        string     `json:"name"`
	Online      bool       `json:"online"`
	Tags        []string   `json:"tags"`
	LastSeen    string     `json:"last_seen"` // RFC 3339
	Sessions    int        `json:"sessions"`
	Caps        []string   `json:"caps"`
	MAC         string     `json:"mac"`          // set by an owner, may be empty
	WakeMACs    []string   `json:"wake_macs"`    // what "power on" would wake; empty = not possible yet
	DesktopKeep bool       `json:"desktop_keep"` // leave the remote desktop running when nobody is connected
	AgentUpdate string     `json:"agent_update"` // "", "waiting" or "manual"
	Info        proto.Info `json:"info"`
}

func (api *API) listServers(w http.ResponseWriter, r *http.Request) {
	rows, err := api.store.ListServers(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	live := api.gw.Live()
	out := make([]serverView, 0, len(rows))
	for _, row := range rows {
		out = append(out, api.merge(row, live))
	}
	writeJSON(w, http.StatusOK, out)
}

func (api *API) getServer(w http.ResponseWriter, r *http.Request) {
	row, err := api.store.GetServer(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.merge(*row, api.gw.Live()))
}

func (api *API) merge(row store.ServerRow, live map[string]agentgw.Status) serverView {
	v := serverView{Name: row.Name, LastSeen: rfc3339(row.LastSeenAt), Tags: splitTags(row.Tags), Caps: splitTags(row.Caps), MAC: row.MAC, DesktopKeep: row.DesktopKeep}
	if st, ok := live[row.Name]; ok {
		v.Online, v.Sessions, v.Info = true, st.Sessions, st.Info
		v.AgentUpdate = api.gw.AgentUpdate(st.Info)
	} else {
		json.Unmarshal([]byte(row.InfoJSON), &v.Info) // last known info
	}
	v.WakeMACs = wakeMACs(row.MAC, v.Info)
	return v
}

func (api *API) metrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, api.gw.Metrics(r.PathValue("name")))
}

func (api *API) listServices(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := api.gw.Supports(name, proto.FeatureServices)
	var b []byte
	if err == nil {
		b, err = api.gw.FS(r.Context(), name, proto.FSReq{Op: proto.FSServices})
	}
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(b))
}

var termID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// listTerminals: this person's, still running on a server.
func (api *API) listTerminals(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := api.store.GetServer(r.Context(), name)
	if err != nil || !row.HasCap("shell") {
		writeErr(w, http.StatusForbidden, "shell access is turned off for this server")
		return
	}
	mine := []proto.Term{}
	if api.gw.Supports(name, proto.FeatureTerms) == nil {
		b, err := api.gw.FS(r.Context(), name, proto.FSReq{Op: proto.FSTerms})
		if err != nil {
			api.filesErr(w, name, err)
			return
		}
		var all []proto.Term
		json.Unmarshal(b, &all)
		for _, t := range all {
			if t.Owner == auth.UserFrom(r.Context()).Username {
				mine = append(mine, t)
			}
		}
	}
	writeJSON(w, http.StatusOK, mine)
}

func (api *API) updateAgent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := api.gw.UpdateAgent(name); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "agent", "Updated the agent")
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) shell(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := api.store.GetServer(r.Context(), name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such server")
		return
	}
	if !hasCap(row.Caps, "shell") {
		writeErr(w, http.StatusForbidden, "shell access is turned off for this server")
		return
	}
	if _, ok := api.gw.Live()[name]; !ok {
		writeErr(w, http.StatusNotFound, "server is not connected")
		return
	}
	up := websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10, CheckOrigin: api.sameOrigin}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already wrote the error
	}
	conn.SetReadLimit(1 << 20)
	defer conn.Close()

	u := auth.UserFrom(r.Context())
	cols, _ := strconv.ParseUint(r.URL.Query().Get("cols"), 10, 16)
	rows, _ := strconv.ParseUint(r.URL.Query().Get("rows"), 10, 16)
	start := time.Now()
	api.audit(r, u.Username, name, "shell", "Opened shell")
	term := r.URL.Query().Get("term")
	if !termID.MatchString(term) || api.gw.Supports(name, proto.FeatureTerms) != nil {
		term = ""
	}
	err = api.gw.Shell(name, conn, uint16(cols), uint16(rows), term, u.Username)
	if err != nil {
		log.Printf("shell %s@%s: %v", u.Username, name, err)
	}
	api.audit(r, u.Username, name, "shell", "Closed shell after "+time.Since(start).Round(time.Second).String())
}

// sameOrigin is the WebSocket CSRF check: the page's origin must be this host.
// In -dev mode the Vite server on localhost proxies to us, so allow localhost.
func (api *API) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return api.dev && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

// ---- audit + users ----

func (api *API) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	events, err := api.store.ListAudit(r.Context(), store.AuditFilter{
		Limit: limit, Before: before, User: q.Get("user"), Server: q.Get("server"), Event: q.Get("event"),
	})
	if err != nil {
		serverErr(w, err)
		return
	}
	type eventView struct {
		ID      int64  `json:"id"`
		At      string `json:"at"` // RFC 3339
		User    string `json:"user"`
		Server  string `json:"server"`
		Event   string `json:"event"`
		Details string `json:"details"`
		IP      string `json:"ip"`
	}
	out := make([]eventView, 0, len(events))
	for _, e := range events {
		out = append(out, eventView{ID: e.ID, At: rfc3339(e.At), User: e.User, Server: e.Server, Event: e.Event, Details: e.Details, IP: e.IP})
	}
	writeJSON(w, http.StatusOK, out)
}

func (api *API) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := api.store.ListUsers(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]userView, 0, len(users))
	for _, u := range users {
		out = append(out, view(u))
	}
	writeJSON(w, http.StatusOK, out)
}

func (api *API) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Role string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Username == "" || len(in.Username) > 64 || !auth.ValidRole(in.Role) {
		writeErr(w, http.StatusBadRequest, "username and a role (owner, operator, viewer) are required")
		return
	}
	pw := auth.RandomPassword()
	hash, err := auth.HashPassword(pw)
	if err != nil {
		serverErr(w, err)
		return
	}
	u, err := api.store.CreateUser(r.Context(), in.Username, hash, in.Role)
	if err != nil {
		writeErr(w, http.StatusConflict, "that username is taken")
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, "", "users", "Created user "+u.Username+" ("+u.Role+")")
	writeJSON(w, http.StatusCreated, map[string]any{"user": view(u), "temporary_password": pw})
}

// ---- web app ----

func (api *API) spa() http.Handler {
	files := http.FileServer(http.FS(api.web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := api.web.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(api.web, "index.html")
		if err != nil {
			http.Error(w, "web app not built: run npm run build in frontend/", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

// ---- helpers ----

func (api *API) audit(r *http.Request, user, server, event, details string) {
	// WithoutCancel: an action must be recorded even if the browser has gone away.
	if err := api.store.AddAudit(context.WithoutCancel(r.Context()), store.Event{User: user, Server: server, Event: event, Details: details, IP: auth.ClientIP(r)}); err != nil {
		log.Printf("audit: %v", err)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func serverErr(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

func hasCap(caps, c string) bool {
	for _, x := range strings.Split(caps, ",") {
		if strings.TrimSpace(x) == c {
			return true
		}
	}
	return false
}

// rfc3339 formats unix seconds for the API; 0 becomes "".
func rfc3339(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

func splitTags(s string) []string {
	out := []string{}
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// jsonOnlyWrites is the CSRF guard for REST: POST/PUT/PATCH to /api must be
// application/json, which a cross-site form cannot send without a CORS
// preflight (and we answer no CORS). Forms can't send DELETE at all, and a
// cross-site fetch DELETE needs a preflight too, so DELETE may have no body.
func jsonOnlyWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := r.Method
		if strings.HasPrefix(r.URL.Path, "/api/") && (m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch) {
			ct := r.Header.Get("Content-Type")
			// File uploads: a cross-site page can't send a PUT of this type without a preflight either.
			upload := m == http.MethodPut && ct == "application/octet-stream" && strings.HasSuffix(r.URL.Path, "/files/content")
			if !upload && !strings.HasPrefix(ct, "application/json") {
				writeErr(w, http.StatusUnsupportedMediaType, "requests must be application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN") // the desktop shows our own pages in windows
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self'; frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}
