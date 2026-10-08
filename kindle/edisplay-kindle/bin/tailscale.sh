#!/bin/sh
# Start or stop the optional userspace Tailscale daemon that gives the dashboard its
# SOCKS proxy to the server. `up` is a no-op when the config has no proxy, the daemon
# is not installed or it is already running. `down` stops it (used by low power mode,
# which keeps it off between syncs).
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
TS=${TAILSCALE_DIR:-/mnt/us/tailscale}
case "$1" in
  up)
    if grep -q '^proxy=' "$ROOT/config.dashboard.ini" 2>/dev/null && [ -x "$TS/tailscaled" ] && [ -z "$(pidof tailscaled)" ]; then
      mkdir -p /var/run/tailscale "$TS/state"
      GOGC=50 GOMEMLIMIT=40MiB "$TS/tailscaled" --tun=userspace-networking --socks5-server=127.0.0.1:1055 \
        --state="$TS/state/tailscaled.state" --socket=/var/run/tailscale/tailscaled.sock \
        >"$TS/tailscaled.log" 2>&1 </dev/null &
    fi
    ;;
  down)
    for p in $(pidof tailscaled); do kill -TERM "$p" 2>/dev/null; done
    ;;
  *) echo "usage: tailscale.sh up|down" >&2; exit 2 ;;
esac
exit 0
