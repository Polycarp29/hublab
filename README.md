# labhub

A self-hosted control plane for your homelab: see every server, open a web
shell, move files, sync folders and use remote desktop.

Two services plus a small agent. Full design: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

| Folder | Service | Tech |
|---|---|---|
| `frontend/` | Web app | Vue 3, Vite, TypeScript, Pinia, xterm.js |
| `backend/cmd/labhub-api` | API + agent gateway | Go, SQLite |
| `backend/cmd/labhub-agent` | Agent on each server | Go |

## Requirements

- Go 1.22 or newer (it downloads the 1.26 toolchain the module asks for automatically)
- Node.js 20 or newer

## Run in development

```sh
make dev      # http://127.0.0.1:5173, first sign-in: admin / changeme123
```

Starts a separate hub and test agent (data in `.dev/`) next to the installed
one. Screens reload and Go code rebuilds when you save. Ctrl-C stops it.

## Put changes live

```sh
make deploy
```

Builds and tests everything, backs up the database, restarts the installed hub
and puts the old programs back if the new ones don't start. Run the service
install below once first. Agents on other servers are not updated.

## Run the hub as a service (starts at boot, restarts on crash)

```sh
cd backend && make agents && go build -o bin/labhub-api ./cmd/labhub-api
./bin/labhub-api install-service -listen :8080 -data ~/.local/share/labhub \
  -agent-dir ./bin/agents -public-url http://<lan-ip>:8080,http://$(hostname).local:8080
sudo loginctl enable-linger $USER      # once: start at boot without logging in
```

Open `http://<lan-ip>:8080`. To update: `make deploy`.
Logs: `journalctl --user -u labhub-api -f`. Backups: `~/.local/share/labhub/backups/`.

## Computers without a screen

So a server comes back by itself after a power cut:

1. In its BIOS, once: set **Restore on AC Power Loss** (also "After Power Failure") to **Power On**.
2. Install the agent from the Add server page: it is a system service, so it starts with nobody logged in.
3. Use a network cable, and reserve the hub's IP address in the router.
4. Test it: pull the plug, put it back, and wait for it to show online.

Full-disk encryption that asks for a password at boot will stop this working.

## Build for production

```sh
cd backend
make            # builds the frontend into the binary, then labhub-api and labhub-agent
make GOARCH=arm64 api agent   # Raspberry Pi
```

Install with the units in `deploy/`. Keep the API on your WireGuard/Tailscale
address. See the security notes in the architecture doc.

## Status

Phase 1 done: sign in (password + optional TOTP), server list and detail with
live metrics, web terminal, audit log, user creation API.

Phase 2 done: Add server wizard → one-time join token → one-line installer
(`curl … | sudo LABHUB_JOIN=… sh`) → the agent enrolls and gets its own secret.
Per-server capabilities, remove/revoke a server. Build the installer's agent
binaries with `make agents` (served from `bin/agents`).

Phase 3 done: file browser (list, upload, download, new folder, rename, delete).
Plus Wake-on-LAN power on.

Phase 4 done: folder sync (one-way, on demand or scheduled).

Phase 5 done: remote desktop (a TigerVNC virtual screen with Openbox, started
on demand). Servers need `tigervnc-standalone-server openbox xterm`.

Next: users and permissions (phase 6).
