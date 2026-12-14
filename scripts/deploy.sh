#!/usr/bin/env bash
# Build labhub, back up, restart the installed hub and check it is healthy.
# If it isn't, the previous programs are put back.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
unit=${LABHUB_UNIT:-labhub-api}
bin=${LABHUB_BIN:-$root/backend/bin}
data=${LABHUB_DATA:-$HOME/.local/share/labhub}
url=${LABHUB_URL:-http://127.0.0.1:8080}
step() { printf '\n== %s\n' "$*"; }
die() { echo "deploy: $*" >&2; exit 1; }

systemctl --user is-active --quiet "$unit" || die "the $unit service isn't running (systemctl --user status $unit)"
mkdir -p "$bin"
exec 9>"$bin/.deploy.lock"
flock -n 9 || die "another deploy is running"

step "Building the web app"
cd "$root/frontend"
if [ ! -d node_modules ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then npm ci; fi
npm run build

step "Testing and building the hub and agents"
cd "$root/backend"
go vet ./...
GOOS=windows go vet ./cmd/labhub-agent
go test ./...
new=$bin/.new
rm -rf "$new"
mkdir -p "$new/agents"
go build -o "$new/labhub-api" ./cmd/labhub-api
go build -o "$new/labhub-agent" ./cmd/labhub-agent
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags '-s -w' -o "$new/agents/labhub-agent-linux-$arch" ./cmd/labhub-agent
  CGO_ENABLED=0 GOOS=windows GOARCH=$arch go build -trimpath -ldflags '-s -w' -o "$new/agents/labhub-agent-windows-$arch.exe" ./cmd/labhub-agent
done

# Phones need the app signed with the same key every time, so it is kept with the data.
if ! LABHUB_DATA=$data "$root/scripts/android.sh" "$new/agents/labhub.apk"; then
  echo "(no Android app this time; the rest goes on)"
fi

step "Backing up"
mkdir -p "$data/backups/deploy"
db=$data/backups/deploy/before-$(date +%Y%m%d-%H%M%S).db
(umask 077; python3 -I - "$data/labhub.db" "$db" <<'PY'
import sqlite3, sys
src, dst = sqlite3.connect(sys.argv[1], timeout=10), sqlite3.connect(sys.argv[2])
src.backup(dst)
assert dst.execute("pragma integrity_check").fetchone()[0] == "ok"
PY
)
ls -1t "$data"/backups/deploy/before-*.db | tail -n +6 | xargs -r -d '\n' rm --
echo "database: $db"
old=$bin/previous
rm -rf "$old"
mkdir -p "$old"
files=(labhub-api labhub-agent agents/labhub-agent-linux-amd64 agents/labhub-agent-linux-arm64 agents/labhub-agent-windows-amd64.exe agents/labhub-agent-windows-arm64.exe agents/labhub.apk)
mkdir -p "$bin/agents" "$old/agents"
for f in "${files[@]}"; do [ ! -f "$bin/$f" ] || cp -p "$bin/$f" "$old/$f"; done

# Copy next to the target, then rename: safe while the program is running.
put() { for f in "${files[@]}"; do
  [ ! -f "$1/$f" ] || { cp -p "$1/$f" "$bin/$f.tmp"; mv "$bin/$f.tmp" "$bin/$f"; }
done; }

# Healthy = the new program itself answers and is still the same process 3 s later.
healthy() {
  local pid again
  for _ in $(seq 20); do
    sleep 1
    pid=$(systemctl --user show -p MainPID --value "$unit")
    [ "${pid:-0}" != 0 ] && [ "$(readlink "/proc/$pid/exe" 2>/dev/null)" = "$(readlink -f "$bin/labhub-api")" ] || continue
    curl -fsS -m 2 -o /dev/null "$url/api/v1/health" 2>/dev/null || continue
    sleep 3
    again=$(systemctl --user show -p MainPID --value "$unit")
    [ "$pid" = "$again" ] && curl -fsS -m 2 -o /dev/null "$url/api/v1/health" && return 0
  done
  return 1
}

step "Restarting $unit"
rollback() {
  trap - ERR INT TERM
  set +e
  echo "deploy: the new version didn't start properly; putting the old one back" >&2
  put "$old"
  systemctl --user reset-failed "$unit" 2>/dev/null
  systemctl --user restart "$unit"
  if healthy; then echo "deploy: the old version is running again" >&2
  else echo "deploy: THE OLD VERSION ISN'T HEALTHY EITHER" >&2; fi
  echo "logs: journalctl --user -u $unit -n 50   database backup: $db" >&2
  exit 1
}
trap rollback ERR INT TERM
put "$new"
systemctl --user restart "$unit"
if ! healthy; then rollback; fi
trap - ERR INT TERM
rm -rf "$new"
echo "Live: $url"
