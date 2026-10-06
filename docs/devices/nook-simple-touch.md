# NOOK Simple Touch (BNRV300)

There is nothing to build for the Nook.
A community project already provides an Android app that speaks the TRMNL protocol and supports a self-hosted server.
This guide is about pointing it at edisplayd.

The research behind it is in [../research/nook-simple-touch.md](../research/nook-simple-touch.md).

> **Status: not tried on a real device.**
> The server side was tested with a simulated client that sends the same headers the app's source shows it sending.
> Items below marked "to verify" are things the app's source suggests but that need a real Nook to confirm.

## What you need

- A BNRV300 or BNRV350 that you are willing to root.
- The client app: <https://github.com/usetrmnl/trmnl-nook-simple-touch>.
- edisplayd reachable on your LAN.

## 1. Root the device

The client needs a rooted device.
Use the Phoenix Project, "phase 4" (the minimal rooted install), preferably the firmware 1.2.2 image `NST_Phase4_122.zip`, which is what the app is developed against.
Phases 1 to 3 are separate backups and are not required.
Instructions: <https://xdaforums.com/t/nst-g-the-phoenix-project.4673934/>.

Rooting replaces the device's software.
Take the backup the Phoenix Project offers before you start.

## 2. Install the app

Either:

- Use the web tool at <https://nooks.bpmct.net/manage/> in Chrome or Edge. It installs the app and applies the system settings over USB. Choose the self-hosted (BYOS) option under advanced settings.
- Or build and install it yourself from the repository, using its `tools/` adb scripts and the settings table in its README.

## 3. Configure edisplayd

Add the Nook to your config with a key you choose:

```yaml
devices:
  - id: study-nook
    mac: "AA:BB:CC:DD:EE:02"        # any value; you will type the same thing into the app
    profile: nook
    api_key: pick-something-long    # at least 8 characters
    refresh: 1800
    playlist: [home]
```

The app does not call `/api/setup`, so it cannot be given a key automatically.
You enter the same device ID and key by hand.

Give the Nook a portrait layout with a `variants: { nook: ... }` entry on its screens.
The profile renders 600x800.
`server/config.example.yaml` has one.

## 4. Point the app at the server

In the app's settings:

| Setting | Value |
|---|---|
| API URL | `http://<server-ip>:8080/api` |
| Device ID | the `mac` from your config |
| API key | the `api_key` from your config |

Notes:

- The URL includes `/api`. The app appends the rest itself and strips a duplicated `/api/api`.
- Use the server's IP address, not a `.local` name.
- The app only fetches over plain `http://` when its allow-HTTP option is on (to verify where this is exposed: the web tool, the settings screen, or the preferences file that `tools/prefs-xml.py` edits). Without it the app insists on HTTPS with a built-in public certificate bundle, which will not trust a LAN server.

## 5. Battery life

- Turn on **Sleep between updates** in the app, and set the Nook's screensaver to "TRMNL" with a 2 minute timeout. Hide the screensaver banner in Nook Touch Mod.
- Per the app's README this gives 30 or more days at a 30 minute refresh, against about 60 hours without sleep.
- `refresh` is the lever. 1800 is a sensible default for a Nook. Going below 900 costs battery quickly.

## How the server treats it

- Headers `ID`, `access-token`, `Percent-Charged` and `rssi` are read. `Percent-Charged` becomes `sensor.edisplay_study_nook_battery` directly.
- It receives an 8-bit grayscale PNG with 16 evenly spaced gray levels, 600x800.
- It sends no width or height, so the profile alone decides the image size. The app also accepts 800x480 landscape and rotates it, but edisplayd sends portrait.

## To verify on the device

- Whether the e-ink controller shows all 16 levels distinctly. If grays look muddy, the profile can be changed to `levels: 2` for crisp black and white.
- Whether refresh intervals under 5 minutes are honoured in deep sleep.
- Whether the app's TLS fails against a self-signed certificate. Plain HTTP on the LAN avoids the question.

## Troubleshooting

| Symptom | Check |
|---|---|
| App shows an error about the URL | The URL must end in `/api` and start with `http://`. Test it from a computer: `GET /api/display` with the same headers. |
| "Device not found" | Key or ID mismatch. The server answers 404 when the token is unknown, or when the ID is a valid MAC that differs from the one in the config. |
| The picture is rotated | The app expects portrait. Check that the device is on the `nook` profile (600x800). |
| Nothing changes | The playlist advances once per wake. With sleep on, a wake happens every `refresh` seconds. |
