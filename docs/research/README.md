# Research

Evidence gathered before and during the build, one note per question.
Each note cites its sources and marks anything it could not verify as UNVERIFIED.

| Note | Answers |
|---|---|
| [trmnl-byos-protocol.md](trmnl-byos-protocol.md) | What a TRMNL-compatible server must implement: endpoints, headers, response fields. |
| [existing-byos-servers.md](existing-byos-servers.md) | Whether a suitable server already exists (no), and which protocol traps others documented. |
| [nook-simple-touch.md](nook-simple-touch.md) | How the community NOOK client talks to a server, from its source code. |
| [mcu-hardware.md](mcu-hardware.md) | The hardware inventory, the WeAct panel, wiring defaults, and why the server owns rendering. |
| [firmware-libraries.md](firmware-libraries.md) | GxEPD2, WiFiManager, deep sleep and HTTP details for ESP32-S3 and ESP8266, with source-level evidence. |
| [epaper-rendering.md](epaper-rendering.md) | 1-bit text legibility, dithering, byte packing and encoders, 16-level gray, rendering speed. |
| [home-assistant-integration.md](home-assistant-integration.md) | The Home Assistant REST API, auth, telemetry write-back, and the traps in each. |

## How to read them

Some notes were written by research subagents and then reviewed against each other and against the code.
Where a review changed a conclusion, the note ends with a section called "Lead review notes" saying what changed and why.
Read those sections first: they are the corrections.

## Corrections made after review

- `epaper-rendering.md`: the gamma 16-level palette was rejected in favour of evenly spaced levels, and the 12-byte BMP header was replaced with the 40-byte one that matches TRMNL's reference file size.
- `mcu-hardware.md`: the ESP8266 deep sleep limit is about 71 minutes, not 3.5 hours. A BOOT-button design was replaced after finding it would trigger the ROM download mode.
- The WiFiManager `WiFi.mode()` panic in `firmware-libraries.md` was found after the first firmware draft had already hit it, and the code was fixed.
