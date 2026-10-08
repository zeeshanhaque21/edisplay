#!/usr/bin/env python3
"""Regression for real XTest taps through the native presenter to edisplayd."""
import json
import os
import pathlib
import shutil
import signal
import socket
import subprocess
import time
import urllib.request

root = pathlib.Path(__file__).resolve().parents[2]
old = root / '.e2e-adversarial'
out = root / 'kindle/build-pointer-proof' / str(time.time_ns())
out.mkdir(parents=True)
assert not (out / 'config.yaml').exists(), 'Use a fresh regression output directory'
for port in (18810, 18812):
    with socket.socket() as check:
        check.bind(('127.0.0.1', port))
(out / 'data').mkdir()
shutil.copy2(old / 'state/calendar-token.json', out / 'calendar-token.json')
config = (old / 'config.yaml').read_text()
config = config.replace(str(old / 'state/data'), str(out / 'data'))
config = config.replace(str(old / 'state/calendar-token.json'), str(out / 'calendar-token.json'))
(out / 'config.yaml').write_text(config)
shutil.copytree(old / 'driver-root', out / 'driver-root')
processes = []


def dashboard():
    request = urllib.request.Request('http://127.0.0.1:18810/api/dashboard')
    request.add_header('Access-Token', 'test-scribe-token')
    with urllib.request.urlopen(request, timeout=3) as response:
        return json.load(response)


try:
    for name, args in [
        ('fake', ['python3', str(old / 'fake/fake_google.py'), '--log', str(out / 'google.jsonl')]),
        ('server', [str(old / 'bin/edisplayd'), '-config', str(out / 'config.yaml')]),
    ]:
        log = (out / (name + '.log')).open('w')
        process = subprocess.Popen(args, stdout=log, stderr=log, start_new_session=True)
        processes.append(process)
        time.sleep(0.3)
    deadline = time.monotonic() + 15
    while True:
        if any(process.poll() is not None for process in processes):
            raise RuntimeError('Fake stack stopped before readiness')
        try:
            before = dashboard()
            break
        except Exception:
            if time.monotonic() > deadline:
                raise
            time.sleep(0.2)
    script = r'''
set -eu
P="$PROOF"
g++ -std=c++11 -O0 -g -w $(pkg-config --cflags gtk+-2.0 libcjson) \
  -o "$P/driver" /workspace/.e2e-adversarial/driver/adversary_driver.cpp \
  $(pkg-config --libs gtk+-2.0 libcjson) -lpthread
export DISPLAY=:94
Xvfb :94 -screen 0 2480x1860x24 -nolisten tcp >"$P/xvfb.log" 2>&1 & X=$!
D=""
cleanup() { for p in ${D:-} "$X"; do if kill -0 "$p" 2>/dev/null; then kill "$p"; fi; done; }
trap cleanup EXIT
sleep 1
stdbuf -oL -eL "$P/driver" "$P/driver-root" "$P/raw.png" "$P/report.txt" --hold >"$P/driver.log" 2>"$P/driver.err" & D=$!
for i in $(seq 1 120); do
  kill -0 "$D" || exit 1
  if grep -q 'HOLD start-center' "$P/driver.log"; then break; fi
  sleep 0.25
done
C=$(grep -m1 'HOLD start-center' "$P/driver.log" | awk '{print $3}')
test -n "$C"
xdotool mousemove "${C%,*}" "${C#*,}"
xdotool click 1
sleep 2
'''
    result = subprocess.run([
        'rtk', 'proxy', 'docker', 'run', '--rm', '--platform', 'linux/amd64',
        '--add-host', 'host.docker.internal:host-gateway', '-v', str(root) + ':/workspace',
        '-e', 'PROOF=/workspace/' + str(out.relative_to(root)),
        '-w', '/workspace', 'edisplay-kindle-build:adv', 'bash', '-lc', script,
    ], capture_output=True, text=True, timeout=90)
    (out / 'docker.log').write_text(result.stdout + result.stderr)
    if result.returncode:
        raise RuntimeError('Native real-pointer driver failed; see bounded proof logs')
    after = dashboard()
    assert after['revision'] > before['revision'], 'Real tap made no server mutation'
    assert after['timer']['status'] == 'running', 'Real Start tap did not start the timer'
    print('PASS: genuine XTest pointer -> native window -> HTTP -> durable running timer')
finally:
    for process in reversed(processes):
        if process.poll() is None and os.getpgid(process.pid) == process.pid:
            os.killpg(process.pid, signal.SIGTERM)
        process.wait(timeout=5)
