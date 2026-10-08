# Device startup regression and installation receipt

The user reported a blank screen after launching the new dashboard through KUAL.
An unprocessed Scribe framebuffer capture reproduced a white application area with the system status bar still visible.
Two dashboard processes were present because the coordinator had launched one through SSH and the user launched another through KUAL.
Neither process's existence proved successful display.

## Proven startup defect

The constructor created and attached the presenter `GtkImage` but never called `gtk_widget_show` on that child.
Production startup called `gtk_widget_show(window)` only.
Previous desktop drivers called `gtk_widget_show_all(window)` themselves, concealing the missing production operation.
The new `kindle/tests/production_startup.cpp` follows the production constructor, window-show and start sequence without showing children on the application's behalf.
Before the repair it failed with `production presenter is hidden` and exit 134.
After the one-line presenter-show repair it passed and counted 23,256 dark pixels in the displayed settings screen.
The genuine XTest pointer regression also passed against the actual HTTP server after this repair.

## Installed replacement

The persistent cross-compiled ARM hard-float binary was installed at `/mnt/us/extensions/edisplay-kindle/bin/edisplay-kindle`.
Its host and device SHA-256 are `869925116d35db0877c5e8af812b99e423ebe7796de582219a12d5a872afb967`.
The old blank dashboard processes were identified by exact executable and command line before termination.
No backup was taken, following the user's explicit instruction.
Existing settings and data were retained.
The menu now contains an explicit `edisplay Kindle` submenu rather than relying on the XML extension name to create a group.
The installed menu was read back from the device; actual KUAL screen appearance is not claimed from that file verification alone.

## Connected server

The isolated beta remains on LAN port 8099 with separate state and a device-scoped dashboard configuration on the Kindle.
The existing port 8096 service was not modified.
A live runtime defect also surfaced: the OAuth token source inherited the short startup context that was immediately cancelled.
The repair separates token refresh lifetime from startup cancellation and gives refresh HTTP requests a 15-second bound.
`TestCalendarRefreshSurvivesCancelledStartupContext` passed using an expired fake credential and a fake OAuth endpoint after cancellation.
The repaired live beta read check returned calendar status `ok`, three calendars and 58 events without printing event contents or credentials.

## Physical validation remains open

After the replacement was launched through SSH, the subsequent raw physical capture showed KOReader's SSH-settings screen, not the dashboard.
That capture cannot be counted as successful dashboard display.
The coordinator stopped the exact owned test dashboard process, leaving no extra test instance to obscure a normal KUAL launch.
The temporary sleep-prevention setting was restored from 1 to its original value of 0.
The remaining check is a normal launch from KUAL with KOReader closed, followed by inspection of the actual dashboard framebuffer and touch behavior.
The goal was previously cancelled and was not reopened or marked complete.
