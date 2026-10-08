#!/usr/bin/env python3
"""Fail if a value from your private .env appears in any git-tracked file.

  python3 ops/check_private_data.py           report files (exit 1 if any)
  python3 ops/check_private_data.py --list    print the terms being searched for

The terms come from your .env: hosts, addresses, accounts, paths and places,
plus PRIVACY_CHECK_EXTRA (comma separated names or words you never want committed).
Run it before pushing. It reads .env, so it only works where your real .env exists.
"""
import pathlib
import re
import subprocess
import sys

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parent
sys.path.insert(0, str(HERE / 'scribe-beta'))
import envfile  # noqa: E402

PRIVATE_KEYS = (
    'EDISPLAY_SERVER_USER', 'EDISPLAY_SERVER_HOST', 'EDISPLAY_BASE_URL', 'GOOGLE_ACCOUNT', 'CALENDARS',
    'FOCUS_LOG_CALENDAR', 'WEATHER_LABEL', 'WEATHER_LATITUDE', 'WEATHER_LONGITUDE',
    'HASS_URL', 'HASS_CLIMATE_ENTITY', 'SCRIBE_BETA_BASE_DIR', 'SCRIBE_BETA_OAUTH_DIR', 'SCRIBE_BETA_LISTEN',
    'SCRIBE_BETA_BASE_URL', 'SCRIBE_SERVER_URL', 'SCRIBE_SSH_HOST', 'SCRIBE_SSH_HOSTKEY', 'SCRIBE_HIDDEN_CALENDARS',
    'KINDLE_XTOOLS', 'HASS_TOKEN',
)
IGNORE = {'http', 'https', 'socks5h', 'localhost', 'docker', 'edisplay', 'scribe-beta', 'climate.thermostat',
          'scribe', 'home', 'id', 'name', 'initial_days'}
WORD = re.compile(r'[A-Za-z0-9@._:/\-]{5,}')


def terms(values):
    found = set()
    for key in PRIVATE_KEYS:
        value = values.get(key, '')
        for word in WORD.findall(value):
            found.add(word.strip('./:'))
            if re.fullmatch(r'-[0-9]+\.[0-9]+', word):
                found.add(word[1:])
    for extra in values.get('PRIVACY_CHECK_EXTRA', '').split(','):
        if extra.strip():
            found.add(extra.strip())
    out = set()
    for t in found:
        t = t.strip()
        if len(t) >= 4 and t.lower() not in IGNORE and not re.fullmatch(r'[0-9.\-]+', t):
            out.add(t)
        elif re.fullmatch(r'[0-9]+\.[0-9]+', t) and len(t) >= 6:  # coordinates
            out.add(t)
    return sorted(out, key=str.lower)


def main():
    values = envfile.load()
    if not envfile.env_file():
        sys.exit('No .env found: nothing to check against.')
    search = terms(values)
    if '--list' in sys.argv:
        print('\n'.join(search))
        return
    bad = {}
    for term in search:
        p = subprocess.run(['git', 'grep', '-I', '-i', '-n', '-F', '-w', '-e', term, '--', '.', ':!.env'], cwd=REPO,
                           capture_output=True, text=True)
        for line in p.stdout.splitlines():
            path = line.split(':', 1)[0]
            bad.setdefault(path, set()).add(term)
    for path, hits in sorted(bad.items()):
        print(f'{path}: {", ".join(sorted(hits))}')
    print(f'{len(bad)} tracked file(s) contain private values ({len(search)} terms checked).')
    sys.exit(1 if bad else 0)


if __name__ == '__main__':
    main()
