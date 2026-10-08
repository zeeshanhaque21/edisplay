# Kindle dashboard calendar + Pomodoro adversarial review

Adversarial integration critic for the combined calendar/Pomodoro Scribe beta.
Fresh eyes, native client to real server to fake provider, then a verdict.

## Verdict

**DO-NOT-SHIP.**

The server side of the candidate is strong and the two prior blockers are genuinely fixed.
The native client, however, cannot deliver a real pointer tap to the server at all.
A real X pointer event at the client's own reported Start button center produces zero timer mutations, on a real XTest injection, against the real running server.
The shipped client attaches its tap handler to a `GtkImage` that owns no `GdkWindow`, so `button-press-event` never fires for a genuine pointer (or a physical touchscreen tap).
The existing client smoke test passes only because it calls the test backdoor `debugTap()` straight into `activateAt`, bypassing real event delivery.
That means the one hard gate the delivery plan names, one actual native pointer-driven sample against the authenticated server, is not met.

Everything below separates what I proved from what I could not.

## What was under test

- Assigned leased tree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse-delivery/.treehouse/edisplay-93c899/1/edisplay`
- Branch: `feat/scribe-calendar-timer-delivery`
- Checked HEAD: `908a730c106034eeac4c23c802e6029decfa55c8` (`feat(scribe): prepare isolated beta and explicit focus log provisioning`)
- HEAD parent chain: `d175a22` (combined server + native client) onto server `c5a037a`, client `37c8c45`.
- Delta `d175a22..908a730` (grep of `git diff --stat`): only `ops/scribe-beta/*`, `server/cmd/focus-log-setup/*`, and `server/internal/config/scribe_beta_template_test.go`.
  No change to any server API/timer/calendar handler and no change to the client source, so the UI and app gate verdict below applies to `908a730` unchanged.

New artifacts for this review live only under `.e2e-adversarial/` in the assigned tree.
No source file was edited, no commit, no merge, no lease return, no deploy.

## Harness

- Real server binary built from the assigned tree: `.e2e-adversarial/bin/edisplayd` (Go).
- Real fake Google Calendar transport over HTTP: `.e2e-adversarial/fake/fake_google.py` on `18812`.
- Real server on `18810`, wired to the fake via `interactive.calendar_api_base`.
- Synthetic `0600` credential at `.e2e-adversarial/state/calendar-token.json` (four scopes, future expiry).
- Synthetic device key `test-scribe-token`, allowlisted device id `scribe`.
- Fake Google keys calendars by the actual allowlist ids and mints `focus-log-calendar` on `POST /calendars`.
- Local mock HTTP only.
  No live Google, no Home Assistant, no external network, no SSH, no token read from any real credential, no private client-json read.

## BLOCKING: native pointer taps never reach the server

### Symptom

The native driver renders the dashboard, finds the real widgets, injects real `gdk_event_put` button press/release at the buttons' computed centers, and reports every button "clicked".
But the server saw **one** request during the whole interaction: the initial `GET /api/dashboard`.
Zero `POST /api/dashboard/timer`, zero calendar writes.
So Start, Pause, Resume, Stop did nothing on the server.

### Independent confirmation with real XTest input

To rule out a `gdk_event_put` artifact I used `xdotool` (XTest pointer injection, the closest thing to a physical tap available offscreen) against the actual client window.
The client's own report placed the Start center at `(870,28)`; the click went there twice.

```
Start center from client = (870,28)
== xdotool REAL pointer click #1 at (870,28) ==
== xdotool REAL pointer click #2 at (870,28) ==
```

New server requests in that window:

```
time=2026-10-06T18:00:15.265-07:00 level=INFO msg=request method=GET path=/api/dashboard status=200 ms=5
```

Only the initial dashboard fetch.
No timer mutation.
A real XTest pointer tap on the shipped client does not drive the server.

### Root cause, isolated

`scribe_client.cpp` creates `presenter_ = gtk_image_new()` and connects `button-press-event` / `button-release-event` to the `GtkImage`.
A `GtkImage` has no `GdkWindow` of its own by default, and `gtk_widget_add_events()` does not create one.
GTK only delivers a pointer event to the widget that owns the event window; here that window belongs to the toplevel, which has no `button-press-event` handler.
So `onPresenterPress` is never invoked for a genuine pointer.

Runtime probe on the real client:

```
SPIKE toplevel window=0x5555555ff240 has_window=1
SPIKE presenter=0x5555556368e0 has_window=0 gdk_window=0x5555555ff240 visible=1 mapped=1
SPIKE presenter real window = presenter's GdkWindow NULL? no
```

`presenter` `has_window=0`, and its `gdk_window` is the same pointer as the toplevel.
It has no window of its own.

### Fix isolation, three variants

A faithful mini-model of the presentation tree, real `gdk_event_put` at the button point.

```
A(windowless-image/handler-on-image): img has_window=0 same=yes  RESULT => NOT-REACHED
B(image-owns-window/handler-on-image): img has_window=1 same=no   RESULT => REACHED
C(handler-on-toplevel):                img has_window=0 same=yes  RESULT => REACHED
```

- Variant A is the shipped client's exact wiring and it is **NOT-REACHED**.
- Variant B (give the presenter its own window before realize, keep the handler on it) is **REACHED**.
- Variant C (attach the handler to the window-owning toplevel) is **REACHED**.

Cross-check on the real client: adding a `button-press-event` handler on the toplevel and forwarding the same real click into the presenter's own `activateAt` path did reach the server:

```
CP-HANDLER toplevel button-press at (841,28)
time=2026-10-06T17:54:30.448-07:00 level=INFO msg=request method=POST path=/api/dashboard/timer status=400 ms=0
```

So with a handler on the window-owning widget, the exact same real click drives a real server mutation.
The defect is precisely that the handler sits on a windowless widget.

### Why this blocks

- The delivery plan's minimal gate is "one actual native client pointer-driven sample against the actual authenticated server".
  This sample cannot exist while real taps do not route.
- The client render/build report claims "Start, Pause, Resume, Stop all reached via presenter taps".
  That validation was `debugTap`-based and does not exercise real event delivery, so the claim does not hold for a real pointer.
- On the real device the same GTK fact applies: a windowless child receives no pointer events, so a physical touchscreen tap would behave the same way.
  I could not confirm this on hardware because device SSH is unavailable (see Unverified), but the mechanism is GTK-level and display-independent.

### Required before ship

Either give the presenter its own input window before realization, or attach the pointer handler to the widget that owns the event window and forward into the existing `activateAt` path.
Then re-run one real-pointer sample end to end and require the server to log the timer mutations.

## Server F2 and F3: re-verified fixed at HEAD

Both prior blockers are genuinely resolved at `908a730`.
Exercised over real HTTP against the real server and the fake provider.

### F3, missing or empty request id is refused with zero external calls

Calendar event create is `POST /api/dashboard/calendar/events`.
With a valid allowlisted calendar and no `request_id`:

```
{"error":{"code":"invalid","message":"A non-empty request_id is required to change remote state."}}
HTTP 400
fake-google calls delta: 0
```

With `request_id` present but empty, same `400`.
The refusal happens before any provider call, confirmed by zero new lines in the fake Google log.

### F2, changed target under the same request id is a conflict, not a false success

Create with `request_id=RID` in the first allowlisted calendar:

```
HTTP 200
{"id":"ed0gcs9pj6fsbohr9479fcjafqlf667h1g40iel465ld8vvnnengl0","calendar_id":"<cal1>",...,"writable":true}
fake-google POST delta: 2
```

Same `request_id`, different allowlisted calendar:

```
{"error":{"code":"conflict","message":"Reload the latest state."}}
HTTP 409
fake-google POST delta on attack: 0
```

The operation key no longer includes the target, so a changed target with the same request id is a conflict and never lands a 200 in the wrong calendar, and never makes a remote call.
The create response also shows `"writable":true`, so the earlier worry about `writable:false` on the fake's owner role does not reproduce; the role string is accepted and written correctly.

## Coupled HTTP path: timer, durable store, outbox, restart

Not a component fixture: real server process, real store on disk, fake provider over HTTP.

- Timer state machine through real HTTP: settings, explicit start (no implicit start), pause, resume, idempotent duplicate resume (revision unchanged), stop, all `200` with revision threading.
- Server-side revision guard: a stale revision returns `409 conflict` ("Reload the latest state.").
- Durable focus ledger in `.e2e-adversarial/state/data/dashboard/scribe.json` after stop:

```
ledger: focus-1791333902-2db4065f Deep Work focused= 4 synced= True remote_ids= 2
ledger: focus-1791334492-2db4065f Deep Work focused= 60 synced= True remote_ids= 1
outbox: []
```

- The paused gap is excluded from the recorded intervals, and the record is persisted before any remote write (outbox).
- The outbox drained to the fake provider; fake Google received the focus events:

```
1 Deep Work focus-1791333902-2db4065f
2 Deep Work focus-1791333902-2db4065f
3 Deep Work focus-1791334492-2db4065f
```

- Focus Log resolution: `POST /calendars` (Ensure, fake mints `focus-log-calendar`), then events upserted to `/calendars/focus-log-calendar/events`.
- Fake Google request totals across the session included `3` focus-log event creates, `1` allowlist event create, `1` calendar create, and the expected calendarList and events reads.

### Restart survival

Stopped the real server (port free), relaunched the same binary and config, re-served the dashboard.

```
before md5: a417fdd46e168ba9408289a7aa3748bc
listener after stop:  (none)
new pid=31447
revision 6 timer completed Deep Work
after md5: a417fdd46e168ba9408289a7aa3748bc
```

The durable file is byte-identical across a full process restart and still serves the persisted state.
The focus log reconciler re-enabled on boot.

## Visual and input proof

- Real RAW capture of the presented window at the panel geometry, plus an independent ImageMagick X root grab (`xvfb_root.png`), both at `2480x1860`.
- All captures: exactly 16 gray levels `[0,17,34,51,68,85,102,119,136,153,170,187,204,221,238,255]`, zero non-gray pixels.

```
raw.png:         levels=16 nongray=0 -> PASS
xdotool_raw.png: levels=16 nongray=0 -> PASS
xvfb_root.png:   levels=16 nongray=0 -> PASS
```

- The gate is falsifiable: a synthetic negative control with 128 gray levels and 32768 colored pixels is rejected.

```
negative_control.png: distinct_gray=128 nongray_px=32768 -> REJECT
```

- The independent X root grab being palette-only is the strong form: the onscreen X surface itself carries no antialiased re-composite above the snapped presenter.
- Honest scope note: `snapPixbufToPalette` snaps the offscreen buffer before presentation, so the presenter path is palette by construction.
  The gate therefore proves the seam works and that nothing repaints above it, not that the raw GPU/compositor output would be palette in every other rendering path.

## Auth and credential hygiene

- Credential file `.e2e-adversarial/state/calendar-token.json` is mode `-rw-------` (0600).
- Four calendar scopes present, including `events.readonly`:

```
https://www.googleapis.com/auth/calendar.events.owned
https://www.googleapis.com/auth/calendar.calendarlist.readonly
https://www.googleapis.com/auth/calendar.app.created
https://www.googleapis.com/auth/calendar.events.readonly
```

- Token is a synthetic `Bearer` with a refresh token and a future expiry; account is the synthetic fake gmail identity, no `layla` alias.
- Device client config carries only `base_url`, `device_id`, `access_token`, `interactive`; no vendor OAuth credential on the device surface.
- Server authenticates the device key and enforces the calendar allowlist before any provider call.

## Regression suite

Run in the assigned tree.

- `go build ./...` clean (go1.27.1).
- `go test ./...` all packages `ok` (`api`, `calendar`, `config`, `dashboard`, `device`, `hass`, `render`, `scribe`, and the cmd packages).
- `go vet ./...` no output.
- `gofmt -l server/` no output.
- `git diff --check` no output.
- `kindle/tests/test_package.py` 2 tests OK.

## Findings by severity

### BLOCKING

- Native client real pointer taps do not reach `onPresenterPress`; the handler is on a windowless `GtkImage`.
  Real XTest tap at the client's own Start center produced zero timer mutations.
  Minimum fix is variant B or C above, followed by a real-pointer end-to-end sample.

### MEDIUM

- The timer endpoint (`POST /api/dashboard/timer`) does not call `requireRequestID`.
  A `start` with no `request_id` returned `200` and advanced the timer (revision 5 to 6, status `running`).
  Calendar, thermostat paths do enforce a non-empty request id.
  Timer idempotency then rests only on the revision guard plus `requestReplay` when an id is supplied; a missing id means no replay protection.
  This is a design difference rather than a confirmed double-mutation, and it is outside the calendar-scoped F2/F3 the candidate targeted, but it contradicts the "non-empty request_id for remote state" expectation and should be made explicit or enforced.

### LOW

- `focus_log_calendar` is declared in `server/internal/config/config.go` but is not read anywhere at `908a730`; the reconciler always auto-provisions.
  The explicit-pin behavior the delta introduces is not in this candidate.
  My coupled sample used the implicit path and the fake's minted `focus-log-calendar`, which stayed valid.

### INFORMATIONAL

- The 16-level gate is near-tautological for the presenter path because the client snaps before presenting; the independent X root grab is what makes it meaningful.

## Unverified and not claimed

- **No physical device proof.** Device SSH timed out from the host, so I cannot claim any behavior on real hardware, and I make no ARM claim from the x86 Xvfb run.
  The tap-routing defect is a GTK mechanism fact, but its hardware reproduction is unconfirmed here.
- **ARM package.** The stable client ARM package (`kindle/dist`, old slot 4) is not present in the pool or the primary checkout during this review, so I could not inspect its bytes, re-verify the raw-16 render, ASAN cleanliness, dual KUAL entries, or the isolated dashboard config.
  Those claims remain unverified by this session.
- **Live provider.** No live Google, Home Assistant, or network path was exercised, by design.
- **No operator code tested.** `ops/scribe-beta/*` and `cmd/focus-log-setup/*` from `908a730` are out of scope for this review and were not exercised.

## Exact reproduction

```
# build server + driver
cd .treehouse-delivery/.treehouse/edisplay-93c899/1/edisplay
go build -o .e2e-adversarial/bin/edisplayd ./server/cmd/edisplayd
docker run --rm -v "$PWD":/workspace -w /workspace edisplay-kindle-build:adv bash -lc '
  g++ -std=c++11 -O0 -g -w $(pkg-config --cflags gtk+-2.0 libcjson) \
    -o .e2e-adversarial/bin/adversary_driver .e2e-adversarial/driver/adversary_driver.cpp \
    $(pkg-config --libs gtk+-2.0 libcjson) -lpthread'

# run stack: fake google, server, native driver under Xvfb, real xdotool taps
docker run --rm --add-host host.docker.internal:host-gateway -v "$PWD":/workspace \
  -w /workspace edisplay-kindle-build:adv bash .e2e-adversarial/driver/run_xdotool.sh

# F2/F3 over real HTTP
curl ... -X POST .../api/dashboard/calendar/events   # see body cases above
```

Artifacts: `.e2e-adversarial/{driver,fake,logs,captures,state,bin}/`, report produced only under `.e2e-adversarial/`.
