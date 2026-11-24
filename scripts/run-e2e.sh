#!/usr/bin/env bash
# Runs every end-to-end suite against a freshly started API binary.
# Used by CI and locally:   make build && ./scripts/run-e2e.sh
# Requires PostgreSQL, Redis and S3-compatible storage (docker compose up -d)
# plus the Python packages from `make e2e-deps`.
set -euo pipefail

BIN=${BIN:-./bin/api}
BASE=${BASE:-http://localhost:8080}
LOG=${LOG:-/tmp/meteraiku-api.log}
STATE=$(mktemp)
PID=""

stop() { if [ -n "$PID" ]; then kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; PID=""; fi; }
trap 'stop; rm -f "$STATE"' EXIT

start() {
  stop
  env "$@" "$BIN" >>"$LOG" 2>&1 &
  PID=$!
  for _ in $(seq 1 60); do
    if curl -fs "$BASE/healthz" >/dev/null; then return 0; fi
    sleep 0.5
  done
  echo "API did not become healthy; last log lines:" >&2
  tail -n 40 "$LOG" >&2
  exit 1
}

echo "== happy path (identity auto-approve)"
start IDENTITY_AUTO_APPROVE=true
python3 tests/e2e.py

echo "== admin panel (manual identity review)"
start IDENTITY_AUTO_APPROVE=false
python3 tests/e2e_admin.py

echo "== stamping provider failure + retry"
start STAMPING_PROVIDER=mock-fail
python3 tests/e2e_failure.py fail "$STATE"
start
python3 tests/e2e_failure.py retry "$STATE"

echo "All end-to-end suites passed."
