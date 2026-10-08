#!/bin/sh
# Low power mode (Level 3). The dashboard takes over the Scribe: the Kindle UI and the
# background services are stopped (the way KOReader does), the dashboard runs under a
# supervisor, and bin/sleeper.sh (SLEEPER_LOWPOWER=1) keeps the Scribe suspended between
# touches. "Exit to Kindle" in the dashboard gives the Kindle UI back.
#
#   lowpower.sh start            enter low power mode (returns at once; the supervisor is detached)
#   lowpower.sh restore [why]    leave it: stop the dashboard and bring the Kindle UI back
#   lowpower.sh status           "active" or "inactive"
#
# Safety:
#   - Nothing here survives a reboot. The state lives in /tmp and no boot script is touched,
#     so a restart (hold the power button for 7 s) always ends in the normal Kindle UI.
#   - The dashboard is restarted up to 3 times if it crashes; after that the Kindle UI is restored.
#   - The sleeper restores the Kindle UI at 5% battery (not charging).
#   - start refuses below 10% battery.
#   - Only services that were running are stopped, and only those are started again.
# Everything below can be overridden through LOWPOWER_* variables for tests.
ROOT=${LOWPOWER_ROOT:-$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)}
DATA=$ROOT/data
RUN=${LOWPOWER_RUN:-/tmp/edisplay-lowpower}
PIDFILE=$RUN/supervisor.pid
STOPPED=$RUN/stopped
APP=${LOWPOWER_APP:-$ROOT/bin/edisplay-kindle}
SLEEPER=${LOWPOWER_SLEEPER:-$ROOT/bin/sleeper.sh}
TAILSCALE=${LOWPOWER_TAILSCALE:-$ROOT/bin/tailscale.sh}
BAT=${LOWPOWER_BAT:-/sys/class/power_supply/bd71827_bat}
SLEEPER_PID=${LOWPOWER_SLEEPER_PID:-/tmp/edisplay-sleeper.pid}
SERVICES=${LOWPOWER_SERVICES:-"stored webreader kfxreader kfxview todo tmd rcm archive scanner otav3 otaupd"}
SSH_UP=${LOWPOWER_SSH_UP:-/mnt/us/tailscale/ssh-up.sh}   # developer SSH server; only touched if it was running
MIN_START=${LOWPOWER_MIN_START:-10}
MAX_RESTARTS=${LOWPOWER_MAX_RESTARTS:-3}
RESTART_PAUSE=${LOWPOWER_RESTART_PAUSE:-2}
LOG=$DATA/lowpower.log

log() {
  mkdir -p "$DATA"
  [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 100000 ] && : > "$LOG"
  echo "$(date '+%m-%d %H:%M:%S') $*" >> "$LOG"
}
lipc() { lipc-set-prop -i "$@" >/dev/null 2>&1; }
# Is pid $1 a live process whose command line mentions $2? (Without /proc, which is only
# the case on a development machine, just check that the pid is alive.)
is_proc() {
  [ -n "$1" ] || return 1
  if [ -d /proc ]; then [ -d "/proc/$1" ] && grep -q "$2" "/proc/$1/cmdline" 2>/dev/null
  else kill -0 "$1" 2>/dev/null; fi
}
alive() { [ -f "$PIDFILE" ] && is_proc "$(cat "$PIDFILE")" lowpower; }
charging() { [ "$(cat "$BAT/status" 2>/dev/null)" = "Charging" ]; }

# Anything but "stop/waiting" counts as running (including a status command that is missing).
svc_running() {
  out=$(status "$1" 2>&1) || out=$(initctl status "$1" 2>&1) || return 0
  case "$out" in *stop/waiting*) return 1 ;; esac
  return 0
}

stop_ui() {
  : > "$STOPPED"
  [ -n "$(pidof scribe-sshd)" ] && : > "$RUN/ssh-was-up"
  for s in lab126_gui $SERVICES; do
    if svc_running "$s"; then echo "$s" >> "$STOPPED"; stop "$s" >/dev/null 2>&1; fi
  done
  lipc com.lab126.powerd preventScreenSaver 1
}

# Idempotent: the list of stopped services is claimed with one atomic rename, so the
# supervisor and a restore from somewhere else cannot both start them.
restore_ui() {
  [ -f "$STOPPED" ] || return 0
  mv "$STOPPED" "$STOPPED.restoring" 2>/dev/null || return 0
  lipc com.lab126.powerd preventScreenSaver 0
  lipc com.lab126.cmd wirelessEnable 1
  sh "$TAILSCALE" up
  # Low power mode stops the developer SSH server between syncs; bring it back if it was running.
  if [ -f "$RUN/ssh-was-up" ]; then
    rm -f "$RUN/ssh-was-up"
    [ -f "$SSH_UP" ] && { sh "$SSH_UP" </dev/null >/dev/null 2>&1 & }
  fi
  # The other services first, the UI last (the reverse of how they were stopped).
  for s in $(sed '1!G;h;$!d' "$STOPPED.restoring"); do
    [ "$s" = lab126_gui ] && continue
    start "$s" >/dev/null 2>&1
  done
  grep -qx lab126_gui "$STOPPED.restoring" && start lab126_gui >/dev/null 2>&1
  rm -f "$STOPPED.restoring"
  log "Kindle UI restored"
}

stop_by_name() {   # $1 = process name
  for p in $(pidof "$1"); do kill -TERM "$p" 2>/dev/null; done
}

kill_sleeper() {
  sp=$(cat "$SLEEPER_PID" 2>/dev/null)
  is_proc "$sp" sleeper && kill "$sp" 2>/dev/null
  rm -f "$SLEEPER_PID"
}

case "$1" in
  start)
    if alive; then echo "already in low power mode"; exit 0; fi
    mkdir -p "$DATA" "$RUN"
    cap=$(cat "$BAT/capacity" 2>/dev/null)
    case "$cap" in ''|*[!0-9]*) cap=100 ;; esac
    if [ "$cap" -le "$MIN_START" ] && ! charging; then
      log "not starting: battery at ${cap}% (needs more than ${MIN_START}%)"
      echo "battery too low for low power mode (${cap}%)"; exit 1
    fi
    if [ ! -x "$APP" ] || [ ! -f "$ROOT/config.dashboard.ini" ]; then
      log "not starting: dashboard binary or config.dashboard.ini missing"
      echo "dashboard is not installed"; exit 1
    fi
    log "entering low power mode (battery ${cap}%)"
    setsid sh "$0" supervise </dev/null >/dev/null 2>&1 &
    ;;

  supervise)
    mkdir -p "$RUN"
    echo $$ > "$PIDFILE"
    stop_ui
    sh "$TAILSCALE" up
    crashes=0
    while :; do
      # One sleeper at a time (it keeps its own pid file); it exits when the dashboard does.
      SLEEPER_LOWPOWER=1 setsid sh "$SLEEPER" </dev/null >/dev/null 2>&1 &
      EDISPLAY_LOWPOWER=1 DISPLAY=:0 "$APP" --dashboard >>"$DATA/app.log" 2>&1 </dev/null
      rc=$?
      if [ "$rc" -eq 0 ]; then log "dashboard exited normally"; break; fi
      crashes=$((crashes + 1))
      log "dashboard died (status $rc), crash $crashes of $MAX_RESTARTS allowed"
      if [ "$crashes" -gt "$MAX_RESTARTS" ]; then log "giving up"; break; fi
      sleep "$RESTART_PAUSE"
    done
    kill_sleeper
    rm -f "$DATA/quiet" "$DATA/redraw" "$DATA/redraw-done" "$PIDFILE"
    restore_ui
    ;;

  restore)
    log "restore requested${2:+ ($2)}"
    if alive; then
      sp=$(cat "$PIDFILE")
      kill -TERM "$sp" 2>/dev/null; kill -KILL "$sp" 2>/dev/null   # the supervisor must not restart the dashboard
    fi
    stop_by_name edisplay-kindle
    sleep 1
    for p in $(pidof edisplay-kindle); do kill -KILL "$p" 2>/dev/null; done
    kill_sleeper
    rm -f "$DATA/quiet" "$DATA/redraw" "$DATA/redraw-done" "$PIDFILE"
    restore_ui
    ;;

  status)
    if alive; then echo active; else echo inactive; fi
    ;;

  *)
    echo "usage: lowpower.sh start | restore [reason] | status" >&2; exit 2 ;;
esac
exit 0
