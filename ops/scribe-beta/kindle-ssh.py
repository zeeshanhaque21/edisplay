#!/usr/bin/env python3
"""Bounded SSH/SCP transport to a jailbroken Kindle whose root account has an empty password.

  kindle-ssh.py ssh COMMAND
  kindle-ssh.py scp SOURCE DESTINATION     (use scp -O: the Kindle has no sftp server)

The target comes from .env (SCRIBE_SSH_HOST, SCRIBE_SSH_PORT, SCRIBE_SSH_HOSTKEY). The host key
is pinned (StrictHostKeyChecking=yes): add it once with `ssh-keyscan -p PORT HOST`, then rewrite
the host field to the HostKeyAlias in ~/.ssh/known_hosts.
"""
import os
import pathlib
import pty
import select
import signal
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import envfile  # noqa: E402

if len(sys.argv) < 2 or sys.argv[1] not in ('ssh', 'scp'):
    sys.exit('Usage: kindle-ssh.py ssh COMMAND | scp SOURCE DESTINATION')
mode = sys.argv[1]
cfg = envfile.load()
host, port = envfile.need(cfg, 'SCRIBE_SSH_HOST', 'SCRIBE_SSH_PORT')
hostkey = cfg.get('SCRIBE_SSH_HOSTKEY') or f'[{host}]:{port}'
args = [mode, '-o', 'ConnectTimeout=8',
        '-o', 'StrictHostKeyChecking=yes', '-o', 'HostKeyAlias=' + hostkey,
        '-o', 'PreferredAuthentications=password,keyboard-interactive',
        '-o', 'PubkeyAuthentication=no', '-o', 'NumberOfPasswordPrompts=1',
        '-p' if mode == 'ssh' else '-P', port]
if mode == 'ssh':
    args += ['root@' + host, *sys.argv[2:]]
else:
    args += sys.argv[2:]
pid, fd = pty.fork()
if pid == 0:
    os.execvp(args[0], args)
raw = bytearray()
sent = False
status = None
deadline = time.monotonic() + 60
try:
    while time.monotonic() < deadline:
        ready, _, _ = select.select([fd], [], [], 0.25)
        if ready:
            try:
                chunk = os.read(fd, 8192)
            except OSError:
                break
            if not chunk:
                break
            raw.extend(chunk)
            if not sent and b'password:' in raw.lower():
                os.write(fd, b'\n')
                sent = True
        try:
            ended, value = os.waitpid(pid, os.WNOHANG)
        except ChildProcessError:
            break
        if ended:
            status = value
            break
finally:
    if status is None:
        try:
            ended, value = os.waitpid(pid, os.WNOHANG)
            if ended:
                status = value
            else:
                if os.getpgid(pid) == pid:
                    os.killpg(pid, signal.SIGTERM)
                _, status = os.waitpid(pid, 0)
        except (ChildProcessError, ProcessLookupError):
            status = 0
    os.close(fd)
print(raw.decode(errors='replace').strip())
sys.exit(os.waitstatus_to_exitcode(status) if status is not None else 1)
