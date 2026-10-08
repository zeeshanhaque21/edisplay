# Isolated calendar and Pomodoro beta preparation

The delivery candidate has its own Treehouse lease in `.treehouse-delivery/.treehouse/edisplay-93c899/1/edisplay` on `feat/scribe-calendar-timer-delivery`.
The server baseline is `c5a037a`; the native client branch through `37c8c45` was merged into this candidate without modifying the builders' original trees.
The server builder is still finishing its separate branch and must hand off a stable commit before the final release merge.
The native builder supplied a persistent ARM hard-float package under its original slot 4 `kindle/dist/` directory.
The fresh adversarial agent owns only new probe files under the candidate's `.e2e-adversarial/` directory and its canonical review report.
It is explicitly required to test actual native pointer input through the real authenticated server and fake Google transport, not merely repeat the two component suites.

## Operator-owned files

- `ops/scribe-beta/config.yaml` binds only `192.168.68.119:8099` and uses a separate data directory.
- The template allows one explicit interactive device, disables public auto-registration, selects the three verified Google calendar IDs and uses America/Los_Angeles.
- Home Assistant demo data and telemetry are disabled; no climate entity or unconfirmed tracker controls are configured.
- `ops/scribe-beta/prepare-env.py` loads the protected OAuth client only inside the server-side operator process and never reports its contents.
- The script creates distinct owner-only admin and device keys, verifies the supplied binary checksum, checks the port before starting, records a generation-specific PID and keeps raw server logs private.
- The existing edisplay container on port 8096, its configuration, its data and the Wemos remain untouched.

## Representative checks completed

`python3 ops/scribe-beta/test_prepare_env.py` passed four tests for owner-only key creation, stable reuse, public-file/symlink rejection, empty-key rejection and separate fake admin/device credentials.
`go test -count=1 -run TestScribeBetaDeploymentTemplate ./internal/config` passed through the actual config loader with fake environment values and no network requests.
That test validates LAN binding, explicit allowlisting, disabled auto-registration/optional controls, separate admin/device credentials, the three-calendar selection, the timezone and the 2480 by 1860 16-level render profile.
No live beta process has yet been started by this preparation.
No live Calendar write or Kindle package modification occurred.

## Device reachability

The new read-only `uname -m` attempt again timed out reaching `192.168.68.133:2222`.
Earlier empty-password access succeeded; the current issue is reachability rather than a proven authentication change.
Installation and physical validation still require the Scribe to be awake with Wi-Fi and the SSH service reachable.
The user has already been asked to keep it awake for the installation phase.
Meaningful integration and adversarial test work continues while this physical gate is unavailable.
