# labhub architecture

labhub is a self-hosted control plane for a homelab: one place to see every
server, open a shell, move and sync files, and use a remote desktop.

It is built as **two services** plus a small agent:

| Part | What it is | Tech |
|---|---|---|
| **frontend** (`frontend/`) | The web app people use | Vue 3, Vite, TypeScript, Vue Router, Pinia, xterm.js |
| **backend** (`backend/cmd/labhub-api`) | REST + WebSocket API, auth, agent gateway, audit | Go 1.22+, `net/http`, SQLite |
| **agent** (`backend/cmd/labhub-agent`) | Runs on each server, dials out to the backend | Go, PTY, `/proc` |

Everything is free and open source. Nothing listens on the servers themselves.

---

## 1. System overview

```
                 WireGuard / Tailscale overlay (hub never on the public internet)
 ┌──────────────────────────────────────────────────────────────────────────────┐
 │                                                                              │
 │  Browser ──HTTPS──►  labhub-api (one machine)                                │
 │  (Vue SPA)           ├─ /            static frontend (embedded build)        │
 │                      ├─ /api/v1/*    REST (JSON), session cookie              │
 │                      ├─ /api/v1/servers/{name}/shell   WebSocket (terminal)   │
 │                      ├─ /agent/v1/connect              WebSocket (agents)     │
 │                      └─ SQLite: users, sessions, servers, audit               │
 │                               ▲            ▲            ▲                     │
 │                      outbound WSS  (agents dial the hub; no inbound ports)    │
 │                        agent:pve-01   agent:nas    agent:docker-01            │
 └──────────────────────────────────────────────────────────────────────────────┘
```

**Production:** one Go binary serves both the API and the built frontend
(`go:embed`). **Development:** Vite serves the frontend on `:5173` and proxies
`/api` (including WebSockets) to the backend on `:8080`.

## 2. Repository layout

```
labhub/
├── backend/                      Go module "labhub"
│   ├── cmd/labhub-api/           API service entry point
│   ├── cmd/labhub-agent/         agent entry point
│   └── internal/
│       ├── config/               env + flags
│       ├── store/                SQLite access + embedded migrations
│       ├── auth/                 passwords (argon2id), sessions, TOTP, middleware
│       ├── agentgw/              agent registry, metrics history, shell relay
│       ├── api/                  HTTP handlers, JSON helpers, routing
│       ├── proto/                backend <-> agent message types
│       └── web/                  embedded frontend build (dist/)
├── frontend/                     Vue 3 app
│   └── src/
│       ├── api/                  typed fetch client + API types
│       ├── stores/               Pinia: auth, theme, servers
│       ├── router/               routes + auth guard
│       ├── styles/               tokens.css (design tokens), base.css
│       ├── components/           Lh* components from the design library
│       ├── layouts/              AppLayout (sidebar + content)
│       └── views/                one per screen
├── deploy/                       systemd units, docker-compose (later)
└── docs/ARCHITECTURE.md          this file
```

## 3. Backend

### 3.1 Packages and responsibilities

- **config:** reads `LABHUB_*` environment variables (listen address, data dir,
  agent token, bootstrap admin password).
- **store:** one SQLite file (`modernc.org/sqlite`, pure Go, no CGO). Migrations
  are SQL files embedded in the binary and applied at startup.
- **auth:** argon2id password hashes; random 32-byte session tokens (only their
  SHA-256 is stored); optional TOTP (RFC 6238); middleware that loads the user
  and checks role.
- **agentgw:** keeps the live agent connections, the latest system info, and
  one hour of metrics per server in memory (ring buffer, one point every 10 s).
  Relays shell sessions between browser and agent.
- **api:** all `/api/v1` handlers. Plain `net/http` with Go 1.22 method+path
  patterns; no web framework.

### 3.2 Data model (SQLite)

| Table | Columns |
|---|---|
| `users` | id, username (unique), password_hash, role (`owner`/`operator`/`viewer`), totp_secret, created_at, last_seen_at |
| `sessions` | token_hash (pk), user_id, created_at, expires_at, ip, user_agent |
| `servers` | name (pk), tags, caps, mac, secret_hash, first_seen_at, last_seen_at, info_json |
| `join_tokens` | id, token_hash, name, tags, caps, created_by, created_at, expires_at, used_at |
| `audit` | id, at, user, server, event, details, ip |

### 3.3 REST API (v1)

All JSON. Errors are `{"error": "message"}` with a matching HTTP status.

| Method | Path | Role | Purpose |
|---|---|---|---|
| POST | `/api/v1/auth/login` | — | `{username,password}` → `{user}` or `{totp_required:true, challenge}` |
| POST | `/api/v1/auth/totp` | — | `{challenge,code}` → `{user}` and session cookie |
| POST | `/api/v1/auth/logout` | any | end session |
| GET | `/api/v1/me` | any | current user |
| POST | `/api/v1/me/totp/setup` | any | new secret + `otpauth://` URL (not active yet) |
| POST | `/api/v1/me/totp/enable` | any | `{code}` confirms and turns on 2FA |
| GET | `/api/v1/servers` | viewer | list with status and latest metrics |
| GET | `/api/v1/servers/{name}` | viewer | one server |
| GET | `/api/v1/servers/{name}/metrics` | viewer | last hour: `{t[],cpu[],mem[]}` |
| WS | `/api/v1/servers/{name}/shell?cols=&rows=` | operator | terminal session (server must allow `shell`) |
| POST | `/api/v1/servers/{name}/wake` | operator | power on an offline server (Wake-on-LAN) |
| PUT | `/api/v1/servers/{name}/mac` | owner | `{mac}` sets the address to wake; empty = the one its agent reports |
| GET | `/api/v1/servers/{name}/files?path=` | operator | list a folder (empty path = the agent user's home) |
| GET | `/api/v1/servers/{name}/files/content?path=` | operator | download a file |
| PUT | `/api/v1/servers/{name}/files/content?path=&overwrite=1` | operator | upload (body: the file, `application/octet-stream`) |
| POST | `/api/v1/servers/{name}/files/mkdir` | operator | `{path}` |
| POST | `/api/v1/servers/{name}/files/rename` | operator | `{path,to}`; never replaces anything |
| DELETE | `/api/v1/servers/{name}/files?path=` | operator | delete a file or an empty folder |
| GET | `/api/v1/sync` | viewer | sync jobs with progress |
| POST | `/api/v1/sync` | operator | `{name,src_server,src_path,dst_server,dst_path,every_minutes}` |
| PUT | `/api/v1/sync/{id}` | operator | `{every_minutes}`; 0 = only when asked |
| POST | `/api/v1/sync/{id}/run`, `/stop` | operator | start or stop a run |
| DELETE | `/api/v1/sync/{id}` | operator | delete the job, not the files |
| DELETE | `/api/v1/servers/{name}` | owner | remove a server; its agent secret stops working |
| POST | `/api/v1/enroll-tokens` | owner | `{name,tags[],caps[]}` → one-time join token, valid 15 min |
| POST | `/api/v1/agent/enroll` | — (rate limited) | `{token}` → `{name, secret, connect_path}`; token used up |
| GET | `/api/v1/agent/install.sh` | — | one-line installer (no secrets inside) |
| GET | `/api/v1/agent/download/{amd64\|arm64}` | — | agent binary for the installer |
| GET | `/api/v1/audit?limit=&before=&user=&server=&event=` | viewer | audit events, newest first |
| GET | `/api/v1/users` | owner | list users |
| POST | `/api/v1/users` | owner | `{username,role}` → temporary password |
| GET | `/api/v1/health` | — | liveness |

### 3.4 Real-time protocols

**Browser ↔ backend shell** (`/api/v1/servers/{name}/shell`):
browser sends JSON text frames `{"t":"data","d":"ls\r"}` and
`{"t":"resize","c":120,"r":40}`; backend sends raw terminal output as binary
frames.

**Agent ↔ backend** (`/agent/v1/connect`): one WebSocket per agent, JSON
messages `{t, s, d, c, r, i, e}` (see `internal/proto`). Many shell sessions
are multiplexed over it by session id. The agent sends `hello` with system info
on connect and `stats` every 10 s.

### 3.5 Security model

- The backend binds to the VPN address only. TLS via `-tls-cert/-tls-key` or a
  reverse proxy.
- Session cookie: `HttpOnly`, `Secure` (when TLS), `SameSite=Strict`, 7-day
  expiry, revocable server-side.
- CSRF: `SameSite=Strict` plus every state-changing request must be
  `Content-Type: application/json` (which forms on other sites can't send
  without a CORS preflight, and we allow no CORS). WebSockets check `Origin`.
- Roles: `viewer` (read), `operator` (+ shell, files), `owner` (+ users,
  enrollment, settings). Per-server permissions come in phase 6.
- **Agent enrollment (phase 2):** an owner creates a one-time join token
  (15 min) on the Add server page. The installer trades it for the agent's own
  random secret; the hub stores only its SHA-256 and the server's allowed
  capabilities (`shell`, `files`, `sync`, `desktop`), which the hub enforces.
  Removing a server deletes its secret, so that agent is refused from then on.
  A shared `LABHUB_AGENT_TOKEN` is still accepted for development, but it can
  never act as an enrolled server. Per-agent client certificates (mTLS) remain
  a possible later hardening step.
- The installer runs the agent as a dedicated `labhub` system user.
- Every login, shell open/close and admin action is written to `audit`.
- Shells run as the agent's (non-root) user.

## 3.6 Reliability

| Failure | What happens |
|---|---|
| A server loses power / network | The hub pings every 15 s; a link silent for 45 s is dropped, so the server shows **Offline** within about a minute. It stays listed with its history. |
| The server comes back | The agent runs as a service (starts at boot) and reconnects with its saved secret. No re-enrollment. |
| The hub crashes | systemd restarts it (`Restart=always`); agents reconnect within seconds. |
| The hub sleeps or its network drops | Agents notice the silent link after 45 s and keep retrying (1 s … 30 s backoff with jitter) until it's back. |
| The hub's IP changes | Agents hold several hub addresses (`hubs` in `agent.json`): the advertised `-public-url` list, e.g. the LAN IP and the `.local` mDNS name, plus the address they enrolled through. The hub pushes its current list on every connect and agents save it. The hub listens on all interfaces (`-listen :8080`), so a new IP works immediately. |
| Someone outside your networks connects | `-allow` (default: loopback, private LANs, 100.64/10, IPv6 local) refuses them with 403. |
| The database is damaged or deleted | A consistent copy is written daily to `<data>/backups/labhub-YYYYMMDD.db` (7 kept). To restore: stop the hub, copy a backup over `labhub.db`, start it. |

Install the hub as a service with `labhub-api install-service <flags>`
(system service as root, systemd user service otherwise; for a user service
run `sudo loginctl enable-linger $USER` once so it starts at boot).

## 3.8 Files

Listing, renaming and deleting are messages on the agent's WebSocket. File
contents are not: the hub sends the agent a one-time transfer id, and the agent
opens its own HTTP request to `/agent/v1/transfer/{id}` (POST for a download,
GET for an upload), which the hub joins to the browser's request. TCP paces
both ends, so big files use little memory and never hold up a terminal.

Everything runs with the agent user's permissions and needs the server's
`files` capability. Uploads go to a temporary file beside the target and move
into place once complete. Changes, uploads and downloads are in the audit log.

## 3.9 Sync

A job copies new and changed files one way, from a folder on one server to a
folder on another, through the hub. It never deletes. Both folders must exist:
a missing one (say, an unmounted disk) fails the run instead of filling the
wrong disk.

Each run lists both folders. Same size and modified time means unchanged; same
size but different time is settled by comparing SHA-256; everything else is
copied, with its time and permissions. Symlinks and empty folders are skipped.
Agents open the folder with Go's `os.Root`, so no file name or symlink can
reach outside it. A scheduled job whose server is off waits until it is back;
a run that was cut short is retried after 5 minutes.

## 3.10 Remote desktop

Connecting starts a TigerVNC virtual screen with the Openbox window manager on
the server, as the agent's user; no monitor is needed and it is never the
screen plugged into the machine. VNC listens on a Unix socket only that user
can open: no TCP port, no VNC password. The picture travels over its own
WebSocket from the agent (`/agent/v1/transfer/{id}`), joined by the hub to the
browser's (`/api/v1/servers/{name}/desktop`), where noVNC shows it. Needs the
`desktop` capability and the operator role.

A server has one desktop, shared by everyone connected. It stops 30 minutes
after the last person leaves (agent flag `-desktop-idle`), unless the server's
**Keep running** box is ticked. It survives hub restarts, but not a restart of
the agent or the server.

## 3.11 Server statistics

Every 10 s the agent's `stats` message carries `Info.Detail`: CPU per thread,
load, temperature, memory, swap, local disks, network and disk speeds, the
busiest programs and a count of systemd services. It is kept in memory only;
CPU, memory and network keep one hour of history. The full service list is
fetched on request (`GET /api/v1/servers/{name}/services`). Agents too old to
send this still work; the web app says what is missing.

`Detail.Health` (agent `health.go`) is what changes more slowly. Every 30 s:
power and battery, who is signed in, failed sign-ins of the last day, listening
ports, graphics cards, read-only disks, the delay to the router, Wi-Fi signal
and kernel pressure. Every 30 min: waiting updates and, if the agent is root and
smartmontools is installed, disk health. It is gathered aside, so a slow command
never delays the measurements; -1 means not known. What each container uses is
fetched on request (`GET /api/v1/servers/{name}/containers/stats`).

## 3.12 Desktop

On screens at least 1000 px wide, home is `/desk`: icons, windows and a
taskbar. Each window is a same-origin frame running this same app at its own
address (`frontend/src/desk/`), with its own in-memory history, so windows are
independent and a narrow one gets the narrow layout. Frames report their title
and address to the desktop with `postMessage`; following a link to another app
asks it for a new window. Open windows are kept in `localStorage`. The hub
therefore lets pages be framed by itself (`frame-ancestors 'self'`), still by
nobody else. Phones, and anyone who prefers it, get plain pages.

## 3.13 Ending programs, controlling services

Operators can end programs and start, stop or restart services on servers
whose `shell` capability is on: a terminal could do the same. The agent acts as
its own user. To go further, root runs `labhub-agent allow-control -user USER`
once on the server: it installs a root-owned copy at
`/usr/local/sbin/labhub-helper` and a sudoers rule for `labhub-helper control`
only, which accepts just checked requests. `allow-control -off` undoes it.

A program is identified by its number and start time, since Linux reuses
numbers. Programs and services that labhub or the server depends on are
refused (`cmd/labhub-agent/control.go`). Everything is in the audit log.

## 3.14 Looking after itself

- **Addresses** (`internal/reach`): the hub works out its current addresses and
  tells its agents when they change. `-public-url` addresses go first, except
  private ones the computer doesn't have at the moment.
- **Terminals** outlive the connection: the agent keeps them for 12 hours
  unwatched, with the last 256 KB of output to show again. They belong to the
  person who opened them, and end when the agent restarts.
- **Agent updates**: agents compare their program's SHA-256 with the hub's and
  replace themselves when nothing is running. The newer program is kept in
  `~/.local/share/labhub-agent`; the installed one starts it, and goes back to
  itself after three starts that didn't connect.
- **Alerts** (`internal/alerts`): offline servers, full disks, memory, heat,
  failed services and syncs. `-notify-url` also posts them somewhere as text.
- **HTTPS** (`internal/certs`): on port 8443, with a certificate signed by an
  authority the hub makes for itself. Name constraints limit it to private
  addresses and home-network names. Agents learn it when they connect and then
  prefer `wss://`, falling back to `ws://`. Plain HTTP stays available.
- **Containers**: through the server's `docker` or `podman`.

## 3.15 DevOps

- **Run** (`internal/runner`): scripts on one server or several, by hand or on
  a schedule. They run as the agent's user and go on if the hub goes away. The
  last 256 KB of output and 50 runs per server are kept.
- **Deploy**: a generated script (`runner/deploy.go`) fetches a git project,
  fast-forwards, builds and starts it, checks an address, and goes back to the
  previous commit if that fails. It refuses rather than lose changed files or
  unpushed commits. Automatic deploys look every 5 minutes.
- **Uptime** (`internal/uptime`): HTTP(S) and TCP checks from the hub; two
  failures in a row count as down.
- **History**: five-minute averages of each server, kept for 95 days.

Jobs need the operator role and the server's `shell` capability.

## 3.16 Deployed apps

A project whose code comes from a folder (on any server, such as a laptop) or a
git address is an *app*: labhub keeps it itself, in `~/.labhub/apps/ID` of the
target's agent user (mode 0700, closed to the file browser).

- `releases/RUN-COMMIT`: the code of the last five versions, without git history.
- `current`: a symlink to the live one, switched only once it works.
- `env/RUN.env` (0600): the app's settings, linked as `.env` in the release.
- `shared/`: folders kept between versions, linked into each release. Writable
  bind mounts that hold only data are found with `docker compose config`.

Folder sources are sent as `git archive` (committed files only) through the
hub. Settings are stored in `jobs.env`, AES-256-GCM encrypted with
`<data>/secrets.key`, which database backups don't include: keep a copy of it.
Their values are masked in output. The Docker project name is fixed per app.

## 3.17 Windows computers

The same agent, built for Windows (`*_windows.go`; what only Linux does is in
files tagged `linux`, and `platform_*.go` holds what differs). It reports
`Info.Platform = "windows"`. Windows 10 1809, Server 2019 or newer.

- **Installing**: `install.ps1` puts it in `Program Files\labhub`, enrolls it
  and makes it a service: as SYSTEM with full admin, or else as the virtual
  account `NT SERVICE\labhub-agent`. The secret is in `data`, which only
  administrators and the agent may open.
- **Updating**: the service (`service_windows.go`) starts the agent and minds it.
  To update, the agent saves the new program in `data` and ends with code 42;
  the service then starts that one, or goes back to the installed one if it
  doesn't manage to connect three times running.
- **Paths**: drives are folders in `/`, so `C:\Users` is `/C:/Users` for the hub
  and web app. Names Windows would read differently are refused.
- **Terminals** are PowerShell in a pseudo console (ConPTY). Ending a program is
  always at once: Windows has no polite way that works from a service.
- **Not there yet**: remote desktop, containers, storage clean-up, run and
  deploy. The hub answers that labhub can't do this on Windows yet.
- **Demo**: `POST /api/v1/demo` (owner; a button on Add server) adds `demo-pc`, a
  make-believe one that lives in the hub's memory (`internal/demo`) and talks to
  it as an agent would. Removing the server ends it.
- **Its screen** looks like Windows 11 (`desk/Win*.vue`, `styles/win11.css`,
  `desk/skin.ts`); plain pages keep labhub's look.

## 3.18 Phones and the network

An Android app (`android/`, plain Java without libraries; `scripts/android.sh`
builds it with the SDK's own tools) reports how safe a phone is, about every
15 minutes. Phones aren't servers: labhub can't control them. They are in the
`phones` table, shown on the Phones page, and judged by `internal/phones`
(`Findings`); dangers become alerts.

- **Adding**: `POST /api/v1/phones/pair` (owner) makes a one-time code, shown as
  a QR code for `/phone#...` (no sign-in), where the phone gets the app and a
  `labhub://join` link. The app asks first, saying what it shares.
- **Encrypted only**: the link holds the SHA-256 of the hub's own certificate
  authority. The app fetches that authority, checks it against the hash, and
  from then on trusts nothing else. Over plain HTTP the page itself could be
  tampered with on a hostile network, so add phones on one you trust.
- **What it sends**: `Report.java`. Of apps, only those from outside an app store
  or that can see the whole screen.
- **Open ports**: `POST /api/v1/phones/{id}/ports` (owner) connects to some
  well-known ports, only on the private address a phone reported from in the
  last 5 minutes. There is no way to aim it at anything else.
- **The router** (`internal/phones/router.go`): the hub reads its own computer's
  ARP record of the router, and warns if its hardware address changes on the
  same network. It sends nothing and looks at no other device.
- **Its files** (`internal/phones/files.go`, `ShareService.java`): without adb. The
  person presses Share in the app and gives it Android's all-files access. While
  sharing, the app asks the hub for jobs (`POST /api/v1/phone/files/wait`, held
  up to 25 s), so nothing connects to the phone. Owners only; shared storage
  only, checked at both ends. It shows a notification and stops after an hour
  without use. In the API such a phone is the device `phone-ID` of the App lab's
  file routes.
- **Its photos, videos and music**: the app reads Android's own gallery
  (`media` job) and makes small pictures (`thumb` job, also how HEIC photos are
  shown). Files are viewed in parts (`view=1` with Range), so videos can be
  skipped through. The page (`PhonesView.vue`, `src/phone/`) draws the phone,
  and opens each of these from it.
- **While the phone is locked**: "Until I stop it" runs a foreground service of
  the kind specialUse, exempt from battery optimisation (the app asks), that is
  started again after it is ended. Some makers close apps anyway.
- **What is kept** (`internal/phones/cache.go`, `phones/ID` in the data folder,
  not encrypted): the list of the gallery, its small pictures, and photos that
  were opened (up to 15 MB each), at most 300 MB a phone, the longest unseen
  going first. It shows when the phone can't be reached. Removing a phone
  deletes it.
- **Signing key**: `android.keystore` in the data folder. Keep a copy: without it
  phones won't accept updates to the app.

## 3.19 App lab

For developing Android apps (`internal/lab`, `LabView.vue`, owners only): the
screen, apps and traffic, threats, processes, logs and files of one device on
one page. Everything goes through `adb` on the hub's own computer, so it works
only with devices whose owner turned debugging on and allowed this computer.

- **Connecting**: by cable, over Wi-Fi (`adb pair`, then `adb connect`; private
  addresses only), or an emulator of the hub's computer.
- **Measuring** (`watch.go`): one shell script every few seconds, only while the
  page is open. CPU from `/proc/*/stat`, traffic per app from `dumpsys
  netstats`, connections from `/proc/net/tcp*`, matched to apps by user id.
- **Threats**: connections are compared with Spamhaus DROP and Feodo Tracker;
  apps and files with the stalkerware indicators of Echap (CC-BY), by id,
  SHA-256 and addresses inside the app. Also: programs disguised as pictures,
  and apps from outside a store with much power. The lists are downloaded once
  a day to `threats/` in the data folder; nothing is sent. Bad ones become alerts.
  Names of websites aren't seen, only addresses, and no list knows everything.
- **Files**: shared storage (`/sdcard`) only, to and from the browser or any
  server with the files capability. Arrive whole or not at all.
- **Apps**: `adb install -r` from a server's file or the browser.

## 3.7 Power on (Wake-on-LAN)

Agents report their physical network cards; the hub remembers the last report,
so it knows the MAC address of a server that is off. **Power on** broadcasts a
magic packet (UDP port 9) on every IPv4 network the hub is attached to.

It needs: the hub on the same LAN as the server (broadcasts don't cross routers
or VPNs), Wake-on-LAN enabled in the server's BIOS and network card
(`sudo ethtool -s <card> wol g`), and normally a wired connection. Raspberry Pi
boards and most laptops on Wi-Fi can't be woken this way. The packet is
never acknowledged: the server is on when its agent connects.

## 4. Frontend

- **Stack:** Vue 3 (`<script setup>`, TypeScript), Vite, Vue Router, Pinia,
  xterm.js. Fonts are self-hosted with `@fontsource` (no Google requests):
  **Poppins** for headings and big numbers, **Inter** for body, small and medium
  text, **JetBrains Mono** for IPs, paths and the terminal.
- **Design tokens:** `styles/tokens.css` holds the exact light and dark tokens
  from the design canvas. The theme is one class (`th-light`/`th-dark`) on
  `<html>`, saved in `localStorage`.
- **Components:** the design library, one file each: `LhButton`, `LhStatus`,
  `LhStatTile`, `LhSparkline`, `LhMeter`, `LhIcon`, `LhTerminal`, `AppSidebar`.
- **Data:** `api/client.ts` wraps `fetch` (JSON, cookies, error type). Pinia
  stores own server state; views poll `/servers` every 5 s (WebSocket push
  later).
- **Routing:** `/login` is public; everything else needs a session (guard
  calls `/api/v1/me` once).

| Route | Screen | Phase |
|---|---|---|
| `/login` | Sign in + 2FA | 1 |
| `/` | Overview | 1 |
| `/servers/:name` | Server detail | 1 |
| `/terminal/:name?` | Web terminal | 1 |
| `/audit` | Audit log | 1 |
| `/files/:name?path=` | Files | 3 |
| `/sync` | Sync | 4 |
| `/desktop/:name?` | Remote desktop | 5 |
| `/servers/new` | Add server wizard | 2 |
| `/users` | Users & access | 6 |

## 5. Development and deployment

```sh
# backend (terminal 1)
cd backend && go mod tidy
LABHUB_AGENT_TOKEN=dev-token-0123456789 LABHUB_ADMIN_PASSWORD=changeme123 \
  go run ./cmd/labhub-api -listen 127.0.0.1:8080 -data ./data

# agent on the same machine (terminal 2)
LABHUB_AGENT_TOKEN=dev-token-0123456789 go run ./cmd/labhub-agent -hub ws://127.0.0.1:8080/agent/v1/connect

# frontend (terminal 3)
cd frontend && npm install && npm run dev      # http://localhost:5173
```

Production build: `npm run build` writes to `backend/internal/web/dist`, then
`go build ./cmd/labhub-api` produces one binary with the app inside.

## 6. Build phases

| Phase | Scope |
|---|---|
| **1** ✅ | Auth (password + optional TOTP), servers list/detail with metrics, web terminal, audit log |
| 2 ✅ | Add-server wizard, one-time join tokens, per-server agent secrets, installer |
| 3 ✅ | File browser: list, upload, download |
| 4 ✅ | Sync jobs (hash-diff transfer) |
| 5 ✅ | Remote desktop (VNC tunnel + noVNC) |
| 6 | Users UI, per-server permissions, session recording |

## 7. Defaults chosen (change any time)

- **Network:** works with any overlay. WireGuard or Headscale recommended.
- **Remote desktop:** VNC only. RDP via `guacd` would be an add-on.
- **Sync:** built in (phase 4), so no extra daemon is needed.
- **Architectures:** release builds for `amd64` and `arm64` (Raspberry Pi).
