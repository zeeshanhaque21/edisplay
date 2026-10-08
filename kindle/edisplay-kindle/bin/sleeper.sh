#!/bin/sh
# Deep-sleep manager for the dashboard. Started by launch.sh when the config has
# sleep_after_seconds.
#
# Two states:
#   awake  Wi-Fi on, the dashboard shows seconds and fetches by itself.
#   quiet  after sleep_after_seconds without a touch. The dashboard is redrawn with
#          minutes only (data/quiet), Wi-Fi goes off and the Scribe suspends to RAM;
#          the e-ink image stays on screen without power.
#
# While quiet it wakes
#   - once a minute, on the minute boundary of a RUNNING timer (data/timer-deadline),
#     to redraw the minutes with Wi-Fi still off; every full_refresh_every-th of these
#     updates also flashes the whole panel to clear ghosting;
#   - every wake_every_seconds, and just after wake_at, to fetch fresh state over
#     Wi-Fi (a "sync" wake; it then stays awake for 60 s, e.g. for the check-in);
#   - on the power button (touch cannot wake this device).
# A button wake, a touch during a minute wake, or charging returns to awake.
#
# Config keys (config.dashboard.ini):
#   sleep_after_seconds=60      idle time before going quiet (required to enable)
#   wake_every_seconds=900      sync interval while quiet
#   wake_at=20:00               also sync just after this local time (check-in)
#   timezone=PST8PDT,M3.2.0,M11.1.0   POSIX TZ used for wake_at
#   full_refresh_every=10       flash the panel on every Nth minute update
#
# It never goes quiet while the data/stay-awake file exists or the battery is charging.
#
# Low power mode (Level 3): bin/lowpower.sh starts this with SLEEPER_LOWPOWER=1 after it
# has stopped the Kindle UI. Differences: sleeping is on even without sleep_after_seconds
# (60 s), the sync interval is lowpower_sync_seconds (default 1800), Tailscale and the dev
# SSH server are off while quiet and Tailscale is back only for a sync, SSH comes back only
# for SSH_WINDOW seconds after a power-button wake, and the Kindle UI is restored when the
# battery falls to 5% or below.
# Everything below can be overridden through SLEEPER_* variables for tests.
ROOT=${SLEEPER_ROOT:-$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)}
DATA=$ROOT/data
CONF=$ROOT/config.dashboard.ini
PWR_STATE=${SLEEPER_PWR_STATE:-/sys/power/state}
RTC=${SLEEPER_RTC:-/sys/class/rtc/rtc0}
BAT=${SLEEPER_BAT:-/sys/class/power_supply/bd71827_bat}
TOUCH_DEV=${SLEEPER_TOUCH_DEV:-/dev/input/event3}
KEY_DEV=${SLEEPER_KEY_DEV:-/dev/input/event0}
PIDFILE=${SLEEPER_PIDFILE:-/tmp/edisplay-sleeper.pid}
FBINK=${SLEEPER_FBINK:-/mnt/us/koreader/fbink}
TICK=${SLEEPER_TICK:-5}
NET_WAIT=${SLEEPER_NET_WAIT:-25}
WIFI_OFF_WAIT=${SLEEPER_WIFI_OFF_WAIT:-4}
REDRAW_WAIT=${SLEEPER_REDRAW_WAIT:-15}
SYNC_WAIT=${SLEEPER_SYNC_WAIT:-40}
SETTLE=${SLEEPER_SETTLE:-2}
MINUTE_MIN=${SLEEPER_MINUTE_MIN:-15}
LOG=$DATA/sleeper.log
QUIET=$DATA/quiet
REDRAW=$DATA/redraw
DONE=$DATA/redraw-done

cfg() { sed -n "s/^$1=//p" "$CONF" 2>/dev/null | tail -1; }
log() {
  [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 100000 ] && : > "$LOG"
  echo "$(date '+%m-%d %H:%M:%S') $*" >> "$LOG"
}
lipc() { lipc-set-prop -i "$@" >/dev/null 2>&1; }
num() { n=${1#0}; echo "${n:-0}"; }
nap() { usleep 300000 2>/dev/null || sleep 0.3 2>/dev/null || sleep 1; }

LOWPOWER=${SLEEPER_LOWPOWER:-0}
SLEEP_AFTER=$(cfg sleep_after_seconds)
[ -n "$SLEEP_AFTER" ] || { [ "$LOWPOWER" = 1 ] && SLEEP_AFTER=60; }
[ -n "$SLEEP_AFTER" ] && [ "$SLEEP_AFTER" -ge 5 ] 2>/dev/null || exit 0
WAKE_EVERY=$(cfg wake_every_seconds); [ -n "$WAKE_EVERY" ] || WAKE_EVERY=900
[ "$WAKE_EVERY" -ge 60 ] 2>/dev/null || WAKE_EVERY=900
if [ "$LOWPOWER" = 1 ]; then
  WAKE_EVERY=$(cfg lowpower_sync_seconds)
  [ "$WAKE_EVERY" -ge 60 ] 2>/dev/null || WAKE_EVERY=1800
  [ -n "${SLEEPER_NET_WAIT:-}" ] || NET_WAIT=60   # Tailscale has to start from nothing
fi
WAKE_AT=$(cfg wake_at)
TZSPEC=$(cfg timezone); [ -n "$TZSPEC" ] || TZSPEC="PST8PDT,M3.2.0,M11.1.0"
FULL_EVERY=$(cfg full_refresh_every); [ -n "$FULL_EVERY" ] || FULL_EVERY=10
[ "$FULL_EVERY" -ge 1 ] 2>/dev/null || FULL_EVERY=10
ALARM_HOLD=${SLEEPER_ALARM_HOLD:-60}
LP_TAILSCALE=${SLEEPER_TAILSCALE:-"sh $ROOT/bin/tailscale.sh"}
LP_SSH_UP=${SLEEPER_SSH_UP:-"sh /mnt/us/tailscale/ssh-up.sh"}
LP_RESTORE=${SLEEPER_RESTORE:-"sh $ROOT/bin/lowpower.sh restore"}
SSH_WINDOW=${SLEEPER_SSH_WINDOW:-600}
LP_MIN_BATTERY=${SLEEPER_MIN_BATTERY:-5}

mkdir -p "$DATA"
# One instance only.
if [ -f "$PIDFILE" ] && [ -d "/proc/$(cat "$PIDFILE")" ] && grep -q sleeper "/proc/$(cat "$PIDFILE")/cmdline" 2>/dev/null; then
  exit 0
fi
echo $$ > "$PIDFILE"

# Every touch event stamps data/last-touch with the current time.
( while dd if="$TOUCH_DEV" of=/dev/null bs=16 count=1 2>/dev/null; do date +%s > "$DATA/last-touch"; done ) &
WATCHER=$!
cleanup() { kill $WATCHER 2>/dev/null; rm -f "$PIDFILE" "$QUIET"; }
trap cleanup EXIT
trap 'exit 0' INT TERM

secs_to_wake_at() {
  [ -n "$WAKE_AT" ] || { echo 999999; return; }
  h=$(num "${WAKE_AT%%:*}"); m=$(num "${WAKE_AT##*:}")
  nh=$(num "$(TZ="$TZSPEC" date +%H)"); nm=$(num "$(TZ="$TZSPEC" date +%M)"); ns=$(num "$(TZ="$TZSPEC" date +%S)")
  d=$(( (h * 3600 + m * 60 + 15) - (nh * 3600 + nm * 60 + ns) ))
  [ "$d" -le 20 ] && d=$((d + 86400))
  echo "$d"
}

charging() { [ "$(cat "$BAT/status" 2>/dev/null)" = "Charging" ]; }

# Low power mode only: Tailscale and the dev SSH server are off unless needed.
ssh_down() { for p in $(pidof scribe-sshd); do kill "$p" 2>/dev/null; done; }
net_down() { ssh_down; $LP_TAILSCALE down; }

# Low power mode only: give the Kindle UI back when the battery is nearly flat.
battery_flat() {
  [ "$LOWPOWER" = 1 ] || return 1
  c=$(cat "$BAT/capacity" 2>/dev/null)
  case "$c" in ''|*[!0-9]*) return 1 ;; esac
  [ "$c" -le "$LP_MIN_BATTERY" ] && ! charging
}
give_up_battery() {
  log "battery at $(cat "$BAT/capacity")%: restoring the Kindle UI"
  setsid $LP_RESTORE battery </dev/null >/dev/null 2>&1 &
  exit 0
}

# The deadline of a running timer (epoch), published by the dashboard; 0 or absent otherwise.
timer_deadline() {
  d=$(cat "$DATA/timer-deadline" 2>/dev/null)
  case "$d" in ''|0|*[!0-9]*) return 1 ;; esac
  echo "$d"
}

wait_network() {
  proxy=$(cfg proxy); base=$(cfg base_url); base=${base%/api}
  i=0
  while [ "$i" -lt "$NET_WAIT" ]; do
    if [ -n "$base" ]; then
      if [ -n "$proxy" ]; then curl -s -m 3 --proxy "$proxy" -o /dev/null "$base/healthz" 2>/dev/null && return 0
      else curl -s -m 3 -o /dev/null "$base/healthz" 2>/dev/null && return 0; fi
    fi
    i=$((i + 1)); sleep 1
  done
  return 1
}

# Ask the dashboard to redraw ("redraw") or to fetch and redraw ("sync"), and wait for
# it to say the screen is current, so the Scribe never suspends mid-update.
request_redraw() {
  wait=$REDRAW_WAIT; [ "$1" = sync ] && wait=$SYNC_WAIT
  rm -f "$DONE"; echo "$1" > "$REDRAW"
  end=$(( $(date +%s) + wait ))
  while [ ! -e "$DONE" ] && [ "$(date +%s)" -lt "$end" ]; do nap; done
  if [ -e "$DONE" ]; then sleep "$SETTLE"; return 0; fi
  rm -f "$REDRAW"
  log "dashboard did not answer the $1 request within ${wait}s"
  return 1
}

full_refresh() {
  if [ -x "$FBINK" ]; then "$FBINK" -q -s -f -W GC16 >/dev/null 2>&1; sleep "$SETTLE"
  else log "no fbink at $FBINK; skipping the full refresh"; fi
}

wifi_off() { lipc com.lab126.cmd wirelessEnable 0; sleep "$WIFI_OFF_WAIT"; }   # the Wi-Fi driver holds a wake lock until it is down

# Back to awake: minutes become seconds, Wi-Fi returns and fresh state is fetched.
# $1 = seconds to stay awake afterwards.
leave_quiet() {
  hold=$1
  rm -f "$QUIET"
  request_redraw redraw   # right away, from what the dashboard already knows
  lipc com.lab126.cmd wirelessEnable 1
  [ "$LOWPOWER" = 1 ] && $LP_TAILSCALE up
  if wait_network; then NET_OK=1; else NET_OK=0; log "network not ready after ${NET_WAIT}s"; fi
  if [ "$LOWPOWER" = 1 ] && [ "$CAUSE" = button ]; then
    log "power button: SSH open for ${SSH_WINDOW}s"
    sh -c "$LP_SSH_UP" </dev/null >/dev/null 2>&1 &
    [ "$SSH_WINDOW" -gt "$hold" ] && hold=$SSH_WINDOW
  fi
  request_redraw sync
  AWAKE_UNTIL=$(( $(date +%s) + hold ))
}

# One suspend: returns 0 when the Scribe slept and woke. Sets CAUSE to button, alarm or other.
suspend_for() {
  alarm_in=$1
  rm -f "$DATA/key.bin"
  dd if="$KEY_DEV" of="$DATA/key.bin" bs=16 count=4 2>/dev/null & KP=$!
  t0=$(date +%s)
  echo 0 > "$RTC/wakealarm"
  echo $(( $(cat "$RTC/since_epoch") + alarm_in )) > "$RTC/wakealarm"
  sync
  echo mem > "$PWR_STATE"; rc=$?
  t1=$(date +%s)
  kill $KP 2>/dev/null
  [ "$rc" -eq 0 ] || { log "suspend refused (rc=$rc)"; return 1; }
  keybytes=0; [ -f "$DATA/key.bin" ] && keybytes=$(wc -c < "$DATA/key.bin")
  if [ "$keybytes" -gt 0 ]; then CAUSE=button
  elif [ $((t1 - t0)) -ge $((alarm_in - 10)) ]; then CAUSE=alarm
  else CAUSE=other; fi
  log "woke: $CAUSE after $((t1 - t0))s (alarm was ${alarm_in}s)"
  return 0
}

# Quiet until something needs the Scribe awake again; sets AWAKE_UNTIL.
quiet_until_awake() {
  now=$(date +%s)
  if [ "$NET_OK" = 1 ]; then LAST_SYNC=$now; else LAST_SYNC=$((now - WAKE_EVERY + 120)); fi
  CAUSE=
  date +%s > "$QUIET"
  request_redraw redraw
  [ "$LOWPOWER" = 1 ] && net_down
  wifi_off
  while :; do
    now=$(date +%s)
    sync_at=$((LAST_SYNC + WAKE_EVERY))
    w=$(secs_to_wake_at); [ $((now + w)) -lt "$sync_at" ] && sync_at=$((now + w))
    alarm_at=$sync_at
    if dl=$(timer_deadline); then
      m=$(( ((dl - now) % 60 + 60) % 60 + 1 ))   # the next minute boundary of the timer, plus a second
      [ "$m" -lt "$MINUTE_MIN" ] && m=$((m + 60))
      [ $((now + m)) -lt "$alarm_at" ] && alarm_at=$((now + m))
    fi
    alarm_in=$((alarm_at - now)); [ "$alarm_in" -lt "$MINUTE_MIN" ] && alarm_in=$MINUTE_MIN
    if ! suspend_for "$alarm_in"; then leave_quiet 30; return; fi
    now=$(date +%s)
    battery_flat && give_up_battery
    case "$CAUSE" in
      button|other) leave_quiet "$SLEEP_AFTER"; return ;;
    esac
    if [ "$now" -ge $((sync_at - 10)) ]; then leave_quiet "$ALARM_HOLD"; return; fi
    # A minute wake: Wi-Fi stays off; only the minutes are redrawn.
    MINUTE_WAKES=$((MINUTE_WAKES + 1))
    request_redraw redraw
    [ $((MINUTE_WAKES % FULL_EVERY)) -eq 0 ] && full_refresh
    lt=$(cat "$DATA/last-touch" 2>/dev/null)
    if { [ -n "$lt" ] && [ "$lt" -ge $((now - 1)) ]; } || charging; then leave_quiet "$SLEEP_AFTER"; return; fi
  done
}

NET_OK=1; LAST_SYNC=$(date +%s); MINUTE_WAKES=0
AWAKE_UNTIL=$(( $(date +%s) + SLEEP_AFTER ))
rm -f "$QUIET"
CAUSE=
log "sleeper started: sleep_after=$SLEEP_AFTER sync_every=$WAKE_EVERY wake_at=${WAKE_AT:-none} full_refresh_every=$FULL_EVERY lowpower=$LOWPOWER"
while :; do
  sleep "$TICK"
  [ -n "$(pidof edisplay-kindle)" ] || { log "dashboard not running; sleeper exits"; exit 0; }
  battery_flat && give_up_battery
  now=$(date +%s)
  hold_until=$((now + SLEEP_AFTER))
  [ -e "$DATA/stay-awake" ] && AWAKE_UNTIL=$hold_until
  charging && AWAKE_UNTIL=$hold_until
  lt=$(cat "$DATA/last-touch" 2>/dev/null); [ -n "$lt" ] && [ $((lt + SLEEP_AFTER)) -gt "$AWAKE_UNTIL" ] && AWAKE_UNTIL=$((lt + SLEEP_AFTER))
  [ "$now" -lt "$AWAKE_UNTIL" ] && continue
  quiet_until_awake
done
