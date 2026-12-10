#!/usr/bin/env bash
# Development copy of labhub: live-reloading web app, a hub and a test agent
# that rebuild when Go code changes. Its data lives in .dev/, apart from the
# installed hub. Ctrl-C stops everything.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
dev=$root/.dev
port=${LABHUB_DEV_PORT:-8081}
mkdir -p "$dev"
chmod 700 "$dev"

if ss -ltnH "sport = :$port or sport = :5173" | grep -q .; then
  echo "Port $port or 5173 is already in use. Is 'make dev' already running?" >&2
  exit 1
fi
[ -d frontend/node_modules ] || (cd frontend && npm ci)

hub='' agent='' vite=''
stop_go() {
  [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
  [ -z "$hub" ] || { kill "$hub" 2>/dev/null || true; wait "$hub" 2>/dev/null || true; }
  agent='' hub=''
}
cleanup() { stop_go; [ -z "$vite" ] || kill "$vite" 2>/dev/null || true; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

token=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
start_go() {
  (cd backend && go build -o "$dev/hub.new" ./cmd/labhub-api && go build -o "$dev/agent.new" ./cmd/labhub-agent) || return 1
  stop_go
  mv "$dev/hub.new" "$dev/hub"
  mv "$dev/agent.new" "$dev/agent"
  LABHUB_AGENT_TOKEN=$token LABHUB_ADMIN_USER=admin LABHUB_ADMIN_PASSWORD=changeme123 \
    "$dev/hub" -dev -listen "127.0.0.1:$port" -data "$dev/data" -agent-dir "$root/backend/bin/agents" & hub=$!
  LABHUB_AGENT_TOKEN=$token "$dev/agent" -config "$dev/no-config.json" \
    -hub "ws://127.0.0.1:$port/agent/v1/connect" -name dev-box & agent=$!
}
fingerprint() { find backend -type f \( -name '*.go' -o -name '*.sql' -o -name go.mod \) -printf '%T@ %p\n' | sort; }

last=$(fingerprint)
start_go || { echo "The Go code doesn't build; fix the errors above." >&2; exit 1; }

# 127.0.0.1, not localhost: cookies ignore ports, so on localhost signing in
# here would sign you out of the installed hub.
(cd frontend && LABHUB_API="http://127.0.0.1:$port" exec node_modules/.bin/vite --host 127.0.0.1 --port 5173 --strictPort) & vite=$!
echo "labhub dev: http://127.0.0.1:5173  (first sign-in: admin / changeme123)"

while kill -0 "$vite" 2>/dev/null; do
  sleep 1
  now=$(fingerprint)
  if [ "$now" != "$last" ]; then
    last=$now
    echo "Go code changed, rebuilding..."
    start_go || echo "Build failed; the previous version is still running." >&2
  fi
done
