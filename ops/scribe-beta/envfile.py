"""Tiny .env loader shared by the deploy scripts (standard library only).

Settings come from the process environment first, then from the first .env file found:
  1. $EDISPLAY_ENV_FILE
  2. <repo root>/.env
  3. <main checkout>/.env   (so a git worktree can use the .env of the primary checkout)
Everything personal (hosts, addresses, accounts, places) lives there and never in the repo.
See .env.example for every variable.
"""
import os
import pathlib
import subprocess

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]


def env_file():
    candidates = []
    if os.environ.get('EDISPLAY_ENV_FILE'):
        candidates.append(pathlib.Path(os.environ['EDISPLAY_ENV_FILE']))
    candidates.append(REPO / '.env')
    try:
        common = subprocess.run(
            ['git', '-C', str(HERE), 'rev-parse', '--path-format=absolute', '--git-common-dir'],
            capture_output=True, text=True, timeout=10).stdout.strip()
        if common:
            candidates.append(pathlib.Path(common).parent / '.env')
    except (OSError, subprocess.SubprocessError):
        pass
    for path in candidates:
        if path.is_file():
            return path
    return None


def parse(text):
    """KEY=value lines. Values may be quoted; an unquoted value ends at ' #'. No expansion."""
    values = {}
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith('#') or '=' not in line:
            continue
        key, _, value = line.partition('=')
        key = key.strip()
        if key.startswith('export '):
            key = key[len('export '):].strip()
        value = value.strip()
        if value[:1] in ('"', "'") and value.endswith(value[:1]) and len(value) >= 2:
            value = value[1:-1]
        elif ' #' in value:
            value = value.split(' #', 1)[0].rstrip()
        values[key] = value
    return values


def load():
    """The .env values overlaid by the process environment."""
    values = {}
    path = env_file()
    if path:
        values.update(parse(path.read_text()))
    values.update({k: v for k, v in os.environ.items() if k in values or k.startswith(('EDISPLAY_', 'SCRIBE_'))})
    return values


def need(values, *names):
    missing = [n for n in names if not values.get(n)]
    if missing:
        raise SystemExit('Missing in .env: ' + ', '.join(missing) + '  (see .env.example)')
    return [values[n] for n in names]
