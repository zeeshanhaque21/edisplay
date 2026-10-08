# Calendar authorization and read verification

## Verified on 2026-10-06

The user supplied `/Users/zeeshanhaque/Downloads/client_secret_openmuse.json` and completed browser consent.
The file was transferred opaquely to moonscape without displaying its contents.
The existing `calendar-auth` helper passed its focused tests before cross-compilation for Linux ARM64.
The transferred helper's SHA-256 matched the local binary.
The helper ran independently of the existing edisplay service and verified the expected account `zhaque.mail@gmail.com` before writing a credential.
Its completion receipt reported exit 0 and a nonempty credential with mode 0600.
No credential value, authorization code or bearer header was displayed.

## Permissions

Consent granted `calendar.events.owned`, `calendar.calendarlist.readonly`, `calendar.app.created` and `calendar.events.readonly` under the Google API auth URI prefix.
The last scope was explicitly added to the consent request because the helper's default owned-event grant does not cover reader-only shared calendars.
The helper verified required grants and preserved the actual granted scope list.
Future provisioning should request the shared-calendar read grant directly instead of depending on an operator-adjusted consent URL.
The callback used `http://127.0.0.1:8790/callback` through a Mac-to-moonscape loopback SSH tunnel.
The tunnel was verified and closed after successful authorization and read checks.

## Selected calendar identities

| Dashboard label | Google calendar identifier | Verified access role | Real event-list read |
| --- | --- | --- | --- |
| Primary | `zhaque.mail@gmail.com` | owner | passed |
| Layla | `layla.ghaznavi@gmail.com` | owner | passed |
| Akkasuddin | `akkasuddin@gmail.com` | owner | passed |

The first name-based check stopped before event requests because Google returns account-email summaries, not the dashboard nicknames.
A bounded Calendar List metadata check established the real identifiers.
The corrected check selected exact identifiers and made one real, read-only event-list request per selected calendar, bounded to one item for the current America/Los_Angeles day.
All three returned successfully; event titles, descriptions and response bodies were not printed.
The current API reports owner access on all three selected calendars, superseding earlier discovery metadata.
The TripIt and holiday calendars were not selected or queried for events.

## Server-owned files

The protected directory is `/home/moonscape/docker/edisplay/oauth-20261006-1/`.
The OAuth client is `client.json` and the authorized runtime credential is `calendar-token.json`.
The directory is owner-only and both credential files were created with mode 0600.
The helper's completion receipt is `status.json`; raw helper diagnostics are private and must never be dumped into agent context.
The helper runner retains metadata-only status and never reports credential contents.
Local operator scripts and the cross-compiled helper are under the project's ignored `.treehouse/oauth-20261006/` directory.

## Remaining delivery boundaries

This proves Google authorization and selected-calendar read access, not deployment of the interactive dashboard.
The existing edisplay server configuration and running service were not modified or restarted.
No calendar or event was created, edited or deleted, and no Focus Log calendar was provisioned during these checks.
No thermostat setting changed and nothing was installed or launched on the Kindle.
The user authorized a limited calendar-and-Pomodoro device beta while further work continues.
Wire these credentials into that beta only with server-side mutation restrictions for still-unaccepted Calendar and thermostat replay paths.
Keep persistent local Pomodoro recording available while Focus Log provisioning and its live write smoke remain separate acceptance gates.
