#!/bin/sh
# Tests bin/lowpower.sh (Level 3) against a simulated Scribe: fake upstart commands
# (stop/start/status), a fake dashboard whose behaviour the test chooses, a fake sleeper,
# a fake battery and a recording lipc.
#   sh kindle/tests/lowpower_test.sh        (about 30 seconds)
HERE=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
SCRIPT=$HERE/../edisplay-kindle/bin/lowpower.sh
T=$(mktemp -d); trap 'cleanup' EXIT
FAILS=0
ok()   { echo "PASS: $1"; }
fail() { echo "FAIL: $1"; FAILS=$((FAILS + 1)); }
check() { if eval "$2"; then ok "$1"; else fail "$1"; fi; }
cleanup() { reap; rm -rf "$T"; }
# Anything the test started in the background (fake app, fake sleeper, supervisor).
reap() {
  for f in "$T/app.pid" "$T/sleeper.pid" "$T/run/supervisor.pid"; do
    [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null
  done
}
wait_for() { i=0; while ! eval "$1"; do i=$((i + 1)); [ "$i" -gt $(($2 * 10)) ] && return 1; sleep 0.1; done; return 0; }

mkdir -p "$T/stub"
printf '#!/bin/sh\necho "stop $1" >> %s/upstart.log\n' "$T" > "$T/stub/stop"
printf '#!/bin/sh\necho "start $1" >> %s/upstart.log\n' "$T" > "$T/stub/start"
printf '#!/bin/sh\nif grep -qx "$1" %s/notrunning 2>/dev/null; then echo "$1 stop/waiting"; else echo "$1 start/running, process 1"; fi\n' "$T" > "$T/stub/status"
printf '#!/bin/sh\necho "$@" >> %s/lipc.log\n' "$T" > "$T/stub/lipc-set-prop"
printf '#!/bin/sh\nexec "$@"\n' > "$T/stub/setsid"
printf '#!/bin/sh\n[ "$1" = scribe-sshd ] && [ -f %s/sshd ] && echo 777\n[ "$1" = edisplay-kindle ] && [ -f %s/app.pid ] && kill -0 "$(cat %s/app.pid)" 2>/dev/null && cat %s/app.pid\nexit 0\n' "$T" "$T" "$T" "$T" > "$T/stub/pidof"
printf '#!/bin/sh\necho "tailscale $1" >> %s/tailscale.log\n' "$T" > "$T/tailscale_stub.sh"
# The fake dashboard: $T/app.mode = exit0 | crash | crash1 (crash once, then keep running) | run
cat > "$T/app.sh" <<EOF
#!/bin/sh
echo \$\$ > $T/app.pid
echo "run LP=\$EDISPLAY_LOWPOWER DISPLAY=\$DISPLAY \$*" >> $T/app.log
mode=\$(cat $T/app.mode)
case "\$mode" in
  exit0) exit 0 ;;
  exitlater) sleep 1; exit 0 ;;
  crash) exit 1 ;;
  crash1) echo run > $T/app.mode; exit 1 ;;
  run) sleep 60 ;;
esac
EOF
cat > "$T/sleeper_stub_sleeper.sh" <<EOF
#!/bin/sh
echo \$\$ > $T/sleeper.pid
echo \$\$ > $T/sleeper.last
echo "sleeper LP=\$SLEEPER_LOWPOWER" >> $T/sleeper.log
sleep 60
EOF
printf '#!/bin/sh\necho ssh-up >> %s/ssh.log\n' "$T" > "$T/ssh_up_stub.sh"
chmod +x "$T/stub/"* "$T/tailscale_stub.sh" "$T/app.sh" "$T/sleeper_stub_sleeper.sh"

setup() {
  reap
  rm -rf "$T/root" "$T/run" "$T/bat" "$T/sleeper.last" "$T/upstart.log" "$T/lipc.log" "$T/app.log" "$T/sleeper.log" "$T/tailscale.log" "$T/notrunning" "$T/sshd" "$T/ssh.log" "$T/app.pid" "$T/sleeper.pid"
  mkdir -p "$T/root/bin" "$T/root/data" "$T/bat"
  cp "$SCRIPT" "$T/root/bin/lowpower.sh"
  : > "$T/root/config.dashboard.ini"
  echo 80 > "$T/bat/capacity"; echo Discharging > "$T/bat/status"
  : > "$T/upstart.log"; : > "$T/lipc.log"; : > "$T/app.log"; : > "$T/sleeper.log"; : > "$T/tailscale.log"
  echo exit0 > "$T/app.mode"
}
lp() {
  PATH="$T/stub:$PATH" LOWPOWER_ROOT="$T/root" LOWPOWER_RUN="$T/run" LOWPOWER_APP="$T/app.sh" \
  LOWPOWER_SLEEPER="$T/sleeper_stub_sleeper.sh" LOWPOWER_TAILSCALE="$T/tailscale_stub.sh" LOWPOWER_BAT="$T/bat" \
  LOWPOWER_SLEEPER_PID="$T/sleeper.pid" LOWPOWER_SSH_UP="$T/ssh_up_stub.sh" LOWPOWER_RESTART_PAUSE=0 sh "$T/root/bin/lowpower.sh" "$@"
}
restored() { grep -qx "start lab126_gui" "$T/upstart.log"; }
runs() { grep -c '^run' "$T/app.log"; }

# 1. A nearly flat battery is refused, and nothing is stopped.
setup; echo 8 > "$T/bat/capacity"
out=$(lp start); rc=$?
check "start refuses at 8% battery" '[ "$rc" -eq 1 ] && echo "$out" | grep -q "battery too low"'
check "a refused start stops nothing" '[ ! -s "$T/upstart.log" ] && [ "$(lp status)" = inactive ]'
echo Charging > "$T/bat/status"; echo exit0 > "$T/app.mode"; lp start >/dev/null
check "start is allowed on a low battery while charging" 'wait_for restored 6'

# 2. The normal round trip: stop the UI, run the dashboard, give the UI back when it exits.
setup; echo exitlater > "$T/app.mode"; lp start >/dev/null
wait_for restored 8
check "the Kindle UI is stopped first" '[ "$(sed -n 1p "$T/upstart.log")" = "stop lab126_gui" ]'
check "every background service is stopped" 'for s in stored webreader kfxreader kfxview todo tmd rcm archive scanner otav3 otaupd; do grep -qx "stop $s" "$T/upstart.log" || exit 1; done'
check "the dashboard runs on the main display, told it is in low power mode" 'grep -q "run LP=1 DISPLAY=:0 --dashboard" "$T/app.log"'
check "the sleeper is started in low power mode" 'grep -q "sleeper LP=1" "$T/sleeper.log"'
check "screen saver is blocked while the dashboard runs" 'grep -q "preventScreenSaver 1" "$T/lipc.log"'
check "Tailscale is started for the dashboard" 'grep -q "tailscale up" "$T/tailscale.log"'
check "exiting the dashboard restores the Kindle UI last" '[ "$(tail -1 "$T/upstart.log")" = "start lab126_gui" ]'
check "every stopped service is started again" 'for s in stored webreader kfxreader kfxview todo tmd rcm archive scanner otav3 otaupd; do grep -qx "start $s" "$T/upstart.log" || exit 1; done'
check "the screen saver block is lifted again" 'tail -2 "$T/lipc.log" | grep -q "preventScreenSaver 0" || grep -q "preventScreenSaver 0" "$T/lipc.log"'
check "low power mode is over" '[ "$(lp status)" = inactive ] && [ ! -e "$T/run/stopped" ]'
check "the sleeper is stopped" 'sp=$(cat "$T/sleeper.last" 2>/dev/null); [ -n "$sp" ] && ! kill -0 "$sp" 2>/dev/null'

# 3. Only services that were running are stopped and started again.
setup; printf 'tmd\nrcm\n' > "$T/notrunning"; lp start >/dev/null; wait_for restored 6
check "a service that was not running is left alone" '! grep -q "tmd" "$T/upstart.log" && ! grep -q "rcm" "$T/upstart.log" && grep -qx "start stored" "$T/upstart.log"'

# 4. A dashboard that keeps crashing is restarted 3 times, then the Kindle UI comes back.
setup; echo crash > "$T/app.mode"; lp start >/dev/null; wait_for restored 8
check "a crashing dashboard is started 4 times (1 + 3 restarts)" '[ "$(runs)" -eq 4 ]'
check "then the Kindle UI is restored" 'restored && [ "$(lp status)" = inactive ]'
check "the crashes are logged" 'grep -q "giving up" "$T/root/data/lowpower.log"'

# 5. One crash is survived; restore from outside ends it.
setup; echo crash1 > "$T/app.mode"; lp start >/dev/null
wait_for '[ "$(runs)" -ge 2 ]' 6; sleep 1
check "one crash is survived by a restart" '[ "$(runs)" -eq 2 ] && ! restored && [ "$(lp status)" = active ]'
check "a second start while active changes nothing" 'lp start | grep -q "already"; [ "$(runs)" -eq 2 ]'
lp restore "test" >/dev/null
check "restore brings the Kindle UI back" 'restored'
check "restore stops the dashboard and the supervisor" '! kill -0 "$(cat "$T/app.pid")" 2>/dev/null && [ "$(lp status)" = inactive ]'
sleep 1
check "the dashboard is not restarted after a restore" '[ "$(runs)" -eq 2 ]'
n=$(wc -l < "$T/upstart.log")
lp restore "again" >/dev/null
check "a second restore does nothing" '[ "$(wc -l < "$T/upstart.log")" -eq "$n" ]'

# 5b. The developer SSH server comes back after low power mode only if it was running.
setup; touch "$T/sshd"; lp start >/dev/null; wait_for restored 8; sleep 1
check "the dev SSH server is restarted when it was running" 'grep -q ssh-up "$T/ssh.log"'
setup; lp start >/dev/null; wait_for restored 8; sleep 1
check "the dev SSH server is left alone when it was not running" '[ ! -s "$T/ssh.log" ] 2>/dev/null || ! grep -q ssh-up "$T/ssh.log"'

# 6. Restore when nothing is active is harmless.
setup; lp restore "nothing" >/dev/null; rc=$?
check "restore when inactive is a no-op" '[ "$rc" -eq 0 ] && [ ! -s "$T/upstart.log" ]'

# 7. Nothing persistent is written: only logs under data/, state under /tmp (the run dir).
setup; echo run > "$T/app.mode"; lp start >/dev/null; wait_for '[ -s "$T/app.log" ]' 6
extra=$(cd "$T/root" && find . -type f ! -name '*.log' ! -path './bin/*' ! -name config.dashboard.ini | head)
check "no file outside the logs is written under the app directory (so a reboot clears everything): [$extra]" '[ -z "$extra" ]'
check "the state is in the run directory" '[ -f "$T/run/stopped" ] && [ -f "$T/run/supervisor.pid" ]'
lp restore "end" >/dev/null

[ "$FAILS" -eq 0 ] && echo "LOWPOWER TESTS PASS" || { echo "LOWPOWER TESTS FAILED: $FAILS"; exit 1; }
