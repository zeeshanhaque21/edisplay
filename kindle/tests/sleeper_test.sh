#!/bin/sh
# Tests bin/sleeper.sh against a simulated Scribe: a clock the test moves by hand, a FIFO
# standing in for /sys/power/state (the sleeper "sleeps" until the test releases it), fake
# battery and input devices, stubs for Wi-Fi and fbink, and a fake dashboard that answers
# redraw requests the way the real one does.
#   sh kindle/tests/sleeper_test.sh        (about a minute)
HERE=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
SCRIPT=$HERE/../edisplay-kindle/bin/sleeper.sh
T=$(mktemp -d); trap 'kill $SP $FA 2>/dev/null; rm -rf "$T"' EXIT
FAILS=0
ok()   { echo "PASS: $1"; }
fail() { echo "FAIL: $1"; FAILS=$((FAILS + 1)); }
check() { if eval "$2"; then ok "$1"; else fail "$1"; fi; }

REAL_DATE=$(command -v date)
C0=1000000020   # a multiple of 60, so the arithmetic below is easy to follow
mkdir -p "$T/stub"
printf '#!/bin/sh\n[ "$1" = scribe-sshd ] && exit 0\necho 4242\n' > "$T/stub/pidof"
printf '#!/bin/sh\nexec "$@"\n' > "$T/stub/setsid"
printf '#!/bin/sh\necho "$@" >> %s/ts.log\n' "$T" > "$T/ts_stub"
printf '#!/bin/sh\necho "$@" >> %s/restore.log\n' "$T" > "$T/restore_stub"
printf '#!/bin/sh\necho "$@" >> %s/lipc.log\n' "$T" > "$T/stub/lipc-set-prop"
printf '#!/bin/sh\nexit 0\n' > "$T/stub/curl"
printf '#!/bin/sh\necho x >> %s/sync.count\n' "$T" > "$T/stub/sync"
printf '#!/bin/sh\necho "$@" >> %s/fbink.log\n' "$T" > "$T/stub/fbink"
# `date +%s` is the test's clock; every other form (log stamps, TZ lookups) is the real date.
printf '#!/bin/sh\nif [ "$1" = "+%%s" ]; then cat %s/clock; else exec %s "$@"; fi\n' "$T" "$REAL_DATE" > "$T/stub/date"
chmod +x "$T/stub/"* "$T/ts_stub" "$T/restore_stub"

clock() { cat "$T/clock"; }
set_clock() { echo "$1" > "$T/clock"; }
wait_for() { i=0; while ! eval "$1"; do i=$((i + 1)); [ "$i" -gt $(($2 * 10)) ] && return 1; sleep 0.1; done; return 0; }
alarm_in() { echo $(( $(cat "$T/rtc/wakealarm") - 1000000 )); }
applog() { cat "$T/app.log" 2>/dev/null; }
wifi_on_count() { n=$(grep -c "wirelessEnable 1" "$T/lipc.log" 2>/dev/null); echo "${n:-0}"; }

# The dashboard: log each request with whether quiet mode was on, then say the screen is current.
fake_app() {
  while :; do
    if [ -e "$T/root/data/redraw" ]; then
      m=$(cat "$T/root/data/redraw"); rm -f "$T/root/data/redraw"
      if [ -e "$T/root/data/quiet" ]; then echo "$m quiet" >> "$T/app.log"; else echo "$m awake" >> "$T/app.log"; fi
      echo 1 > "$T/root/data/redraw-done"
    fi
    sleep 0.1
  done
}

# Fresh sandbox: $1 = extra config lines.
setup() {
  kill $SP $FA 2>/dev/null; wait $SP $FA 2>/dev/null
  rm -rf "$T/root" "$T/rtc" "$T/bat" "$T/lipc.log" "$T/touch" "$T/key" "$T/pwr" "$T/pid" "$T/sync.count" "$T/fbink.log" "$T/app.log" "$T/ts.log" "$T/ssh.log" "$T/restore.log"
  mkdir -p "$T/root/bin" "$T/root/data" "$T/rtc" "$T/bat"
  cp "$SCRIPT" "$T/root/bin/sleeper.sh"
  printf 'base_url=http://x/api\nsleep_after_seconds=5\nwake_every_seconds=900\nfull_refresh_every=2\n%s\n' "$1" > "$T/root/config.dashboard.ini"
  echo 1000000 > "$T/rtc/since_epoch"; echo 0 > "$T/rtc/wakealarm"; echo Discharging > "$T/bat/status"; echo 80 > "$T/bat/capacity"
  : > "$T/ts.log"; : > "$T/ssh.log"; : > "$T/restore.log"
  : > "$T/sync.count"; : > "$T/lipc.log"; SEEN=0
  mkfifo "$T/touch" "$T/key" "$T/pwr"
  set_clock "$C0"
}
start() {
  fake_app & FA=$!
  PATH="$T/stub:$PATH" SLEEPER_ROOT="$T/root" SLEEPER_PWR_STATE="${PWR:-$T/pwr}" SLEEPER_RTC="$T/rtc" SLEEPER_BAT="$T/bat" \
  SLEEPER_TOUCH_DEV="$T/touch" SLEEPER_KEY_DEV="$T/key" SLEEPER_PIDFILE="$T/pid" SLEEPER_TICK=1 SLEEPER_FBINK="$T/stub/fbink" \
  SLEEPER_LOWPOWER="${LP:-0}" SLEEPER_TAILSCALE="$T/ts_stub" SLEEPER_SSH_UP="echo ssh-up >> $T/ssh.log" SLEEPER_RESTORE="$T/restore_stub" SLEEPER_SSH_WINDOW=100 \
  SLEEPER_WIFI_OFF_WAIT=0 SLEEPER_NET_WAIT=3 SLEEPER_SETTLE=0 SLEEPER_REDRAW_WAIT=3 SLEEPER_SYNC_WAIT=3 SLEEPER_ALARM_HOLD=3 \
  sh "$T/root/bin/sleeper.sh" &
  SP=$!
}
# Let the sleeper find itself idle, then wait for it to reach the suspend.
go_idle() { sleep 1.5; set_clock $((C0 + 6)); await_suspend; }
await_suspend() { wait_for '[ "$(wc -l < "$T/sync.count")" -gt "$SEEN" ]' 10 && SEEN=$((SEEN + 1)); }
# Simulate sleeping for $1 seconds, woken by the alarm (or the button with $2=button), then wait for the wake to be handled.
wake_after() {
  set_clock $(( $(clock) + $1 ))
  [ "$2" = button ] && { printf '0123456789abcdef' > "$T/key" & }
  read x < "$T/pwr"
  sleep 1.5
}

# 1. Going quiet: minutes-only redraw first, then Wi-Fi off, alarm at the sync interval, suspend.
setup ""; start; go_idle
check "goes quiet after the idle time" '[ -e "$T/root/data/quiet" ]'
check "the dashboard is asked to redraw while quiet is on (minutes only)" '[ "$(applog | head -1)" = "redraw quiet" ]'
check "Wi-Fi is switched off" 'grep -q "wirelessEnable 0" "$T/lipc.log"'
check "with no timer the alarm is the sync interval" '[ "$(alarm_in)" = 900 ]'

# 2. The sync wake: Wi-Fi back, seconds back, fresh state fetched, stays awake.
wake_after 900
check "a sync wake leaves quiet mode" '[ ! -e "$T/root/data/quiet" ]'
check "a sync wake redraws and then fetches, both awake" '[ "$(applog | sed -n 2p)" = "redraw awake" ] && [ "$(applog | sed -n 3p)" = "sync awake" ]'
check "a sync wake turns Wi-Fi back on" '[ "$(wifi_on_count)" -ge 1 ]'
sleep 1.5
check "it stays awake after a sync wake" '[ "$(wc -l < "$T/sync.count")" -eq 1 ]'

# 3. A running timer: wake on its minute boundary, Wi-Fi stays off, redraw only; full refresh on every 2nd.
setup ""; echo $((C0 + 6 + 130)) > "$T/root/data/timer-deadline"; start; go_idle
check "a running timer wakes on its next minute boundary (+1 s): 130 s left, 71 s to the 70 s mark" '[ "$(alarm_in)" = 71 ]'
wake_after 71
check "a minute wake redraws in quiet mode" '[ "$(applog | tail -1)" = "redraw quiet" ] && [ "$(applog | wc -l)" -eq 2 ]'
check "a minute wake keeps Wi-Fi off and does not fetch" '[ "$(wifi_on_count)" -eq 0 ] && ! applog | grep -q sync'
check "a minute wake stays quiet" '[ -e "$T/root/data/quiet" ]'
check "the first minute update does not flash the panel" '[ ! -s "$T/fbink.log" ]'
await_suspend
check "the next alarm is one minute later, on the boundary" '[ "$(alarm_in)" = 60 ]'
wake_after 60
check "every second minute update flashes the whole panel" 'grep -q -- "-s -f -W GC16" "$T/fbink.log" && [ "$(wc -l < "$T/fbink.log")" -eq 1 ]'
await_suspend
check "after the deadline the minute boundaries continue (overtime)" '[ "$(alarm_in)" = 60 ]'

# 4. A timer already in overtime when going quiet still wakes each minute.
setup ""; echo $((C0 + 6 - 100)) > "$T/root/data/timer-deadline"; start; go_idle
check "overtime: alarm lands one second after a minute boundary (21 s)" '[ "$(alarm_in)" = 21 ]'

# 5. A paused or idle timer (deadline 0) only has the sync wake.
setup ""; echo 0 > "$T/root/data/timer-deadline"; start; go_idle
check "no running timer: no minute wakes" '[ "$(alarm_in)" = 900 ]'

# 6. The power button returns to awake with a fresh fetch.
setup ""; start; go_idle; wake_after 5 button
check "the button leaves quiet mode and syncs" '[ ! -e "$T/root/data/quiet" ] && applog | grep -q "sync awake" && [ "$(wifi_on_count)" -ge 1 ]'

# 7. A touch during a minute wake returns to awake.
setup ""; echo $((C0 + 6 + 130)) > "$T/root/data/timer-deadline"; start; go_idle
echo $((C0 + 6 + 71)) > "$T/root/data/last-touch"
wake_after 71
check "a touch during a minute wake returns to awake" '[ ! -e "$T/root/data/quiet" ] && applog | grep -q "sync awake"'

# 8. Guards.
setup ""; touch "$T/root/data/stay-awake"; start; sleep 1.5; set_clock $((C0 + 6)); sleep 3
check "stay-awake file blocks going quiet" '[ ! -e "$T/root/data/quiet" ] && [ "$(wc -l < "$T/sync.count")" -eq 0 ]'
setup ""; echo Charging > "$T/bat/status"; start; sleep 1.5; set_clock $((C0 + 6)); sleep 3
check "charging blocks going quiet" '[ ! -e "$T/root/data/quiet" ] && [ "$(wc -l < "$T/sync.count")" -eq 0 ]'
setup ""; start; for i in 1 2 3; do sleep 1; set_clock $((C0 + 3 + i)); echo $((C0 + 3 + i)) > "$T/root/data/last-touch"; done; sleep 1
check "recent touches postpone going quiet" '[ ! -e "$T/root/data/quiet" ]'

# 9. wake_at: the sync alarm lands just after that local time, sooner than the interval.
TZSPEC="PST8PDT,M3.2.0,M11.1.0"
WA=$(TZ=$TZSPEC $REAL_DATE -d '+2 minutes' +%H:%M 2>/dev/null || TZ=$TZSPEC $REAL_DATE -v+2M +%H:%M)
setup "wake_at=$WA"; start; go_idle
D=$(alarm_in)
check "wake_at schedules the alarm just after $WA (got ${D}s)" '[ "$D" -ge 75 ] && [ "$D" -le 150 ]'

# 10. A refused suspend falls back to awake instead of looping.
setup ""; PWR="$T/no/such/dir/state" start; sleep 1.5; set_clock $((C0 + 6)); sleep 3; unset PWR
check "a refused suspend is logged" 'grep -q "suspend refused" "$T/root/data/sleeper.log"'
check "a refused suspend returns to awake (quiet off, Wi-Fi back on)" '[ ! -e "$T/root/data/quiet" ] && [ "$(wifi_on_count)" -ge 1 ]'

# 11. A dashboard that never answers does not hang the sleeper.
# (the clock must move for a timeout to elapse, so a ticker advances it five seconds per real second)
setup ""; start; kill $FA 2>/dev/null
( while :; do set_clock $(( $(clock) + 1 )); sleep 0.2; done ) & TK=$!
wait_for '[ "$(wc -l < "$T/sync.count")" -gt 0 ]' 12 && R=1 || R=0
check "it still suspends when the dashboard does not answer (after the timeout)" '[ "$R" = 1 ]'
kill $TK 2>/dev/null
check "the missing answer is logged" 'grep -q "did not answer" "$T/root/data/sleeper.log"'

# 13. Without low power mode the sleeper never touches Tailscale.
setup ""; start; go_idle; wake_after 900
check "normal mode leaves Tailscale alone" '[ ! -s "$T/ts.log" ] && [ ! -s "$T/ssh.log" ]'

# 14. Low power mode (Level 3): sleeps with no sleep_after_seconds in the config; 30 minute sync.
lp_setup() { setup "$1"; sed -i.bak '/sleep_after_seconds/d' "$T/root/config.dashboard.ini"; LP=1; start; unset LP; sleep 1.5; set_clock $((C0 + 62)); await_suspend; }
lp_setup ""
check "low power: goes quiet on its own (60 s) without sleep_after_seconds" '[ -e "$T/root/data/quiet" ]'
check "low power: the sync interval is 30 minutes" '[ "$(alarm_in)" = 1800 ]'
check "low power: Tailscale is switched off before suspending" 'grep -qx down "$T/ts.log" && ! grep -qx up "$T/ts.log"'
wake_after 1800
check "low power: a sync wake starts Tailscale again" 'grep -qx up "$T/ts.log"'
check "low power: a sync wake does not open SSH" '[ ! -s "$T/ssh.log" ]'
check "low power: a sync wake fetches fresh state" 'applog | grep -q "sync awake"'
lp_setup "lowpower_sync_seconds=600"
check "low power: lowpower_sync_seconds changes the interval" '[ "$(alarm_in)" = 600 ]'

# 15. The power button opens SSH for a window; nothing else does.
lp_setup ""; wake_after 5 button
check "low power: the power button starts Tailscale" 'grep -qx up "$T/ts.log"'
check "low power: the power button opens SSH" 'wait_for "[ -s \"$T/ssh.log\" ]" 3'
check "low power: the SSH window is logged" 'grep -q "SSH open for 100s" "$T/root/data/sleeper.log"'

# 16. At 5% battery the Kindle UI is restored and the sleeper stops.
lp_setup ""; echo 4 > "$T/bat/capacity"; wake_after 1800
check "low power: 4% battery restores the Kindle UI" 'wait_for "grep -q battery \"$T/restore.log\"" 5'
check "low power: the sleeper stops after asking for the restore" '! kill -0 $SP 2>/dev/null'
lp_setup ""; echo 4 > "$T/bat/capacity"; echo Charging > "$T/bat/status"; wake_after 1800
check "low power: a charging device is not restored at 4%" '[ ! -s "$T/restore.log" ]'
setup ""; echo 4 > "$T/bat/capacity"; start; go_idle; wake_after 900
check "normal mode ignores a low battery (only low power mode gives the UI back)" '[ ! -s "$T/restore.log" ]'

# 12. Disabled without sleep_after_seconds.
setup ""; sed -i.bak '/sleep_after_seconds/d' "$T/root/config.dashboard.ini"; start; sleep 3
check "exits quietly when sleep_after_seconds is not configured" '! kill -0 $SP 2>/dev/null'

[ "$FAILS" -eq 0 ] && echo "SLEEPER TESTS PASS" || { echo "SLEEPER TESTS FAILED: $FAILS"; exit 1; }
