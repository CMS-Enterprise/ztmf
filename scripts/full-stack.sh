#!/usr/bin/env bash
# Runs ZTMF's API, ZTMF UI and Decoder Ring together for local development
# (CMS-Enterprise/zt-decoder-ring#748). The Makefile's full-stack-* targets call it;
# run it by hand only to debug it.
#
#   up      Start whatever is not running yet, wait for each app, print the URLs
#   down    Stop the UI and Decoder Ring dev servers this script started, then the API stack
#   status  Show what is running and whether each app answers
#
# The Makefile passes every setting below. ZTMF's API and database run in Docker
# (make dev-up). Decoder Ring and the UI run on the host as dev servers, each on
# the Node version its own .nvmrc names. Their PIDs, start signatures and logs go to
# tmp/full-stack/.
# Decoder Ring's database container keeps running after down, as it does after
# Decoder Ring's own make targets.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STATE="$ROOT/tmp/full-stack"

MAKE=${MAKE:-make}
API_PORT=${API_PORT:-8080}
UI_PORT=${UI_PORT:-5174}
UI_DIR=${UI_DIR:-$(dirname "$ROOT")/ztmf-ui}
DR_DIR=${DR_DIR:-$(dirname "$ROOT")/zt-decoder-ring}
DR_PORT=${DR_PORT:-3010}
WITH_DR=${WITH_DR:-yes}
CLONE=${CLONE:-no}
WAIT_SECONDS=${WAIT_SECONDS:-180}

log() { printf '%s\n' "$*"; }
fail() { printf '❌ %s\n' "$*" >&2; exit 1; }

dr_enabled() { [ "$WITH_DR" != "no" ]; }

# A sibling repository, cloned when CLONE=yes, otherwise named with the command to clone it.
ensure_repo() {
	local name=$1 dir=$2
	[ -d "$dir/.git" ] || [ -f "$dir/.git" ] && return 0
	if [ "$CLONE" = "yes" ]; then
		log "📥 Cloning $name into $dir..."
		git clone "https://github.com/CMS-Enterprise/$name.git" "$dir"
		return 0
	fi
	fail "$name not found at $dir. Clone it there, or run with CLONE=yes:
   git clone https://github.com/CMS-Enterprise/$name.git $dir
   (or point ${3} at an existing checkout)"
}

# Run a command in a repository under the Node version its .nvmrc names. With nvm, that
# version is selected (and must be installed); without it, a mismatch only warns.
run_node() {
	local dir=$1; shift
	(
		cd "$dir"
		local want=""
		[ -f .nvmrc ] && want=$(tr -d '[:space:]v' < .nvmrc)
		local nvm_sh="${NVM_DIR:-$HOME/.nvm}/nvm.sh"
		if [ -n "$want" ] && [ -s "$nvm_sh" ]; then
			set +u
			# shellcheck disable=SC1090
			. "$nvm_sh" --no-use
			nvm use --silent "$want" >/dev/null 2>&1 \
				|| { echo "❌ Node $want is not installed for $(basename "$dir"). Run: nvm install $want" >&2; exit 1; }
			set -u
		elif [ -n "$want" ]; then
			local have
			have=$({ node -v 2>/dev/null || true; } | sed 's/^v//; s/\..*//')
			[ "$have" = "${want%%.*}" ] \
				|| echo "⚠️  $(basename "$dir") wants Node $want but node is ${have:-missing}; install nvm or switch Node" >&2
		fi
		exec "$@"
	)
}

pid_alive() { [ -n "${1:-}" ] && kill -0 "$1" 2>/dev/null; }

# A process's start time and command line. A PID saved before a reboot can come back
# as some other process; its signature then differs from the one saved at start.
proc_sig() { ps -o lstart=,command= -p "$1" 2>/dev/null || true; }

# The PID of a server this script started, or nothing. A PID file left behind by a
# reboot or a crash, or one whose PID now belongs to another process, is removed.
read_pid() {
	local name=$1 pid
	[ -f "$STATE/$name.pid" ] || return 0
	pid=$(cat "$STATE/$name.pid")
	if pid_alive "$pid" && [ -f "$STATE/$name.sig" ] && [ "$(proc_sig "$pid")" = "$(cat "$STATE/$name.sig")" ]; then
		echo "$pid"
	else
		rm -f "$STATE/$name.pid" "$STATE/$name.sig"
	fi
}

# The process holding a TCP port, as "name (pid N)", or nothing. lsof exits 1 when
# nothing listens, which pipefail would otherwise turn into a failed assignment.
port_holder() {
	{ lsof -nP -iTCP:"$1" -sTCP:LISTEN 2>/dev/null || true; } | awk 'NR==2 {print $1 " (pid " $2 ")"}'
}

# Start a long-running command in the background with its output in tmp/full-stack/<name>.log.
# Skips a server this script already started, and refuses a port something else holds.
start_bg() {
	local name=$1 port=$2; shift 2
	local pid
	pid=$(read_pid "$name")
	if pid_alive "$pid"; then
		log "✅ $name already running (pid $pid)"
		return 0
	fi
	local holder
	holder=$(port_holder "$port")
	[ -z "$holder" ] || fail "Port $port is already in use by $holder. Stop it, or run make full-stack-down if this script started it."
	mkdir -p "$STATE"
	# A new process group, so down can stop the server and every child it spawned.
	set -m
	"$@" > "$STATE/$name.log" 2>&1 < /dev/null &
	pid=$!
	set +m
	echo "$pid" > "$STATE/$name.pid"
	proc_sig "$pid" > "$STATE/$name.sig"
	log "🚀 $name started (pid $pid, log tmp/full-stack/$name.log)"
}

stop_bg() {
	local name=$1 pid
	pid=$(read_pid "$name")
	if pid_alive "$pid"; then
		kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null || true
		for _ in 1 2 3 4 5 6 7 8 9 10; do pid_alive "$pid" || break; sleep 0.5; done
		pid_alive "$pid" && { kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null || true; }
		log "🛑 $name stopped"
	fi
	rm -f "$STATE/$name.pid" "$STATE/$name.sig"
}

http_code() { curl -s -o /dev/null -m 5 -w '%{http_code}' "$1" 2>/dev/null || true; }

# Wait until a URL answers with a status that is not a connection failure or 5xx. Stops
# early, with the end of the log, when the background server it waits on has exited.
wait_http() {
	local name=$1 url=$2 pidname=${3:-} code
	local deadline=$((SECONDS + WAIT_SECONDS))
	printf '⏳ Waiting for %s at %s' "$name" "$url"
	while [ $SECONDS -lt $deadline ]; do
		code=$(http_code "$url")
		case "$code" in
			2??|3??|4??) printf ' ✅\n'; return 0 ;;
		esac
		if [ -n "$pidname" ] && ! pid_alive "$(read_pid "$pidname")"; then
			printf ' ❌\n'
			tail -n 30 "$STATE/$pidname.log" >&2 || true
			fail "$name exited; full log in tmp/full-stack/$pidname.log"
		fi
		printf '.'
		sleep 2
	done
	printf ' ❌\n'
	fail "$name did not answer within ${WAIT_SECONDS}s${pidname:+; see tmp/full-stack/$pidname.log}"
}

check_docker() {
	command -v docker >/dev/null 2>&1 || fail "docker not found. Install Docker Desktop (or another Docker engine) first."
	docker info >/dev/null 2>&1 || fail "Docker is not running. Start it and try again."
}

up() {
	check_docker
	ensure_repo ztmf-ui "$UI_DIR" UI_DIR
	dr_enabled && ensure_repo zt-decoder-ring "$DR_DIR" DR_DIR

	local step=1 steps=3
	dr_enabled && steps=4

	if dr_enabled; then
		log ""
		log "$step/$steps Decoder Ring ($DR_DIR)"
		if pid_alive "$(read_pid decoder-ring)"; then
			log "✅ decoder-ring already running (pid $(read_pid decoder-ring))"
		else
			# First run: dependencies, app/.env, database. Later runs: migrate and seed only.
			if [ ! -f "$DR_DIR/app/.env" ] || [ ! -d "$DR_DIR/app/node_modules" ]; then
				run_node "$DR_DIR" "$MAKE" -C "$DR_DIR" setup
			else
				run_node "$DR_DIR" "$MAKE" -C "$DR_DIR" db-ready
			fi
			start_bg decoder-ring "$DR_PORT" run_node "$DR_DIR" "$MAKE" -C "$DR_DIR" dev DEV_APP_PORT="$DR_PORT"
		fi
		step=$((step + 1))
	fi

	log ""
	log "$step/$steps ZTMF API and database (Docker)"
	"$MAKE" -C "$ROOT" --no-print-directory dev-up
	step=$((step + 1))

	log ""
	log "$step/$steps ZTMF UI sign-in token"
	"$MAKE" -C "$ROOT" --no-print-directory frontend-env UI_DIR="$UI_DIR"
	step=$((step + 1))

	log ""
	log "$step/$steps ZTMF UI ($UI_DIR)"
	if ! pid_alive "$(read_pid ztmf-ui)"; then
		[ -d "$UI_DIR/node_modules" ] || run_node "$UI_DIR" yarn install
		rm -rf "$UI_DIR/node_modules/.vite"
	fi
	start_bg ztmf-ui "$UI_PORT" run_node "$UI_DIR" yarn dev

	log ""
	wait_http "ZTMF API" "http://localhost:$API_PORT/"
	wait_http "ZTMF UI" "http://localhost:$UI_PORT/" ztmf-ui
	if dr_enabled; then
		wait_http "Decoder Ring" "http://localhost:$DR_PORT/api/health" decoder-ring
		check_mappings
	fi
	summary
}

# ZTMF reads one Decoder Ring route. A checkout without it starts fine but shows no controls.
check_mappings() {
	local code
	code=$(http_code "http://localhost:$DR_PORT/api/v1/ztmm-mappings")
	case "$code" in
		200) log "✅ Decoder Ring serves /api/v1/ztmm-mappings, so ZTMF shows controls" ;;
		404) log "⚠️  Decoder Ring at $DR_DIR has no /api/v1/ztmm-mappings route (zt-decoder-ring#740)."
		     log "   ZTMF runs, but hides the controls. Check out a branch that has the route." ;;
		*)   log "⚠️  /api/v1/ztmm-mappings answered $code; ZTMF may hide the controls. See tmp/full-stack/decoder-ring.log" ;;
	esac
}

summary() {
	log ""
	log "✅ Full stack running"
	log ""
	log "  ZTMF UI:       http://localhost:$UI_PORT"
	log "  ZTMF API:      http://localhost:$API_PORT"
	dr_enabled && log "  Decoder Ring:  http://localhost:$DR_PORT"
	log ""
	log "Signed in as Grand Moff Tarkin (ADMIN). Another user: make frontend-env EMAIL=Admiral.Piett@executor.empire"
	log "Logs: tmp/full-stack/*.log, and make dev-logs for the API"
	log "Stop: make full-stack-down"
}

down() {
	stop_bg ztmf-ui
	stop_bg decoder-ring
	"$MAKE" -C "$ROOT" --no-print-directory dev-down
	if dr_enabled; then
		log "✅ Full stack stopped. Decoder Ring's database keeps running; stop it with make -C $DR_DIR db-down"
	else
		log "✅ Full stack stopped"
	fi
}

status() {
	local name pid
	for name in ztmf-ui decoder-ring; do
		pid=$(read_pid "$name")
		if pid_alive "$pid"; then log "$name: running (pid $pid)"; else log "$name: not started by this script"; fi
	done
	log "ZTMF API      http://localhost:$API_PORT/ → $(http_code "http://localhost:$API_PORT/")"
	log "ZTMF UI       http://localhost:$UI_PORT/ → $(http_code "http://localhost:$UI_PORT/")"
	if dr_enabled; then
		log "Decoder Ring  http://localhost:$DR_PORT/api/health → $(http_code "http://localhost:$DR_PORT/api/health")"
		log "  mappings    /api/v1/ztmm-mappings → $(http_code "http://localhost:$DR_PORT/api/v1/ztmm-mappings")"
	fi
}

case "${1:-}" in
	up) up ;;
	down) down ;;
	status) status ;;
	*) fail "usage: $0 up|down|status" ;;
esac
