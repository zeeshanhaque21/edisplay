# Calendar and Pomodoro delivery gate

The active goal is to wire Google Calendar and Pomodoro into the app, test the integrated flow with a fresh adversarial agent, and install the client on the Scribe.
The user confirmed that the previous package was installed through KUAL.
The existing extension path is `/mnt/us/extensions/edisplay-kindle/`.
Preserve the image-viewer entry and normal reading/notes behavior, back up the old package and configuration before replacing anything, and provide an explicit Calendar + Pomodoro launch option.
The user authorized incremental delivery without waiting indefinitely for grayscale polish; this does not waive honest rendering evidence, input safety or durable recording.

## Current owners and boundaries

- Server builder owns slot 1, branch `feat/scribe-dashboard`, and is correcting the two remaining proven replay defects plus shared-calendar read grant requirements.
- Native client builder owns slot 4, branch `feat/scribe-client`, and must supply a persistent local ARM package, not a container-ephemeral binary.
- Coordinator owns live credential handling, remote deployment, device backup and installation.
- A fresh adversarial agent must test the actual combined client/server candidate after the builders hand off immutable commits and artifacts.
- Core slot 2 and provider slot 3 are stable, previously accepted branches; do not overwrite or return their leases as part of this delivery.
- Canonical task documents remain in this main checkout; implementation and commits remain in leased feature trees.

## Google access evidence

Authorization and three real event-list read requests passed on moonscape.
Selected calendar IDs are `zhaque.mail@gmail.com`, `layla.ghaznavi@gmail.com` and `akkasuddin@gmail.com`.
The authorized credential includes the additional `calendar.events.readonly` grant as well as owned-event, Calendar List read and app-created-calendar grants.
Credentials are server-owned, mode 0600, under `/home/moonscape/docker/edisplay/oauth-20261006-1/`.
The Kindle receives only a device-scoped key, never the OAuth client, refresh token or shared server-admin credential.
Detailed receipts are in `docs/research/kindle-dashboard-calendar-authorization.md`.

## Minimal adversarial end-to-end gate

1. Run one actual native client pointer-driven sample against the actual authenticated server and fake Google transport before broad tests.
2. Verify primary, Layla and Akkasuddin reads, event detail text, timezone/date bounds and honest unavailable/error states.
3. Enter a focus name through the on-screen keyboard, change duration, start, pause, resume and finish a session.
4. Prove focused intervals exclude pauses, persist across client closure and server restart, and expire without requiring client polling or automatically starting another phase.
5. Exercise lost responses, concurrent retries, changed-body/changed-calendar reuse and missing request IDs through HTTP; prove no duplicate external mutation or false success.
6. Test keyboard Done versus explicit Start/Save, Cancel/navigation, exit during outstanding requests, and return to the prior reading context.
7. Inspect raw display captures honestly against the approved design; label any beta palette limitation rather than transforming screenshots to make the gate pass.
8. Verify the persistent local package's ARM architecture, checksum, KUAL entry/argument behavior and absence of server credentials.
9. Repeat a bounded read-only real-calendar sample against the deployed beta before installing the client.
10. Back up and checksum the prior KUAL package/configuration, install the tested package, and validate launch, live agenda, timer persistence, touch keyboard and exit on the device.

Adversarial calendar-write tests use fake providers and must not modify unrelated real appointments.
Focus Log provisioning and any live write smoke must be explicitly bounded to a dedicated log calendar, with permission for the specific operation established before performing it.
Nest, unconfirmed trackers, weather and picture work are not reasons to delay this requested calendar/timer delivery.

## Deployment preservation

The existing edisplay container still publishes port 8096 and binds `/home/moonscape/docker/edisplay/data` plus `/home/moonscape/docker/edisplay/config.yaml`.
Leave that service and its Wemos configuration untouched while preparing an isolated beta with separate state and a device-scoped credential.
Port 8098 was occupied during the readiness probe; do not assume it belongs to this task or stop it.
Port 8099 was available during the probe and must be rechecked immediately before use.
Do not inspect Docker environment values or dump protected configuration to discover credentials.

The latest read-only Kindle SSH attempt timed out before any package inspection or change.
Earlier empty-password authentication on port 2222 succeeded, so this is a new reachability issue, not evidence that a password must be obtained.
The user has been asked to keep the Scribe awake and connected to Wi-Fi for installation.
No backup, package replacement, live calendar write, service restart or client installation has yet occurred for this delivery goal.
