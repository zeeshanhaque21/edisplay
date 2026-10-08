# Kindle dashboard server integration review (combined, independent critic)

Verdict: DO-NOT-MERGE for the combined server as it stands.

The combined tree is a genuine composition of the reviewed core and provider work, and every mechanical gate the coordinator ran passes on it.
Two real composition defects live in the one seam the coordinator's gates cannot reach, the untested `cmd/edisplayd` wiring path, so the standalone core and provider passes do not waive them.
One of the two makes the thermostat permanently unavailable in the exact configuration the example config documents.
The other makes a calendar create replay with changed content a false success instead of a conflict.

Reviewed tree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/1/edisplay`.
Branch `feat/scribe-dashboard`, HEAD `ad2d9be9023fbebbe8f35c4cefdc2d017f62e61c`.
Baseline `b02346f` (reviewed core `522b9e5` plus reviewed provider `70cfbce`), integration `44100aa`, formatting `1310ca5`, provider merge `73921ea`.
The native Kindle client branch `84be880` was not inspected, and no physical-client claim is made here.

## Severity-ranked findings

### F1 HIGH - the thermostat is never wired when only a climate entity is configured

`server/cmd/edisplayd/main.go:244` constructs the climate adapter with a nil calendar client:

    adapter, aerr := scribe.NewAdapter(nil, scribe.Options{Climate: climate, Loc: in.Loc})

`server/internal/scribe/adapter.go:85-87` hard-requires a non-nil calendar client:

    if cal == nil {
        return nil, errors.New("scribe: a calendar client is required")
    }

So `aerr != nil`, the branch logs "climate adapter could not be built; thermostat stays unavailable", and `thProvider` stays nil.
`SetProviders` then installs a nil thermostat, and every `/api/dashboard/thermostat` call is an honest 503 forever.
This is not a graceful degradation the user can work around at runtime: the climate adapter is never built, no matter what the HA entity reports.

Reachability is the documented default path, not an exotic case.
`server/config.example.yaml:38` sets `climate_entity: climate.thermostat` while the calendar credential block on lines 41-50 is commented out, so a user who follows the example exactly gets a dead thermostat.
The current real deployment state per the requirements doc is worse: the HA entity `climate.thermostat` is verified and configured, and "No Google credentials have been copied to moonscape", so calendar is unfitted and the climate-only branch is the live path.

Why the coordinator's gates missed it: `cmd/edisplayd/` has no test file at all, and the adapter's own tests always pass a non-nil calendar client, so `go test ./...`, `go vet`, `go build` and `gofmt -l` are all green on a broken runtime wiring.

Runnable proof (bounded untracked probe, since the seam has no test):

    cd server && go test -count=1 -run TestProbeThermostatReplayNoIdempotency -v ./internal/scribe/
    critic_probe_test.go:55: PROBE climate-only wiring FAILED exactly as main.go would: scribe: a calendar client is required

The adapter itself is capable of a climate-only build; only the constructor guard blocks it.
The guard is defensible for a calendar-less adapter that must still serve thermostat reads and writes, but main.go depends on the opposite behavior.

### F2 MEDIUM - a calendar create replay with different content is a false success, not a conflict

The contract requires that a reused request id with a different body be a conflict: "same request ID/body safe replay, different body 409" is an explicit durability gate.
The timer and tracker mutations satisfy this through the durable store fingerprint (`server/internal/dashboard/store.go:1061-1077`), and the HTTP layer proves it for the timer (`internal/api/dashboard_test.go:466-475`).

The calendar create path does not.
`server/internal/api/dashboard.go:536-549` accepts `request_id` into `calendarWriteRequest` and passes it through `writeRequestToCalendar` into `CalendarWrite`.
`server/internal/scribe/adapter.go:204-217` uses it only to derive a deterministic event id and, on a conflict, reads the existing event back and returns it:

    if in.ID != "" && errors.Is(err, calendar.ErrConflict) {
        existing, gerr := a.cal.GetEvent(ctx, req.CalendarID, in.ID)
        if gerr == nil {
            return eventToView(existing, true), nil
        }
    }

The result: a second create with the same `request_id` but a different `name`/`start`/`end` returns HTTP 200 with the FIRST event's content, silently discarding the caller's new intent.
There is no duplicate event, which is good, but there is also no conflict signal, so a client that lost an acknowledgment and then changed the draft will believe its new body was saved.

Runnable proof (bounded untracked probe against the real adapter over a fake Google):

    cd server && go test -count=1 -run TestProbeCreateRequestIDDifferentBody -v ./internal/scribe/
    PROBE create-diff-body: silent return id=edc43eudemg02ju3p7c0dt9s6ofdpks4rtrr9okfckjr5gh59getgg name="Alpha"
      (first id=edc43eudemg02ju3p7c0dt9s6ofdpks4rtrr9okfckjr5gh59getgg name="Alpha") inserts=1

The caller sent `name="Beta-DIFFERENT"` on the replay and received `name="Alpha"` with HTTP 200.
The same request id plus the same body is a safe idempotent replay and stays correct; only the changed-body reuse is misclassified.

### F3 MEDIUM - an ambiguous thermostat failure can be repeated by a client retry

`server/internal/api/dashboard.go:721-752` passes `request_id` into `ThermostatWrite`, but `server/internal/scribe/adapter.go:286-303` ignores it entirely:

    out, err := a.climate.Apply(ctx, hass.ClimateTarget{...})

There is no durable reservation and no response cache for thermostat Apply.
The deep HA client is disciplined about this: `internal/hass/climate.go:204-208` never repeats the service call after a transport error, so one Apply is one service write inside the provider.
But the gate is stated one level up: "ambiguous climate never blind repeated write".
If the client loses the response (or the server restarts) after the HA write succeeded, a client retry re-enters `thermostatApply`, the adapter applies again, and the HA service call is issued a second time.
The deep readback makes this visible rather than silently wrong, but it is a repeat the contract asks to prevent. The timer and tracker mutations already have the durable idempotency primitives to close this; the thermostat path does not use them.

### F4 LOW - ack records the calendar id, not the per-interval event id

`server/internal/scribe/reconciler.go:164` passes the Focus Log calendar id as the remote marker:

    if aerr := st.AckOutbox(item.ID, calID); aerr != nil {

`AckOutbox` stores it in `LedgerEntry.RemoteEventID` (`internal/dashboard/store.go:954-971`).
The field name and the contract's per-interval granularity suggest the intent was the remote event id (one per running interval), whereas this writes the same calendar id for every entry.
It is a diagnostic-fidelity loss, not a durability bug: ack still happens only after every interval is verified remote, and a retry is safe by the deterministic per-interval id.

### F5 LOW - `SetProviders` writes server provider fields without synchronization

`server/internal/api/dashboard.go:142-148` assigns `s.prov.cal` and `s.prov.th` with no lock, while `calendarSection`/`thermostatSection`/`calendarProviderOr503`/`thermostatProviderOr503` read them on request goroutines.
In production this is safe by ordering: `wireScribe` runs `SetProviders` synchronously in `main` before `srv.ListenAndServe` (`cmd/edisplayd/main.go:132,173`), and `go test -race ./...` is clean.
It is a latent data race only if a caller ever invokes `SetProviders` after the server is serving, which the doc comment ("call it after construction") discourages but the type system does not enforce.

## Composition gates that passed

Each of the following was checked against the combined tree, not against the standalone branches.

Runtime config off by default: `interactive.enabled` gates everything; with it false `InteractiveDeviceIDs` returns nil and `wireScribe` returns nil (`internal/api/dashboard.go:164-169`, `cmd/edisplayd/main.go:211-214`). `config.example.yaml` keeps the whole block commented and documents the calendar credential as the honest "not wired" state. Validation refuses a partial client id/secret pair and an out-of-range reconcile interval (`internal/config/config.go:405-412`), and refuses an empty or `Local` interactive timezone (`config.go:352-362`).

Credential handling: `LoadCalendarCredentials` reads a Calendar-only token file once, refuses a group/other-readable file (`credentials.go:140-149`), requires the exact three Calendar scopes (`credentials.go:151-167`), and matches an optional expected account (`credentials.go:95-97`). It never logs, returns or marshals the token; the token lives only in the oauth2 token source. `calendar.Client` puts the token in the `Authorization` header, and `calendar.StatusError.Error()` emits only method, path and a 200-char body snippet, so a provider error surfaced through `sanitizeErr` carries no credential. No request headers or token bodies are echoed to the device (`providerErr` writes fixed messages).

Existing HA client fixed climate entity: `wireScribe` binds the single `in.ClimateEntity` at construction (`main.go:243`), and the request body carries no entity id (`thermostatWriteRequest`, `dashboard.go:552-558`). No remote generic domain/service/entity override exists. `validateTarget` (`hass/climate.go:270-315`) rejects unsupported modes and wrongly-shaped setpoints against a fresh read, and `checkBounds` fails closed when the entity reports no usable limits and rejects NaN/Inf.

SetProviders consumed by read and write handlers: read uses `s.prov.cal`/`s.prov.th` in `calendarSection`/`thermostatSection` (`dashboard.go:353-394`); write uses `calendarProviderOr503`/`thermostatProviderOr503` (`dashboard.go:562-578`). A nil provider is an honest 503 for writes and an explicit unavailable section for reads, never a fabricated event or temperature.

Device-key and allowlist gating: `interactiveDevice` authenticates via `deviceFor` (device key only) and then requires `IsInteractiveDevice` (`dashboard.go:174-187`); an admin credential is never accepted in place of a device key. Denied targets are correct: a missing or wrong key is 401, a non-allowlisted key is 403, and a disallowed calendar id is 403 before any provider call (`dashboard.go:609,636,668,702`). These are asserted over real HTTP in `provider_routes_test.go` including the no-provider-call-on-403 proof.

Writability derived server-side: `CreateEvent`/`UpdateEvent`/`DeleteEvent` each re-derive `AccessRoleOf` freshly and refuse a `reader` with `ErrForbidden` before the mutation (`adapter.go:189-268`); the event view's `Writable` is stamped from that fresh role, never from the event's own `Event.Writable` (`adapter.go:307-320`). The read path reports a READER calendar as read-only.

Allowlist filtering server-side: the adapter builds its own allowlist from `Options.Calendars` (`adapter.go:88-97`), which `wireScribe` sets from `in.Calendars` (`main.go:231`), and the HTTP layer independently checks `cfg.CalendarAllowed` on all four calendar routes, so a client cannot reach an unconfigured calendar through either layer.

ETag and If-Match semantics: update requires a non-empty `etag` and sends it as `If-Match`; delete requires the `If-Match` header (`dashboard.go:672-675,706-710`), and `calendar.do` maps 412/409 to `ErrConflict` (`client.go:97-98`), which `providerErr` maps to 409 with the reload message. A stale ETag is a 409, and PATCH sends only the bounded fields so unrelated source fields are preserved.

All-day and timed bounds: `parseEventBounds` uses `2006-01-02` for all-day and RFC3339 for timed, requires end after start (`dashboard.go:771-790`), and `inputToWire` writes the all-day end as Google's exclusive end date (`client.go:451-454`).

Request-body limits and unknown fields: `dashboardState` wraps the body in `http.MaxBytesReader(w, r.Body, 32KiB)` and calls `DisallowUnknownFields` (`dashboard.go:217-231`), rejecting oversized and unknown-field bodies before provider dispatch.

Durability of the timer ledger: `mutate` deep-copies the state for rollback and persists atomically (`store.go:305-321,325-355`). Natural expiry banks exactly one ledger entry and one outbox item, closing the open interval at the stored deadline so a late tick or restart still records the same focused window (`store.go:366-418`). Pause closes the interval and banks nothing, so a paused gap is never a recorded interval.

Durable reservation before remote I/O: `finalizeFocusLocked` appends the ledger entry and enqueues the outbox item inside the same persisted mutation, so the record is durable before the reconciler ever runs (`store.go:399-418`). A failed persist rolls the whole mutation back and no provider call is made for that item.

Outbox ack after full verification: `reconcileDevice` reads `Outbox()` as a copy, runs `syncItem` with no lock held, and only calls `AckOutbox` when every interval returned verified remote (`reconciler.go:140-171`). `Upsert` reconciles a conflict by reading back the private correlation property and refuses a non-focus collision (`focuslog.go:166-200`), so a retry after an ambiguous timeout does not duplicate.

Focus Log provisioning: `Ensure` discovers by exact marker line before an exact-name match, trusts only a writable calendar, and creates a tagged secondary calendar otherwise (`focuslog.go:89-149`). The deterministic event id is `focus` + hex, inside Google's `a-v0-9` alphabet (`focuslog.go:52-63`), and the reconciler's per-interval segment id `outboxID@startUnix` hashes into that alphabet (`reconciler.go:216-218`).

R1 residual: `SnapshotWithError` rolls the in-memory state back on a failed read-triggered persist and rebuilds the view from the restored state via the new read-only `buildViewLocked`, so a GET never answers 200 with an unpersisted expiry (`store.go:623-650,450-479`); the `dashboardState` handler returns 503 on that error (`dashboard.go:301-308`). `TestExpiryPersistFailureRollsBack` proves the rollback and the exactly-once recovery.

Race and concurrency: `go test -race -count=1 ./...` is clean; the end-to-end sample runs the real adapter and reconciler over a real file-backed store; the store serializes concurrent intents with `s.mu`, revision checks and the request-id fingerprint, so two concurrent identical timer intents collapse to one write and two different intents resolve by stale-revision 409.

Honest unavailable sections: weather and picture are explicit unavailable placeholders even with providers wired (`dashboard.go:327-334`, asserted in `provider_routes_test.go:179-185`). Tracker counts stay nil and check-ins stay disabled until `tracker_check_ins` is explicitly true (`store.go:602-605`, `config.go:399-401`), and no initial counts or prompt time are seeded.

The representative end-to-end sample ran and passed on the combined tree: `go test -count=1 -run 'TestAdapterReconcilerEndToEnd|TestCredentialLoadingFailsClosed|TestProviderRoutes|TestDashboardSectionsAreHonest' -v ./internal/scribe/ ./internal/api/`, 8 tests across 2 packages.
It drives the real adapter and reconciler over the real calendar client and a real file-backed store against a fake Google that speaks the true wire shapes, and proves the two-interval pause/resume accounting, single outbox item with no device poll, one remote record per running interval, idempotent post-ack pass, restart without duplication or loss, calendar CRUD with ETags and a stale-ETag conflict, read-only and off-allowlist forbidden writes, exactly one HA service write with readback, and fail-closed credential refusal.

## Exact commands run from the assigned tree, server/

    go test -count=1 ./...              -> 193 passed in 12 packages
    go test -race -count=1 ./...        -> 193 passed in 12 packages
    go vet ./...                        -> clean
    go build ./...                      -> clean
    gofmt -l .                          -> clean (exit 0)
    git diff --check b02346f..HEAD       -> clean (exit 0)
    git status --short                  -> clean (probe removed)

All four gates pass and are consistent with the coordinator's receipt; none of them exercises `cmd/edisplayd`, which is where F1 and F3 live.

## Signatures the coordinator should hold fixed

`api.CalendarProvider` (`internal/api/dashboard.go:27-39`): `Events(ctx) (any, error)`, `Event(ctx, calendarID, eventID) (any, error)`, `CreateEvent(ctx, CalendarWrite) (any, error)`, `UpdateEvent(ctx, eventID, CalendarWrite) (any, error)`, `DeleteEvent(ctx, calendarID, eventID, etag) error`.
`api.ThermostatProvider` (`dashboard.go:41-46`): `Read(ctx) (any, error)`, `Apply(ctx, ThermostatWrite) (any, error)`.
`api.CalendarWrite`: `RequestID, CalendarID, Name, Description string; Start, End time.Time; AllDay bool; ETag string`.
`api.ThermostatWrite`: `RequestID, Mode string; Target, TargetLow, TargetHigh *float64`.
`scribe.NewAdapter(cal Calendar, opt Options) (*Adapter, error)` where `Options` is `Calendars []string; Climate Climate; Loc *time.Location; Now func() time.Time; AgendaDays int`.
`scribe.NewReconciler(src StoreSource, focus FocusWriter, opt ReconcilerOptions) (*Reconciler, error)`.
`calendar.EventInput` gained an `ID string` caller-supplied deterministic id, validated by `googleIDRe`/`maxGoogleIDLen` in `inputToWire`.
`dashboard.ErrForbidden` is the new sentinel mapped to HTTP 403.

## Unresolved gates (not tested, not claimed)

Weather and picture remain honest unavailable placeholders; no real configured source exists.
Tracker check-ins remain disabled by default; no initial counts or prompt time were seeded, and the counting rule is unconfirmed.
No live Google Calendar, Home Assistant, OAuth or secret-manager call was made; the token file in tests is an in-process fake and the Google server is a local fake.
Physical Scribe input, on-screen keyboard focus/insertion/dismissal, e-ink quality and the native client remain live acceptance gates; the client branch is unaccepted and was not inspected.
Runtime credential provisioning on moonscape, server-side OAuth with the minimum scopes, and Focus Log calendar creation against the real account remain operator steps.
The `calendar_api_base` override is documented test-only; production must leave it empty.
The device was not accessed, launched or inspected for this server-only review.
Pushes, PRs, merges, lease return and deployment were not performed, and no source or tracked test was modified.

## What was not tested

The `cmd/edisplayd` wiring path has no test and was not exercised beyond reading it; F1 and F3 were confirmed with bounded in-package probes against the real adapter, not through a fully started server binary.
A real restart of the server binary with a durable outbox was not run; restart durability is proven at the store seam in `TestAdapterReconcilerEndToEnd` phase 3.
Concurrent duplicate intents were reasoned from the store's lock and revision logic rather than hammered with a dedicated race test beyond the clean `-race ./...` suite.
