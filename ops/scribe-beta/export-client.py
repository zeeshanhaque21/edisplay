#!/usr/bin/env python3
"""Export only the device-scoped credential for an explicit Kindle install."""
import os
import pathlib
import sys

state = pathlib.Path(sys.argv[1])
target = state / 'config.dashboard.ini'
keyfile = state / 'device-key'
if keyfile.is_symlink() or keyfile.stat().st_mode & 0o077:
    raise SystemExit('Device credential permissions rejected.')
key = keyfile.read_text().strip()
if len(key) < 32 or any(char.isspace() for char in key):
    raise SystemExit('Device credential rejected.')
fd = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'w') as file:
    file.write('base_url=http://192.168.68.119:8099/api\n')
    file.write('device_id=scribe-beta\ninteractive=true\n')
    file.write('access_token=' + key + '\napi_key=' + key + '\n')
    file.flush()
    os.fsync(file.fileno())
print('Device-only dashboard configuration exported; values withheld.')
