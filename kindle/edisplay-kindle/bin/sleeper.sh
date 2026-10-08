#!/bin/sh
# Deep-sleep manager for the dashboard. Started by launch.sh when the config has
# sleep_after_seconds. After that long without a touch it turns Wi-Fi off, sets a
# wake alarm and suspends the Scribe to RAM; the e-ink image stays on screen.
# It wakes on the power button or on the alarm, brings the network back and
# relaunches the dashboard so it fetches fresh state.
#
# Config keys (config.dashboard.ini):
#   sleep_after_seconds=60      idle time before sleeping (required to enable)
#   wake_every_seconds=900      periodic refresh wake
#   wake_at=20:00               also wake just after this local time (check-in)
#   timezone=PST8PDT,M3.2.0,M11.1.0   POSIX TZ used for wake_at
#
# It never sleeps while: the data/stay-awake file exists, a focus timer is
# running (data/timer-deadline), or the battery is charging.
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
TICK=${SLEEPER_TICK:-5}
NET_WAIT=${SLEEPER_NET_WAIT:-25}
WIFI_OFF_WAIT=${SLEEPER_WIFI_OFF_WAIT:-4}
LAUNCH=${SLEEPER_LAUNCH:-"sh $ROOT/bin/launch.sh --dashboard"}
LOG=$DATA/sleeper.log

cfg() { sed -n "s/^$1=//p" "$CONF" 2>/dev/null | tail -1; }
log() {
  [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 100000 ] && : > "$LOG"
  echo "$(date '+%m-%d %H:%M:%S') $*" >> "$LOG"
}
lipc() { lipc-set-prop -i "$@" >/dev/null 2>&1; }
num() { n=${1#0}; echo "${n:-0}"; }

SLEEP_AFTER=$(cfg sleep_after_seconds)
[ -n "$SLEEP_AFTER" ] && [ "$SLEEP_AFTER" -ge 5 ] 2>/dev/null || exit 0
WAKE_EVERY=$(cfg wake_every_seconds); [ -n "$WAKE_EVERY" ] || WAKE_EVERY=900
[ "$WAKE_EVERY" -ge 60 ] 2>/dev/null || WAKE_EVERY=900
WAKE_AT=$(cfg wake_at)
TZSPEC=$(cfg timezone); [ -n "$TZSPEC" ] || TZSPEC="PST8PDT,M3.2.0,M11.1.0"
ALARM_HOLD=${SLEEPER_ALARM_HOLD:-60}

mkdir -p "$DATA"
# One instance only.
if [ -f "$PIDFILE" ] && [ -d "/proc/$(cat "$PIDFILE")" ] && grep -q sleeper "/proc/$(cat "$PIDFILE")/cmdline" 2>/dev/null; then
  exit 0
fi
echo $$ > "$PIDFILE"

# Every touch event stamps data/last-touch with the current time.
( while dd if="$TOUCH_DEV" of=/dev/null bs=16 count=1 2>/dev/null; do date +%s > "$DATA/last-touch"; done ) &
WATCHER=$!
cleanup() { kill $WATCHER 2>/dev/null; rm -f "$PIDFILE"; }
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

relaunch() {
  for p in $(pidof edisplay-kindle); do kill -TERM "$p" 2>/dev/null; done
  sleep 1
  DISPLAY=:0 sh -c "$LAUNCH"
}

suspend_cycle() {
  alarm_in=$WAKE_EVERY
  w=$(secs_to_wake_at); [ "$w" -lt "$alarm_in" ] && alarm_in=$w
  [ "$alarm_in" -lt 30 ] && alarm_in=30
  rm -f "$DATA/key.bin"
  dd if="$KEY_DEV" of="$DATA/key.bin" bs=16 count=4 2>/dev/null & KP=$!
  t0=$(date +%s)
  lipc com.lab126.cmd wirelessEnable 0
  sleep "$WIFI_OFF_WAIT"    # the Wi-Fi driver holds a wake lock until it is down
  echo 0 > "$RTC/wakealarm"
  echo $(( $(cat "$RTC/since_epoch") + alarm_in )) > "$RTC/wakealarm"
  sync
  echo mem > "$PWR_STATE"; rc=$?
  t1=$(date +%s)
  lipc com.lab126.cmd wirelessEnable 1
  kill $KP 2>/dev/null
  if [ "$rc" -ne 0 ]; then
    log "suspend refused (rc=$rc); retrying in 30s"
    AWAKE_UNTIL=$((t1 + 30)); return
  fi
  keybytes=0; [ -f "$DATA/key.bin" ] && keybytes=$(wc -c < "$DATA/key.bin")
  if [ "$keybytes" -gt 0 ]; then cause=button; hold=$SLEEP_AFTER
  elif [ $((t1 - t0)) -ge $((alarm_in - 10)) ]; then cause=alarm; hold=$ALARM_HOLD
  else cause=other; hold=$SLEEP_AFTER; fi
  log "woke: $cause after $((t1 - t0))s (alarm was ${alarm_in}s)"
  wait_network || log "network not ready after ${NET_WAIT}s"
  relaunch
  AWAKE_UNTIL=$(( $(date +%s) + hold ))
}

AWAKE_UNTIL=$(( $(date +%s) + SLEEP_AFTER ))
log "sleeper started: sleep_after=$SLEEP_AFTER wake_every=$WAKE_EVERY wake_at=${WAKE_AT:-none}"
while :; do
  sleep "$TICK"
  [ -n "$(pidof edisplay-kindle)" ] || { log "dashboard not running; sleeper exits"; exit 0; }
  now=$(date +%s)
  hold_until=$((now + SLEEP_AFTER))
  [ -e "$DATA/stay-awake" ] && AWAKE_UNTIL=$hold_until
  charging && AWAKE_UNTIL=$hold_until
  dl=$(cat "$DATA/timer-deadline" 2>/dev/null); [ -n "$dl" ] && [ "$dl" -gt "$now" ] 2>/dev/null && AWAKE_UNTIL=$hold_until
  lt=$(cat "$DATA/last-touch" 2>/dev/null); [ -n "$lt" ] && [ $((lt + SLEEP_AFTER)) -gt "$AWAKE_UNTIL" ] && AWAKE_UNTIL=$((lt + SLEEP_AFTER))
  [ "$now" -lt "$AWAKE_UNTIL" ] && continue
  suspend_cycle
done
