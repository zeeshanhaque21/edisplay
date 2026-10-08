#!/usr/bin/env python3
"""On-device verification harness for the Scribe dashboard.

Taps use the X server's XTEST extension on the Kindle (bin/touchtap), so the
event reaches the app through the same X input path as a finger. Screenshots are
raw framebuffer captures pulled over scp, rotated to the landscape page.

The Scribe's address comes from .env (SCRIBE_SSH_HOST, SCRIBE_SSH_PORT, SCRIBE_SSH_HOSTKEY), through
ops/scribe-beta/kindle-ssh.py. Optional overrides: KINDLE_SSH (another ssh wrapper), KINDLE_HOST.
"""
import os
import pathlib
import subprocess
import sys
import time

from PIL import Image

_OPS = pathlib.Path(__file__).resolve().parents[2] / "ops" / "scribe-beta"
sys.path.insert(0, str(_OPS))
import envfile  # noqa: E402

HOST = os.environ.get("KINDLE_HOST") or envfile.load().get("SCRIBE_SSH_HOST", "")
WRAP = os.environ.get("KINDLE_SSH") or str(_OPS / "kindle-ssh.py")
EXT = "/mnt/us/extensions/edisplay-kindle"
PAGE_W, PAGE_H = 2480, 1860


def _run(args, timeout=70):
    return subprocess.run(["python3", WRAP] + args, capture_output=True, text=True, timeout=timeout)


def ssh(command, timeout=70, attempts=3):
    """Run a command on the Kindle; the Wi-Fi link drops sessions now and then, so retry."""
    last = ""
    for _ in range(attempts):
        try:
            p = _run(["ssh", command], timeout)
        except subprocess.TimeoutExpired:
            continue
        last = p.stdout
        if p.returncode == 0:
            return last
        time.sleep(3)
    return last


def pull(remote, local):
    for _ in range(3):
        p = _run(["scp", "-O", "-v", f"root@{HOST}:{remote}", local], 65)
        if "Exit status 0" in p.stdout:
            return
        time.sleep(4)
    raise RuntimeError(f"could not pull {remote}")


def push(local, remote):
    for _ in range(3):
        p = _run(["scp", "-O", "-v", local, f"root@{HOST}:{remote}"], 70)
        if "Exit status 0" in p.stdout:
            return
        time.sleep(5)
    raise RuntimeError(f"could not push {local}")


def screen_point(page_x, page_y):
    """Page (landscape 2480x1860) to portrait screen pixel (rotation +1)."""
    return PAGE_H - 1 - page_y, page_x


def tap(page_x, page_y, settle=6):
    x, y = screen_point(page_x, page_y)
    ssh(f"DISPLAY=:0 {EXT}/bin/touchtap tap {x} {y}; sleep {settle}")


def screenshot(name, outdir):
    ssh(f"/usr/sbin/screenshot -s -f {EXT}/data/{name}.png")
    raw = os.path.join(outdir, f"{name}-raw.png")
    pull(f"{EXT}/data/{name}.png", raw)
    page = Image.open(raw).convert("L").rotate(90, expand=True)
    path = os.path.join(outdir, f"{name}.png")
    page.save(path)
    return page, path


def region(page, box, path):
    page.crop(box).save(path)


if __name__ == "__main__":
    if len(sys.argv) >= 4 and sys.argv[1] == "tap":
        tap(int(sys.argv[2]), int(sys.argv[3]))
