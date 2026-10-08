#!/bin/sh
# Tests bin/sleeper.sh against fake power, clock, battery and input devices.
#   sh kindle/tests/sleeper_test.sh        (about one minute)
HERE=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
SCRIPT=$HERE/../edisplay-kindle/bin/sleeper.sh
T=$(mktemp -d); trap 'kill $SP 2>/dev/null; rm -rf "$T"' EXIT
FAILS=0
ok()   { echo "PASS: $1"; }
fail() { echo "FAIL: $1"; FAILS=$((FAILS + 1)); }
check() { if eval "$2"; then ok "$1"; else fail "$1"; fi; }

mkdir -p "$T/stub"
printf '#!/bin/sh\necho 4242\n' > "$T/stub/pidof"
printf '#!/bin/sh\necho "$@" >> %s/lipc.log\n' "$T" > "$T/stub/lipc-set-prop"
printf '#!/bin/sh\nexit 0\n' > "$T/stub/curl"
chmod +x "$T/stub/"*

# fresh sandbox: $1 = extra config lines
setup() {
  kill $SP 2>/dev/null; wait $SP 2>/dev/null
  rm -rf "$T/root" "$T/rtc" "$T/bat" "$T/state" "$T/lipc.log" "$T/launch.log" "$T/touch" "$T/key" "$T/pid"
  mkdir -p "$T/root/bin" "$T/root/data" "$T/rtc" "$T/bat"
  cp "$SCRIPT" "$T/root/bin/sleeper.sh"
  printf 'base_url=http://x/api\nsleep_after_seconds=5\nwake_every_seconds=900\n%s\n' "$1" > "$T/root/config.dashboard.ini"
  echo 1000000 > "$T/rtc/since_epoch"; echo 0 > "$T/rtc/wakealarm"; echo Discharging > "$T/bat/status"
  : > "$T/state"; mkfifo "$T/touch" "$T/key"
}
start() {
  PATH="$T/stub:$PATH" SLEEPER_ROOT="$T/root" SLEEPER_PWR_STATE="${PWR:-$T/state}" SLEEPER_RTC="$T/rtc" SLEEPER_BAT="$T/bat" \
  SLEEPER_TOUCH_DEV="$T/touch" SLEEPER_KEY_DEV="$T/key" SLEEPER_PIDFILE="$T/pid" SLEEPER_TICK=1 \
  SLEEPER_WIFI_OFF_WAIT=0 SLEEPER_NET_WAIT=3 SLEEPER_LAUNCH="echo launched >> $T/launch.log" \
  sh "$T/root/bin/sleeper.sh" &
  SP=$!
}
suspended() { [ -s "$T/state" ] && grep -q mem "$T/state"; }

# 1. Idle: Wi-Fi off, alarm set, suspend, Wi-Fi on, dashboard relaunched.
setup ""; start; sleep 9
check "suspends after the idle time" suspended
check "alarm is RTC time + wake_every_seconds" '[ "$(cat "$T/rtc/wakealarm")" = 1000900 ]'
check "Wi-Fi switched off then on" '[ "$(grep -c "wirelessEnable 0" "$T/lipc.log")" -ge 1 ] && [ "$(grep -c "wirelessEnable 1" "$T/lipc.log")" -ge 1 ]'
check "dashboard relaunched after waking" '[ -s "$T/launch.log" ]'
check "wake is logged" 'grep -q "woke:" "$T/root/data/sleeper.log"'

# 2. Touches keep it awake; it sleeps once they stop.
setup ""; start
for i in 1 2 3 4 5 6 7; do sleep 1; printf '0123456789abcdef' > "$T/touch"; done
check "touches postpone sleeping" '! suspended'
sleep 8
check "sleeps after the touches stop" suspended

# 3. Guards.
setup ""; touch "$T/root/data/stay-awake"; start; sleep 9
check "stay-awake file blocks sleeping" '! suspended'
setup ""; echo $(( $(date +%s) + 3600 )) > "$T/root/data/timer-deadline"; start; sleep 9
check "a running focus timer blocks sleeping" '! suspended'
setup ""; echo $(( $(date +%s) - 10 )) > "$T/root/data/timer-deadline"; start; sleep 9
check "an expired timer does not block sleeping" suspended
setup ""; echo Charging > "$T/bat/status"; start; sleep 9
check "charging blocks sleeping" '! suspended'

# 4. wake_at: the alarm lands just after that local time, sooner than wake_every.
TZSPEC="PST8PDT,M3.2.0,M11.1.0"
WA=$(TZ=$TZSPEC date -d '+2 minutes' +%H:%M 2>/dev/null || TZ=$TZSPEC date -v+2M +%H:%M)
setup "wake_at=$WA"; start; sleep 8
D=$(( $(cat "$T/rtc/wakealarm") - 1000000 ))
check "wake_at schedules the alarm just after $WA (got ${D}s)" '[ "$D" -ge 75 ] && [ "$D" -le 150 ]'

# 5. A refused suspend is not treated as a wake and does not relaunch.
setup ""; PWR="$T/no/such/dir/state" start; sleep 9; unset PWR
check "a refused suspend is logged" 'grep -q "suspend refused" "$T/root/data/sleeper.log"'
check "a refused suspend does not relaunch the dashboard" '[ ! -s "$T/launch.log" ]'

# 6. Disabled without sleep_after_seconds.
setup ""; sed -i.bak '/sleep_after_seconds/d' "$T/root/config.dashboard.ini"; start; sleep 3
check "exits quietly when sleep_after_seconds is not configured" '! kill -0 $SP 2>/dev/null'

[ "$FAILS" -eq 0 ] && echo "SLEEPER TESTS PASS" || { echo "SLEEPER TESTS FAILED: $FAILS"; exit 1; }
