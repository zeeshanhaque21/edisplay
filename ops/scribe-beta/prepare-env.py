#!/usr/bin/env python3
"""Start an isolated LAN beta without printing OAuth or device credentials."""
import argparse
import hashlib
import json
import os
import pathlib
import secrets
import socket
import subprocess
import sys


def private_key(path):
    if path.is_symlink():
        raise ValueError('refusing a symlink credential')
    if path.exists():
        if path.stat().st_mode & 0o077:
            raise ValueError('credential permissions are not owner-only')
        value = path.read_text().strip()
        if len(value) < 32 or any(char.isspace() for char in value):
            raise ValueError('stored credential is malformed')
        return value
    value = secrets.token_urlsafe(32)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as file:
        file.write(value + '\n')
        file.flush()
        os.fsync(file.fileno())
    return value


def environment(root, client_file, token_file):
    for file in (client_file, token_file):
        if file.is_symlink() or not file.is_file() or file.stat().st_mode & 0o077:
            raise ValueError('OAuth files must be owner-only regular files')
    with client_file.open() as file:
        document = json.load(file)
    client = document.get('installed') or document.get('web')
    if not client or not client.get('client_id') or not client.get('client_secret'):
        raise ValueError('OAuth client configuration is incomplete')
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    if root.stat().st_mode & 0o077:
        raise ValueError('beta state directory is not owner-only')
    env = os.environ.copy()
    env.update({
        'EDISPLAY_BETA_DATA_DIR': str(root / 'data'),
        'EDISPLAY_ADMIN_TOKEN': private_key(root / 'admin-key'),
        'EDISPLAY_SCRIBE_BETA_DEVICE_KEY': private_key(root / 'device-key'),
        'EDISPLAY_CALENDAR_TOKEN_FILE': str(token_file),
        'EDISPLAY_CALENDAR_CLIENT_ID': client['client_id'],
        'EDISPLAY_CALENDAR_CLIENT_SECRET': client['client_secret'],
        'EDISPLAY_FOCUS_LOG_CALENDAR': os.environ.get('EDISPLAY_FOCUS_LOG_CALENDAR', ''),
    })
    return env


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--state', type=pathlib.Path, required=True)
    parser.add_argument('--oauth-directory', type=pathlib.Path, required=True)
    parser.add_argument('--binary', type=pathlib.Path, required=True)
    parser.add_argument('--sha256', required=True)
    parser.add_argument('--config', type=pathlib.Path, required=True)
    parser.add_argument('--listen', default='', help='HOST:PORT the server will bind (checked free before starting)')
    parser.add_argument('--start', action='store_true')
    args = parser.parse_args()
    os.umask(0o077)
    if hashlib.sha256(args.binary.read_bytes()).hexdigest() != args.sha256:
        raise ValueError('server artifact checksum mismatch')
    env = environment(args.state, args.oauth_directory / 'client.json', args.oauth_directory / 'calendar-token.json')
    print('Protected beta environment prepared; credentials withheld.')
    if not args.start:
        return
    if (args.binary.parent / 'server.pid').exists():
        raise ValueError('release already has a PID receipt; inspect before starting again')
    if not args.listen or ':' not in args.listen:
        raise ValueError('--listen HOST:PORT is required with --start')
    listen_host, _, listen_port = args.listen.rpartition(':')
    with socket.socket() as probe:
        probe.bind((listen_host, int(listen_port)))
    with (args.binary.parent / 'server.private.log').open('x') as log:
        process = subprocess.Popen(
            [str(args.binary), '-config', str(args.config)],
            env=env, stdin=subprocess.DEVNULL, stdout=log, stderr=log,
            start_new_session=True,
        )
    with (args.binary.parent / 'server.pid').open('x') as file:
        file.write(str(process.pid))
    print('Owned beta server PID:', process.pid)


if __name__ == '__main__':
    try:
        main()
    except Exception as error:
        print('Beta preparation failed:', type(error).__name__, file=sys.stderr)
        sys.exit(1)
