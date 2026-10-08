#!/usr/bin/env python3
"""Deploy the Kindle Scribe dashboard: the beta server on the server host and the client on the Scribe.

  deploy.py check            resolve .env (no secrets printed) and test both SSH paths
  deploy.py render           print the server config rendered from .env
  deploy.py build-image      build the Docker image used to cross-compile the Kindle client
  deploy.py server RELEASE   build the arm64 server, upload it as release RELEASE and swap the running beta
  deploy.py client           cross-compile the client, install it on the Scribe and relaunch it
  deploy.py kindle-install   first-time Scribe install: extension files, home-screen tile, config.dashboard.ini

All settings come from .env (see .env.example). Needs: ssh/scp with a key for the server host,
Go, Docker (for the client build) and the Kindle toolchain (KINDLE_XTOOLS).
The first `server` run on a fresh host needs the Google OAuth files in SCRIBE_BETA_OAUTH_DIR;
create them with calendar-auth.py. A later `server` run refuses to restart unless the running
process is the previous release's binary.
"""
import argparse
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]
sys.path.insert(0, str(HERE))
import envfile  # noqa: E402
import render_config  # noqa: E402

EXT = '/mnt/us/extensions/edisplay-kindle'
DOCS = '/mnt/us/documents'


class Ctx:
    def __init__(self):
        self.v = envfile.load()
        if not envfile.env_file():
            sys.exit('No .env found. Copy .env.example to .env and edit it.')
        self.user, self.host, self.base, self.oauth = envfile.need(
            self.v, 'EDISPLAY_SERVER_USER', 'EDISPLAY_SERVER_HOST', 'SCRIBE_BETA_BASE_DIR', 'SCRIBE_BETA_OAUTH_DIR')

    @property
    def ssh(self):
        return ['ssh', '-o', 'BatchMode=yes', f'{self.user}@{self.host}']

    def scp_to(self, local, remote):
        return run(['scp', '-q', '-o', 'BatchMode=yes', str(local), f'{self.user}@{self.host}:{remote}'])


def run(cmd, timeout=150, check=True, **kw):
    p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, **kw)
    if check and p.returncode != 0:
        sys.exit(f'FAILED: {" ".join(cmd[:3])} ...\n{(p.stderr or p.stdout)[-600:]}')
    return p


def kindle(args, timeout=90):
    return run([sys.executable, str(HERE / 'kindle-ssh.py'), *args], timeout=timeout, check=False)


def kindle_put(local, remote, tries=6):
    """Upload to a temporary name, rename into place (safe for a running file) and verify the checksum.

    The Kindle's scp is flaky for destination paths of certain lengths (the transfer drops, or the
    file lands under a slightly different name). So each retry uses a temporary name of a different
    length, the leftover is matched with a wildcard, and the checksum is checked on the device."""
    host = envfile.load()['SCRIBE_SSH_HOST']
    want = hashlib.md5(pathlib.Path(local).read_bytes()).hexdigest()
    for attempt in range(tries):
        tmp = remote + '.upload' + 'x' * attempt
        p = kindle(['scp', '-O', '-v', str(local), f'root@{host}:{tmp}'], 80)
        if 'Exit status 0' in p.stdout:
            q = kindle(['ssh', f'f=$(ls {remote}.upload* 2>/dev/null | head -1); [ -n "$f" ] && mv -f "$f" {remote} && md5sum {remote}'], 60)
            if want in q.stdout:
                kindle(['ssh', f'rm -f {remote}.upload*'], 30)
                return
        kindle(['ssh', f'rm -f {remote}.upload*'], 30)
        time.sleep(2)
    sys.exit(f'Could not upload {local} to the Scribe (is it awake? press the power button).')


def kindle_ssh(command, timeout=90):
    for _ in range(3):
        p = kindle(['ssh', command], timeout)
        if p.returncode == 0:
            return p.stdout
        time.sleep(3)
    sys.exit('Scribe SSH failed: ' + p.stdout[-300:])


def rendered_config():
    text = render_config.render((HERE / 'config.yaml').read_text(), render_config.prepare(envfile.load()))
    left = sorted({m.group(1) for m in render_config.REF.finditer(text) if not m.group(1).startswith('EDISPLAY_')})
    if left:
        sys.exit('Missing in .env: ' + ', '.join(left) + '  (see .env.example)')
    return text


def cmd_check(_):
    c = Ctx()
    shown = {k: v for k, v in sorted(c.v.items()) if k not in ('HASS_TOKEN',) and not k.startswith('EDISPLAY_ADMIN')}
    print('.env:', envfile.env_file())
    for k, v in shown.items():
        print(f'  {k}={v}')
    rendered_config()
    print('server config renders: ok')
    p = run(c.ssh + ['echo ok; cat ' + c.base + '/releases/current 2>/dev/null || echo "(no release yet)"'], 30, check=False)
    print('server ssh:', p.stdout.strip().replace('\n', ' | ') or 'FAILED ' + p.stderr.strip()[-200:])
    p = kindle(['ssh', 'echo ok; cat /sys/class/power_supply/bd71827_bat/capacity'], 60)
    print('scribe ssh:', p.stdout.strip().replace('\n', ' | ') if 'ok' in p.stdout else 'unreachable (asleep? press the power button)')


def cmd_render(_):
    sys.stdout.write(rendered_config())


def cmd_build_image(_):
    cfg = envfile.load()
    image = cfg.get('KINDLE_BUILD_IMAGE', 'edisplay-kindle-build:local')
    run(['docker', 'build', '--platform', 'linux/amd64', '-t', image, '-f', str(REPO / 'kindle/Dockerfile.build'), str(REPO / 'kindle')], 900)
    print('built', image)


def cmd_server(args):
    c = Ctx()
    release = args.release
    if not release.replace('-', '').replace('_', '').replace('.', '').isalnum():
        sys.exit('release names are letters, digits, - _ .')
    config_text = rendered_config()
    out = f'bin/edisplayd-{release}'
    server_dir = REPO / 'server'
    env = dict(os.environ, GOOS='linux', GOARCH=args.arch, CGO_ENABLED='0')
    run(['go', 'build', '-o', out, './cmd/edisplayd'], 300, cwd=server_dir, env=env)
    binary = server_dir / out
    sha = hashlib.sha256(binary.read_bytes()).hexdigest()
    previous = run(c.ssh + [f'cat {c.base}/releases/current 2>/dev/null || true'], 30).stdout.strip()
    rel = f'{c.base}/releases/{release}'
    run(c.ssh + [f'set -e; install -d -m 700 {c.base} {c.base}/releases {c.base}/state {rel}'], 30)
    with tempfile.TemporaryDirectory() as tmp:
        cfg_path = pathlib.Path(tmp) / 'config.yaml'
        cfg_path.write_text(config_text)
        c.scp_to(cfg_path, f'{rel}/config.yaml')
    c.scp_to(binary, f'{rel}/edisplayd')
    c.scp_to(HERE / 'prepare-env.py', f'{rel}/prepare-env.py')
    params = {
        'base': c.base, 'oauth': c.oauth, 'release': release, 'previous': previous, 'sha': sha,
        'listen': c.v.get('SCRIBE_BETA_LISTEN', ''), 'hass_demo': c.v.get('HASS_DEMO', 'false').lower() == 'true',
        'hass_token': c.v.get('HASS_TOKEN', ''),
    }
    script = REMOTE_SWAP.replace('@PARAMS@', json.dumps(params))
    p = run(c.ssh + ['python3 -'], 120, input=script)
    print(p.stdout.strip())
    if p.stderr.strip():
        print(p.stderr.strip()[-400:])


REMOTE_SWAP = r'''
import hashlib, json, os, pathlib, signal, subprocess, sys, time, urllib.request
P = json.loads(r"""@PARAMS@""")
base = pathlib.Path(P['base']); rel = base / 'releases' / P['release']
for need in ('client.json', 'calendar-token.json'):
    if not (pathlib.Path(P['oauth']) / need).is_file():
        sys.exit('Missing ' + need + ' in ' + P['oauth'] + ' (run ops/scribe-beta/calendar-auth.py first)')
if hashlib.sha256((rel / 'edisplayd').read_bytes()).hexdigest() != P['sha']:
    sys.exit('uploaded binary checksum mismatch')
prev = P['previous']
if prev:
    pidfile = base / 'releases' / prev / 'server.pid'
    if pidfile.exists():
        old = int(pidfile.read_text())
        try:
            exe = os.readlink('/proc/%d/exe' % old)
        except FileNotFoundError:
            exe = None
        if exe is not None:
            if not exe.endswith('releases/' + prev + '/edisplayd'):
                sys.exit('refusing to stop pid %d: its binary is %s, not release %s' % (old, exe, prev))
            os.kill(old, signal.SIGTERM)
            for _ in range(20):
                try:
                    os.kill(old, 0); time.sleep(0.5)
                except ProcessLookupError:
                    break
(rel / 'edisplayd').chmod(0o755)
state = base / 'state'
tok = state / 'hass-token'
if not P['hass_demo'] and not tok.exists():
    if not P['hass_token']:
        sys.exit('HASS_DEMO is false but there is no Home Assistant token: set HASS_TOKEN in .env once, or create ' + str(tok))
    fd = os.open(tok, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as f:
        f.write(P['hass_token'] + '\n')
env = dict(os.environ)
if tok.exists():
    env['EDISPLAY_HASS_TOKEN'] = tok.read_text().strip()
else:
    env['EDISPLAY_HASS_TOKEN'] = ''
r = subprocess.run([sys.executable, str(rel / 'prepare-env.py'), '--state', str(state), '--oauth-directory', P['oauth'],
                    '--binary', str(rel / 'edisplayd'), '--sha256', P['sha'], '--config', str(rel / 'config.yaml'),
                    '--listen', P['listen'], '--start'], capture_output=True, text=True, env=env)
print(r.stdout.strip(), r.stderr.strip()[-300:])
if r.returncode != 0:
    sys.exit('start failed; the previous release was stopped. Fix the cause and run deploy again, or restart release ' + (prev or '(none)'))
(base / 'releases' / 'current').write_text(P['release'])
host, port = P['listen'].rsplit(':', 1)
for _ in range(20):
    try:
        urllib.request.urlopen('http://%s:%s/healthz' % (host, port), timeout=2)
        print('healthy: release', P['release'], 'on', P['listen']); break
    except Exception:
        time.sleep(0.5)
else:
    print('started but /healthz did not answer yet; see', rel / 'server.private.log')
'''


def container(cfg):
    xtools = str(pathlib.Path(cfg.get('KINDLE_XTOOLS', '~/x-tools')).expanduser())
    image = cfg.get('KINDLE_BUILD_IMAGE', 'edisplay-kindle-build:local')
    return ['docker', 'run', '--rm', '--platform', 'linux/amd64', '-v', f'{xtools}:/root/x-tools:ro',
            '-v', f'{REPO / "kindle"}:/kindle', '-w', '/kindle', image, 'bash', '-lc']


def build_client(cfg):
    cross = '/root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt'
    script = (f'[ -f build-target/build.ninja ] || meson setup --cross-file {cross} build-target edisplay-kindle >/dev/null; '
              "meson compile -C build-target 2>&1 | grep -E 'error|Linking|FAILED'; test -f build-target/edisplay-kindle")
    p = run(container(cfg) + [script], 900, check=False)
    print(p.stdout[-400:])
    if p.returncode != 0 or ' error' in p.stdout:
        sys.exit('client build failed')
    return REPO / 'kindle/build-target/edisplay-kindle'


def cmd_client(_):
    cfg = envfile.load()
    binary = build_client(cfg)
    kindle_put(binary, f'{EXT}/bin/edisplay-kindle')
    out = kindle_ssh(f'cd {EXT} && chmod 755 bin/edisplay-kindle && for p in $(pidof edisplay-kindle); do kill -TERM $p; done; sleep 1; '
                     f'sync && DISPLAY=:0 sh bin/launch.sh --dashboard; sleep 12; echo pid=$(pidof edisplay-kindle)')
    print(out.strip()[-80:])


def dashboard_config(c, key):
    v = c.v
    lines = [f'base_url={v["SCRIBE_SERVER_URL"]}', f'device_id={v["SCRIBE_DEVICE_ID"]}', 'interactive=1',
             f'rotation={v.get("SCRIBE_ROTATION", "cw")}']
    if v.get('SCRIBE_PROXY'):
        lines.append(f'proxy={v["SCRIBE_PROXY"]}')
    lines.append(f'refresh_seconds={v.get("SCRIBE_REFRESH_SECONDS", "300")}')
    if v.get('SCRIBE_HIDDEN_CALENDARS'):
        lines.append(f'hidden_calendars={v["SCRIBE_HIDDEN_CALENDARS"]}')
    if v.get('SCRIBE_SLEEP_AFTER_SECONDS'):
        lines.append(f'sleep_after_seconds={v["SCRIBE_SLEEP_AFTER_SECONDS"]}')
    if v.get('SCRIBE_WAKE_AT'):
        lines.append(f'wake_at={v["SCRIBE_WAKE_AT"]}')
    lines += [f'access_token={key}', f'api_key={key}']
    return '\n'.join(lines) + '\n'


def cmd_kindle_install(args):
    c = Ctx()
    envfile.need(c.v, 'SCRIBE_SSH_HOST', 'SCRIBE_SSH_PORT', 'SCRIBE_SERVER_URL', 'SCRIBE_DEVICE_ID')
    cfg = c.v
    src = REPO / 'kindle/edisplay-kindle'
    binary = build_client(cfg)
    kindle_ssh(f'mkdir -p {EXT}/bin {EXT}/data {DOCS}')
    for name in sorted(p.name for p in (src / 'bin').glob('*.sh')):
        kindle_put(src / 'bin' / name, f'{EXT}/bin/{name}')
    for name in ('menu.json', 'config.xml'):
        kindle_put(src / name, f'{EXT}/{name}')
    kindle_put(binary, f'{EXT}/bin/edisplay-kindle')
    kindle_put(src / 'documents/edisplay-focus.sh', f'{DOCS}/edisplay-focus.sh')
    kindle_ssh(f'rm -f {EXT}/bin/*.upload* {EXT}/*.upload* {DOCS}/*.upload*; chmod 755 {EXT}/bin/* {DOCS}/edisplay-focus.sh')
    have = 'config.dashboard.ini' in kindle_ssh(f'ls {EXT}')
    if have and not args.force_config:
        print('config.dashboard.ini exists on the Scribe: kept (use --force-config to rewrite it)')
    else:
        key = run(c.ssh + [f'cat {c.base}/state/device-key'], 30).stdout.strip()
        if len(key) < 32:
            sys.exit(f'No device key yet: run `deploy.py server RELEASE` first ({c.base}/state/device-key).')
        fd, tmp = tempfile.mkstemp(prefix='dashboard-', suffix='.ini')
        try:
            with os.fdopen(fd, 'w') as f:
                f.write(dashboard_config(c, key))
            kindle_put(tmp, f'{EXT}/config.dashboard.ini')
        finally:
            os.unlink(tmp)
        kindle_ssh(f'chmod 600 {EXT}/config.dashboard.ini')
        print('config.dashboard.ini written (device key copied server -> Scribe, never printed)')
    print('Installed. Open KUAL > edisplay Kindle, or tap "Focus & Family" on the home screen.')


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest='cmd', required=True)
    sub.add_parser('check').set_defaults(fn=cmd_check)
    sub.add_parser('render').set_defaults(fn=cmd_render)
    sub.add_parser('build-image').set_defaults(fn=cmd_build_image)
    s = sub.add_parser('server')
    s.add_argument('release')
    s.add_argument('--arch', default='arm64', help='GOARCH of the server host (default arm64)')
    s.set_defaults(fn=cmd_server)
    sub.add_parser('client').set_defaults(fn=cmd_client)
    k = sub.add_parser('kindle-install')
    k.add_argument('--force-config', action='store_true', help='rewrite config.dashboard.ini even if it exists')
    k.set_defaults(fn=cmd_kindle_install)
    args = ap.parse_args()
    args.fn(args)


if __name__ == '__main__':
    main()
