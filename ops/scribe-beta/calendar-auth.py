#!/usr/bin/env python3
"""Authorise Google Calendar access once and install the credential on the server host.

  calendar-auth.py PATH/TO/client_secret.json

1. Builds server/cmd/calendar-auth and runs it here, on the machine with your browser.
2. It prints a consent URL. Open it signed in as GOOGLE_ACCOUNT and approve the Calendar scopes.
3. The token (mode 600) and the OAuth client file are copied to SCRIBE_BETA_OAUTH_DIR on the
   server host, where prepare-env.py picks them up. Nothing secret is printed.

Create the OAuth client in the Google Cloud console (APIs & Services > Credentials > OAuth client ID,
type Desktop app, with the Google Calendar API enabled) and download its JSON.
"""
import os
import pathlib
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import envfile  # noqa: E402

if len(sys.argv) != 2:
    sys.exit(__doc__)
client = pathlib.Path(sys.argv[1]).expanduser().resolve()
if not client.is_file():
    sys.exit(f'{client} not found')
cfg = envfile.load()
account, user, host, oauth = envfile.need(cfg, 'GOOGLE_ACCOUNT', 'EDISPLAY_SERVER_USER', 'EDISPLAY_SERVER_HOST', 'SCRIBE_BETA_OAUTH_DIR')
port = cfg.get('CALENDAR_AUTH_PORT', '8790')
os.umask(0o077)
with tempfile.TemporaryDirectory() as tmp:
    tmp = pathlib.Path(tmp)
    helper = tmp / 'calendar-auth'
    subprocess.run(['go', 'build', '-o', str(helper), './cmd/calendar-auth'], cwd=HERE.parents[1] / 'server', check=True)
    token = tmp / 'calendar-token.json'
    print(f'Running the helper; open the URL it prints in a browser signed in as {account}.', flush=True)
    subprocess.run([str(helper), '-credentials', str(client), '-out', str(token), '-account', account, '-port', port], check=True)
    if not token.is_file():
        sys.exit('No token was written.')
    ssh = ['ssh', '-o', 'BatchMode=yes', f'{user}@{host}']
    subprocess.run(ssh + [f'install -d -m 700 {oauth}'], check=True)
    for local, name in ((client, 'client.json'), (token, 'calendar-token.json')):
        subprocess.run(['scp', '-q', '-o', 'BatchMode=yes', str(local), f'{user}@{host}:{oauth}/{name}'], check=True)
    subprocess.run(ssh + [f'chmod 600 {oauth}/client.json {oauth}/calendar-token.json'], check=True)
print(f'Installed client.json and calendar-token.json in {oauth} on {host}.')
