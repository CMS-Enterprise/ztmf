#!/usr/bin/env bash
#
# Run ZTMF with Decoder Ring locally (ztmf-misc#446): both Decoder Ring catalogs,
# the ZTMF API with the Star Wars seed, and the UI, from sibling checkouts.
#
#   up       migrate and seed each Decoder Ring catalog, start them, the API and the UI
#   down     stop what `up` started; Decoder Ring's shared database keeps running
#   status   show what is up
#
# Sibling checkouts (override with the variables):
#   ZTMF_UI_DIR    ../ztmf-ui
#   DR_ARS_DIR     ../zt-decoder-ring            Decoder Ring `main` (CMS ARS)
#   DR_NIST_DIR    ../zt-decoder-ring-standard   Decoder Ring `standard` (NIST); optional
#
# A Decoder Ring checkout needs `make setup` run in it once. A NIST checkout can
# be a worktree of the same clone:
#   git -C ../zt-decoder-ring worktree add ../zt-decoder-ring-standard origin/standard
#
# The Star Wars seed puts most systems in fictional OpDivs, so the EMPIRE OpDiv
# joins CMS in reading the ARS catalog; every other OpDiv reads NIST.
# DECODER_RING_ARS_OPDIVS overrides that.
#
# Ports (override with the variables): DR_ARS_PORT 3010, DR_NIST_PORT 3011,
# DEMO_UI_PORT 5180, and the Makefile's API_PORT / DB_PORT for the API. To keep an
# existing dev stack untouched, give the demo its own compose project and ports:
#   COMPOSE_PROJECT_NAME=ztmf-demo DB_PORT=54335 API_PORT=8095 make demo-up
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

ZTMF_UI_DIR=${ZTMF_UI_DIR:-../ztmf-ui}
DR_ARS_DIR=${DR_ARS_DIR:-../zt-decoder-ring}
DR_NIST_DIR=${DR_NIST_DIR:-../zt-decoder-ring-standard}
DR_ARS_PORT=${DR_ARS_PORT:-3010}
DR_NIST_PORT=${DR_NIST_PORT:-3011}
DEMO_UI_PORT=${DEMO_UI_PORT:-5180}
API_PORT=${API_PORT:-8080}
STATE=$ROOT/.demo
mkdir -p "$STATE"

die() { echo "❌ $*" >&2; exit 1; }

# Start a command in the background in its own process group, so `down` stops
# the servers it spawns too; its output goes to .demo/<name>.log.
start() {
  local name=$1; shift
  set -m
  "$@" > "$STATE/$name.log" 2>&1 &
  echo $! > "$STATE/$name.pid"
  set +m
}

stop() {
  local pidfile=$STATE/$1.pid
  [ -f "$pidfile" ] || return 0
  kill -TERM -- "-$(cat "$pidfile")" 2>/dev/null || true
  rm -f "$pidfile"
}

# Up once the URL answers with any HTTP status (the API answers 401 unsigned).
wait_for() {
  local name=$1 url=$2
  for _ in $(seq 1 90); do
    [ "$(curl -s -o /dev/null -w '%{http_code}' "$url")" != 000 ] &&
      { echo "  ✅ $name: $url"; return 0; }
    sleep 2
  done
  die "$name did not come up at $url; see .demo/$name.log"
}

decoder_ring() {
  local name=$1 dir=$2 port=$3
  [ -d "$dir/app/node_modules" ] && [ -f "$dir/app/.env" ] ||
    die "$dir is not set up: run 'make setup' in it once."
  echo "  ⏳ $name: migrating and seeding its database..."
  make -s -C "$dir" db-ready > "$STATE/$name-seed.log" 2>&1 ||
    die "$name seed failed; see .demo/$name-seed.log"
  start "$name" make -s -C "$dir" dev DEV_APP_PORT="$port"
}

up() {
  [ -d "$ZTMF_UI_DIR" ] || die "ztmf-ui not found at $ZTMF_UI_DIR"
  [ -d "$DR_ARS_DIR" ] || die "Decoder Ring not found at $DR_ARS_DIR"

  echo "1/3 Decoder Ring"
  decoder_ring decoder-ring-ars "$DR_ARS_DIR" "$DR_ARS_PORT"
  local nist_url="" nist_public=""
  if [ -d "$DR_NIST_DIR" ]; then
    decoder_ring decoder-ring-nist "$DR_NIST_DIR" "$DR_NIST_PORT"
    nist_url=http://host.docker.internal:$DR_NIST_PORT
    nist_public=http://localhost:$DR_NIST_PORT
  else
    echo "  ℹ️  No NIST checkout at $DR_NIST_DIR: non-CMS systems will show no controls."
  fi
  wait_for decoder-ring-ars "http://localhost:$DR_ARS_PORT/api/v1/ztmm-mappings"
  [ -n "$nist_url" ] && wait_for decoder-ring-nist "http://localhost:$DR_NIST_PORT/api/v1/ztmm-mappings"

  echo "2/3 ZTMF API (Star Wars seed)"
  make -s dev-setup \
    DECODER_RING_ARS_URL="http://host.docker.internal:$DR_ARS_PORT" \
    DECODER_RING_ARS_PUBLIC_URL="http://localhost:$DR_ARS_PORT" \
    DECODER_RING_NIST_URL="$nist_url" \
    DECODER_RING_NIST_PUBLIC_URL="$nist_public" \
    DECODER_RING_ARS_OPDIVS="${DECODER_RING_ARS_OPDIVS:-CMS,EMPIRE}" > "$STATE/api.log" 2>&1 ||
    die "API failed to start; see .demo/api.log"
  wait_for api "http://localhost:$API_PORT/api/v1/fismasystems"

  echo "3/3 ZTMF UI"
  # The UI reads its bearer token from public/config.js; write one only if missing.
  if [ ! -f "$ZTMF_UI_DIR/public/config.js" ]; then
    local email=Grand.Moff@DeathStar.Empire h p s
    h=$(printf '%s' '{"alg":"HS256"}' | openssl base64 -A | tr '+/' '-_' | tr -d '=')
    p=$(printf '{"email":"%s"}' "$email" | openssl base64 -A | tr '+/' '-_' | tr -d '=')
    s=$(printf '%s' "$h.$p" | openssl dgst -sha256 -hmac zeroTrust -binary | openssl base64 -A | tr '+/' '-_' | tr -d '=')
    echo "window.ZTMF_RUNTIME_CONFIG = { authToken: '$h.$p.$s' }" > "$ZTMF_UI_DIR/public/config.js"
  fi
  # Environment variables, so the checkout's .env.development.local is left alone.
  start ui bash -c "cd '$ZTMF_UI_DIR' && exec env VITE_CF_DOMAIN=http://localhost:$API_PORT \
    VITE_IDP_ENABLED=false VITE_DECODER_RING_LINKS_ENABLED=true \
    npx vite --port $DEMO_UI_PORT --strictPort"
  wait_for ui "http://localhost:$DEMO_UI_PORT/"

  echo
  echo "EMPIRE systems read ARS alongside CMS; the other OpDivs read NIST:"
  echo "  http://localhost:$DEMO_UI_PORT/#/questionnaire/system/1002   (EMPIRE → CMS ARS 5.2)"
  echo "  http://localhost:$DEMO_UI_PORT/#/questionnaire/system/1101   (IMPNAVY → NIST SP 800-53)"
  echo "  http://localhost:$DEMO_UI_PORT/#/systems/1002/pillar-scores"
  echo "Stop with: make demo-down"
}

down() {
  stop ui
  stop decoder-ring-nist
  stop decoder-ring-ars
  make -s dev-down > /dev/null 2>&1 || true
  echo "✅ Stopped. Decoder Ring's shared database keeps running (make -C $DR_ARS_DIR db-down stops it)."
}

status() {
  for name in decoder-ring-ars decoder-ring-nist ui; do
    if [ -f "$STATE/$name.pid" ] && kill -0 "$(cat "$STATE/$name.pid")" 2>/dev/null; then
      echo "  ✅ $name running"
    else
      echo "  ⬜ $name stopped"
    fi
  done
  [ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$API_PORT/api/v1/fismasystems")" != 000 ] &&
    echo "  ✅ api on :$API_PORT" || echo "  ⬜ api not answering on :$API_PORT"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  status) status ;;
  *) die "usage: $0 up|down|status" ;;
esac
