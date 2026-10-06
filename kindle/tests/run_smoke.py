"""Start the real edisplayd and exercise the real GTK client in Xvfb."""
import os
from pathlib import Path
import subprocess
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "kindle/build-test"
OUT.mkdir(parents=True, exist_ok=True)
(OUT / "server.yaml").write_text(f"""
listen: '127.0.0.1:18808'
data_dir: {OUT}/server-data
homeassistant:
  demo: true
devices:
  - id: scribe-test
    mac: 'AA:BB:CC:DD:EE:03'
    api_key: test-scribe-key
    profile: scribe
    playlist: [home]
screens:
  home:
    root:
      type: rows
      pad: 48
      gap: 24
      children:
        - {{type: text, text: 'Scribe dashboard', bold: true}}
        - {{type: clock, time: 'Monday 15:04'}}
        - {{type: value, label: Temperature, entity: sensor.living_room_temperature}}
""")
(OUT / "config.ini").write_text("base_url=http://127.0.0.1:18808/api\ndevice_id=AA:BB:CC:DD:EE:03\napi_key=test-scribe-key\n")
# xvfb-run's SIGUSR1 handshake can hang under x86 emulation on macOS.
# Probe the actual display instead, with a bounded wait.
os.environ["DISPLAY"] = ":98"
xvfb = subprocess.Popen(["Xvfb", ":98", "-screen", "0", "1860x2480x24", "-nolisten", "tcp", "-ac"])
try:
    for _ in range(50):
        if xvfb.poll() is not None:
            raise RuntimeError("Xvfb exited before becoming ready")
        probe = subprocess.run(["xdotool", "getdisplaygeometry"], capture_output=True, timeout=2)
        if probe.returncode == 0:
            break
        time.sleep(0.1)
    else:
        raise RuntimeError("Xvfb did not become ready")
    with (OUT / "server.log").open("w") as log:
        server = subprocess.Popen([str(ROOT / "server/bin/edisplayd-test"), "-config", str(OUT / "server.yaml")], stdout=log, stderr=log)
        try:
            for _ in range(100):
                if server.poll() is not None:
                    raise RuntimeError((OUT / "server.log").read_text())
                try:
                    with urllib.request.urlopen("http://127.0.0.1:18808/", timeout=1):
                        break
                except Exception:
                    time.sleep(0.1)
            else:
                raise RuntimeError("edisplayd did not become ready")
            subprocess.run([str(OUT / "smoke"), str(OUT)], check=True, timeout=140)
        finally:
            # This is our own test server; its log is flushed on each event.
            server.terminate()
            server.wait(timeout=5)
finally:
    xvfb.terminate()
    xvfb.wait(timeout=5)
