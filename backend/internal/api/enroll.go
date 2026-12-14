package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/auth"
	"labhub/internal/demo"
	"labhub/internal/store"
)

const joinTokenTTL = 15 * time.Minute

// Capabilities a server can allow. Enforced by the hub.
var knownCaps = map[string]bool{"shell": true, "files": true, "sync": true, "desktop": true}

// POST /api/v1/enroll-tokens (owner): a one-time token for adding a server.
func (api *API) createJoinToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   string   `json:"name"`
		Tags   []string `json:"tags"`
		Caps   []string `json:"caps"`
		Access string   `json:"access"` // what the install command will ask for; only for the record
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	if !agentgw.ValidName(in.Name) {
		writeErr(w, http.StatusBadRequest, "server name: letters, digits, dots, dashes and underscores, up to 63 characters")
		return
	}
	if _, err := api.store.GetServer(r.Context(), in.Name); err == nil {
		writeErr(w, http.StatusConflict, "a server with that name already exists: remove it first to re-enroll")
		return
	}
	var caps []string
	for _, c := range in.Caps {
		if !knownCaps[c] {
			writeErr(w, http.StatusBadRequest, "unknown capability: "+c)
			return
		}
		caps = append(caps, c)
	}
	var tags []string
	for _, t := range in.Tags {
		if t = strings.TrimSpace(t); t != "" && !strings.Contains(t, ",") && len(t) <= 32 {
			tags = append(tags, t)
		}
	}

	token := auth.NewSecret("jt_")
	by := auth.UserFrom(r.Context()).Username
	jt, err := api.store.CreateJoinToken(r.Context(), auth.HashToken(token), in.Name, strings.Join(tags, ","), strings.Join(caps, ","), by, joinTokenTTL)
	if err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, by, in.Name, "enroll", "Created a join token (valid 15 min)"+map[string]string{"control": ", to control programs and services", "admin": ", with FULL ADMIN access"}[in.Access])
	hubURL := ""
	if urls := api.public(); len(urls) > 0 {
		hubURL = urls[0]
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"name":       jt.Name,
		"token":      token,
		"expires_at": rfc3339(jt.ExpiresAt),
		"hub_url":    hubURL, // what the install command should use ("" = the page's own address)
	})
}

// POST /api/v1/demo (owner): adds a make-believe Windows computer.
func (api *API) addDemo(w http.ResponseWriter, r *http.Request) {
	if api.demo == nil {
		writeErr(w, http.StatusNotFound, "there is no demo")
		return
	}
	if err := api.demo(r.Context()); errors.Is(err, demo.ErrTaken) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, demo.Name, "enroll", "Added the demo computer")
	writeJSON(w, http.StatusCreated, map[string]string{"name": demo.Name})
}

// POST /api/v1/agent/enroll (public, rate limited): an agent trades a join
// token for its own long-lived secret. The secret is returned once; only its
// hash is stored.
func (api *API) enrollAgent(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if api.auth.Limited(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	jt, err := api.store.RedeemJoinToken(r.Context(), auth.HashToken(strings.TrimSpace(in.Token)))
	if errors.Is(err, store.ErrTokenInvalid) {
		api.auth.Failed(ip)
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	secret := auth.NewSecret("as_")
	if err := api.store.EnrollServer(r.Context(), jt.Name, jt.Tags, jt.Caps, auth.HashToken(secret)); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, jt.CreatedBy, jt.Name, "enroll", "Agent enrolled from "+ip)
	writeJSON(w, http.StatusOK, map[string]any{
		"name": jt.Name, "secret": secret, "connect_path": "/agent/v1/connect",
		"hubs": api.gw.Hubs(), // every address the agent may use; empty = derive from the enroll URL
	})
}

// DELETE /api/v1/servers/{name} (owner): forget a server and cut its agent off.
func (api *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := api.store.DeleteServer(r.Context(), name); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return
	} else if err != nil {
		serverErr(w, err)
		return
	}
	api.gw.Disconnect(name)
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "enroll", "Removed server; its agent secret no longer works")
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v1/agent/download/{arch}: agent binary for the installer.
func (api *API) downloadAgent(w http.ResponseWriter, r *http.Request) {
	arch := r.PathValue("arch")
	name := agentgw.ProgramFile(arch)
	if name == "" {
		writeErr(w, http.StatusNotFound, "unsupported: use amd64, arm64, windows-amd64 or windows-arm64")
		return
	}
	path := filepath.Join(api.agentDir, name)
	if _, err := os.Stat(path); err != nil {
		writeErr(w, http.StatusNotFound, "this hub has no agent binary for "+arch+": build it with make deploy")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="labhub-agent`+filepath.Ext(name)+`"`)
	http.ServeFile(w, r, path)
}

// GET /api/v1/agent/install.sh: the one-line installer. Contains no secrets;
// the join token is passed in the environment by the person running it.
func (api *API) installScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(installSh, "@@HUB@@", api.installFrom(r))))
}

// GET /api/v1/agent/install.ps1: the same for Windows.
func (api *API) installWindows(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(installPs1, "@@HUB@@", api.installFrom(r))))
}

// installFrom is the address a new agent should use for the hub.
func (api *API) installFrom(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	base := scheme + "://" + r.Host
	if urls := api.public(); len(urls) > 0 {
		base = urls[0] // the advertised address, so agents don't depend on how the page was opened
	}
	return base
}

const installSh = `#!/bin/sh
# labhub agent installer
#   curl -fsSL @@HUB@@/api/v1/agent/install.sh | sudo LABHUB_JOIN=<token> sh
# Installs /usr/local/bin/labhub-agent, enrolls it with the one-time token,
# and runs it as a systemd service under a dedicated "labhub" user (as root
# with LABHUB_ADMIN=1).
set -eu

HUB="@@HUB@@"

if [ -z "${LABHUB_JOIN:-}" ]; then
  echo "labhub: LABHUB_JOIN is not set (copy the full command from the Add server page)" >&2
  exit 1
fi
if [ "$(id -u)" -ne 0 ]; then
  echo "labhub: run this as root, e.g. with sudo" >&2
  exit 1
fi
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "labhub: unsupported CPU $(uname -m)" >&2; exit 1 ;;
esac

echo "labhub: downloading agent ($ARCH)"
TMP="$(mktemp)"
trap 'rm -f "$TMP"' EXIT
curl -fsSL "$HUB/api/v1/agent/download/$ARCH" -o "$TMP"
install -m 0755 "$TMP" /usr/local/bin/labhub-agent

# Who labhub is on this computer.
RUNAS=labhub
if [ "${LABHUB_ADMIN:-}" = 1 ]; then
  RUNAS=root
  echo "labhub: FULL ADMIN ACCESS was chosen. Labhub will run as root: its operators"
  echo "labhub: will be able to read, change and delete everything on this computer."
elif ! id labhub >/dev/null 2>&1; then
  useradd --system --create-home --shell /bin/bash labhub
fi

mkdir -p /etc/labhub
echo "labhub: enrolling"
/usr/local/bin/labhub-agent enroll -hub "$HUB" -token "$LABHUB_JOIN" -config /etc/labhub/agent.json
chown "$RUNAS:$RUNAS" /etc/labhub/agent.json
chmod 0600 /etc/labhub/agent.json

cat > /etc/systemd/system/labhub-agent.service <<UNIT
[Unit]
Description=labhub agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/labhub-agent -config /etc/labhub/agent.json
User=$RUNAS
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT

if [ "${LABHUB_DESKTOP:-}" = 1 ]; then
  echo "labhub: installing the remote desktop (TigerVNC and Openbox)"
  if command -v apt-get >/dev/null; then
    { apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -yq --no-install-recommends tigervnc-standalone-server openbox xterm; } || DESKTOP_FAILED=1
  elif command -v dnf >/dev/null; then
    dnf install -y tigervnc-server-minimal openbox xterm || DESKTOP_FAILED=1
  else
    DESKTOP_FAILED=1
  fi
  if [ -n "${DESKTOP_FAILED:-}" ]; then
    echo "labhub: could not install the remote desktop; everything else will still work" >&2
  fi
fi

if [ "${LABHUB_CONTROL:-}" = 1 ] && [ "$RUNAS" != root ]; then
  /usr/local/bin/labhub-agent allow-control -user labhub || echo "labhub: could not allow control of programs and services; everything else will still work" >&2
fi

systemctl daemon-reload
systemctl enable labhub-agent
systemctl restart labhub-agent
echo "labhub: agent installed and running. Shells run as the '$RUNAS' user."
`

const installPs1 = `# labhub agent installer for Windows, to run as administrator:
#   $env:LABHUB_JOIN='<token>'; irm @@HUB@@/api/v1/agent/install.ps1 | iex
# Puts the agent in Program Files, enrolls it with the one-time token and makes
# it a Windows service with an account of its own (with full access if
# LABHUB_ADMIN is 1).
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  $hub = '@@HUB@@'
  try {
    if (-not $env:LABHUB_JOIN) { throw 'LABHUB_JOIN is not set: copy the whole command from the Add server page.' }
    $me = New-Object Security.Principal.WindowsPrincipal ([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run this as administrator: right-click Start, choose Terminal (Admin), and paste it there.' }
    if ([Environment]::OSVersion.Version.Build -lt 17763) { throw 'This needs Windows 10 (version 1809), Windows Server 2019 or newer.' }
    $cpu = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 }
    switch ($cpu) {
      'AMD64' { $kind = 'windows-amd64' }
      'ARM64' { $kind = 'windows-arm64' }
      default { throw "This kind of processor ($cpu) is not supported." }
    }
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $dir = Join-Path $env:ProgramFiles 'labhub'
    $exe = Join-Path $dir 'labhub-agent.exe'
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    Write-Host "labhub: downloading the agent ($kind)"
    $new = Join-Path $dir 'labhub-agent.new.exe'
    Invoke-WebRequest -UseBasicParsing -Uri "$hub/api/v1/agent/download/$kind" -OutFile $new
    Write-Host 'labhub: enrolling'
    & $new enroll -hub $hub
    if ($LASTEXITCODE -ne 0) { throw 'Enrolling did not work.' }
    if (Test-Path $exe) {
      & $exe uninstall-service
      if ($LASTEXITCODE -ne 0) { throw 'Could not stop the labhub that is already here.' }
    }
    Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $dir 'data\labhub-agent.exe')
    Move-Item -Force $new $exe

    $mode = @('-limited')
    if ($env:LABHUB_ADMIN -eq '1') {
      $mode = @()
      Write-Host 'labhub: FULL ADMIN ACCESS was chosen. Its operators will be able to read, change'
      Write-Host 'labhub: and delete everything on this computer.'
    }
    & $exe install-service @mode
    if ($LASTEXITCODE -ne 0) { throw 'Could not make it a Windows service.' }
    Write-Host 'labhub: done. This computer shows up in labhub in a few seconds.' -ForegroundColor Green
  } catch {
    Write-Host "labhub: $($_.Exception.Message)" -ForegroundColor Red
  } finally {
    Remove-Item Env:LABHUB_JOIN, Env:LABHUB_ADMIN -ErrorAction SilentlyContinue
  }
}
`
