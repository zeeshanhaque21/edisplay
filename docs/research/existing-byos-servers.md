# Existing BYOS servers: what already exists before we build ours

Research date: 2026-10-05.
Author: research subagent. Scope: third party survey only, no code written.

Start point was the official Implementations matrix at <https://docs.trmnl.com/go/diy/byos.md>, which lists six supported implementations.
From there I opened each repository on GitHub, read the README plus the source of the device-facing endpoints, and widened the net to community Go, Rust, Python, Node and PHP projects plus every Home Assistant integration or add-on I could find.

Star counts and dates come from the GitHub REST API `/repos/{owner}/{repo}` on 2026-10-05, where "pushed_at" is what I report as "last push".
"pushed_at" is not exactly "last commit date" (it moves on pushes and some automated activity), so treat it as an upper bound.
Anything I could not confirm from source is marked UNVERIFIED.

## The official matrix (six implementations)

Per <https://docs.trmnl.com/go/diy/byos.md>, the supported list is: Terminus (Ruby/Hanami), LaraPaper (PHP/Laravel), Inker (JavaScript), BYOS Next.js (JavaScript/Next.js), BYOS FastAPI (Python/FastAPI), BYOS Django (Python/Django), BYOS Phoenix (Elixir/Phoenix).
The docs list seven rows, and I count the same seven.

The docs page states the goal is not BYOS parity with the hosted solution, and that there are trade-offs either way.
Notably, the official matrix contains no Go and no Rust implementation at all, even though the community has produced several.

Official matrix feature columns, as rendered on that page: Dashboard, Auto-Provisioning, Devices, JSON Data API, Image Previews, Playlists, Plugins, Recipes, Sensors, Docker, Test Suite, Maintained, Semantic Versioning.

Notable entries in that matrix:
- Terminus is green across every column including Test Suite, Maintained and Semantic Versioning.
- BYOS FastAPI is red for Devices, Recipes, Sensors, Docker, Test Suite and SemVer.
- BYOS Django is red for Dashboard, Auto-Provisioning, Image Previews, Plugins, Recipes, Sensors, SemVer.
- BYOS Phoenix is red for Dashboard, Auto-Provisioning, Plugins, Recipes, Sensors, Docker, SemVer.

## Reference implementation: usetrmnl/terminus

- Language: Ruby on Hanami.
- Stars: 735. License: MIT. Last push: 2026-10-05.
- URL: <https://github.com/usetrmnl/terminus>

Stack, from <https://github.com/usetrmnl/terminus/blob/main/README.adoc> and the Gemfile.
Hanami, Puma, Postgres, Valkey (or Redis/Dragonfly), Sidekiq for workers, Rodauth for auth, htmx for UI, esbuild for assets, ImageMagick via `mini_magick ~> 5.2`, and `ferrum ~> 0.17` for headless Chrome.
Ferrum is the screen renderer: Chrome screenshots the HTML, ImageMagick converts and dithers.
Chrome is listed as optional in the README only for development, but the production image path uses it for screen generation.

Footprint: there is no published RAM or footprint figure for Terminus that I found. UNVERIFIED.
What can be said from the stack: it is a multi-process deployment (web plus Sidekiq worker) with Postgres and Valkey as separate services, so it is not a single binary and not small.
FERRUM_DEFAULT_TIMEOUT defaults to 30 seconds and FERRUM_PROCESS_TIMEOUT to 15, both documented at <https://github.com/usetrmnl/terminus/blob/main/doc/configuration.adoc>.

Rendering pipeline: Ferrum screenshots the TRMNL Framework HTML at the model's resolution, then ImageMagick handles palette mapping.
`usetrmnl/image_processing` (<https://github.com/usetrmnl/image_processing>) is the shared wrapper: "Provides higher-level image processing helpers... process images with either ImageMagick/GraphicsMagick or libvips", and it notes libvips is "often multiple times faster than ImageMagick".
Terminus's own doc links ImageMagick Geometry directly in <https://github.com/usetrmnl/terminus/blob/main/doc/api.adoc>.

Auth model: two independent systems.
Device auth is by the `ID` header (MAC) and `Access-Token` header, and every device-facing action declares `def authorize(*) = nil`, meaning no session auth on `/api/display`, `/api/setup`, `/api/log`.
Admin auth is Rodauth sessions with JWT bearer tokens for the server-side JSON API, documented at <https://github.com/usetrmnl/terminus/blob/main/doc/api.adoc>.

Multi-resolution: supported via a Models table, and the model name arrives in the `Model` header and is mapped through a translation table at <https://github.com/usetrmnl/terminus/blob/main/app/aspects/firmware/headers/transformers/model_name.rb>.
That map is worth copying verbatim; the observed pairs are `og` to `og_plus`, `og_gen2` to `og_plus`, `x` to `v2`, `paper_s3` to `m5_paper_s3`, `reterminal_e1001` to `seeed_e1001`, `reterminal_e1002` to `seeed_e1002`, `reterminal_e1003` to `seeed_e1003`, `seeed_esp32c3` to `seeed_e1001`, `seeed_esp32s3` to `seeed_e1002`, `xiao_epaper_display` to `og_plus`, `xteink_x4` to `xteink_x4`, with fallback `og_plus`.

Playlists: yes, and it is the reference implementation of the model. Screens, playlists and playlist items all have CRUD actions under `app/actions/`.
Playlist scheduling detail comes from Kuroshiro's comparison table (see below): "Playlist model: weekday/date windows, skip-if-stale TTL, device-grouped playlists".
Screen advancement on button press is in <https://github.com/usetrmnl/terminus/blob/main/app/aspects/screens/interrupter.rb>: a `trigger == "button"` request with `device.command` set to `identify`, `screen_first`, `screen_backward` or `screen_last` jumps the playlist, otherwise it sleeps or advances forward.
The trigger itself arrives in a `Update-Source` header (`HTTP_UPDATE_SOURCE` in the schema), not in the JSON body.

Mirroring: supported via the `SCREEN_SYNCHRONIZER` job, described as "Enables/disables device proxied screen synchronization", plus a `☁️ Proxy` toggle per device in the UI, per the LaraPaper README's mirroring section and Terminus's jobs doc.

Device registration: setup is auto-provisioning. `/api/setup` looks up the model by `Model` header name, provisions a device keyed on MAC, and returns the payload. Once provisioned, later `/api/setup` calls are ignored, per <https://github.com/usetrmnl/terminus/blob/main/doc/api.adoc>.
A deleted device is re-provisioned automatically on its next `/api/display`, per <https://github.com/usetrmnl/terminus/blob/main/doc/devices.adoc>.

Rate limiting: Rack Attack is the first middleware (`use Rack::Attack` in `config/routes.rb`), configured with `RACK_ATTACK_ALLOWED_SUBNETS`, defaulting to `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `127.0.0.1`, `::1`.
I did not find a per-device request throttle in Terminus's configuration doc. UNVERIFIED whether Terminus rate limits `/api/display` the way the hosted server does.

Background jobs worth copying: firmware sync every 6 hours, fonts once a day, models and palettes once a day, hosted Raspberry Pi sensor data every minute, all in Sidekiq, per <https://github.com/usetrmnl/terminus/blob/main/doc/jobs.adoc>.

Image caching: filename carries a timestamp (`screen.image_name_with_timestamp`) on success, but the error path uses `screen.image_name` without one.

Firmware quirks Terminus documents: TRMNL OG (B/W/R/Y) and XTEINK X3/X4 "Requires Firmware 1.8.16 (or higher)", and you should disable automatic firmware updates once provisioned "or you'll be stuck with a loading screen only showing the TRMNL logo", per <https://github.com/usetrmnl/terminus/blob/main/doc/devices.adoc>.
CrowPanel ESP32 4.2inch, Lilygo T5 E-Paper S3 Pro and Waveshare ESP32-S3 ePaper dev board are all listed as not supported.

## PHP: usetrmnl/larapaper

- Language: PHP 8.4 on Laravel.
- Stars: 428. License: MIT. Last push: 2026-10-05.
- URL: <https://github.com/usetrmnl/larapaper>

Rendering: headless Chromium. Browsershot with `puppeteer` is in the requirements, and the README says "screen rendering runs a headless Chromium" with "Raspberry Pi 4 or 5 recommended".
Multi-arch Docker images run on x86-64 and 64-bit ARM.

Device coverage, from the README feature list: TRMNL OG (1-bit and 2-bit, BRWY), TRMNL X, reTerminal E1001 monochrome, custom ESP32 with TRMNL firmware, and Nook via <https://github.com/usetrmnl/trmnl-nook>.
This is the only official implementation that names Nook explicitly.

Device routes, from `routes/api.php` at <https://github.com/usetrmnl/larapaper/blob/main/routes/api.php>: `GET /display`, `GET /setup`, `POST /log`, `POST /screens`, `GET /current_screen`.
The user-facing API is separate and behind Sanctum bearer auth, so the split between header-authenticated device routes and token-authenticated admin routes is the same shape Terminus uses.

Home Assistant: supported as a plugin/recipe target, listed in the README environment section. Several community Blade recipes exist for it (`unverbraucht/trmnl-home-assistant-calendar`, `unverbraucht/trmnl-laravel-ha-todos`).

Pitfall in its own README: never use `docker compose down -v` to update, because `-v` deletes all volumes.

## TypeScript: usetrmnl/byos_next

- Stars: 96. License: MIT. Last push: 2026-07-02.
- URL: <https://github.com/usetrmnl/byos_next>

Rendering is pluggable and this is the most interesting design decision on the JS side.
Three renderers: `takumi` (default, fast Rust-backed Satori-compatible renderer), `satori` (original Vercel Satori), and `browser` (headless Chrome via `puppeteer-core`, "required for full TRMNL Framework UI components and pixel-perfect parity with the official cloud").
Rendering is described as "Takumi/Satori with model-driven image encoding, palette hard snap, and default image-only dithering".
That "image-only dithering" default is a scope decision worth understanding: dithering is applied to raster images, while native text and layout is palette-snapped without dithering.

Playlists: time and weekday rules, custom durations, per-device assignment.
Persistence: Postgres for devices, logs and playlists. Auth via better-auth, `AUTH_ENABLED=false` for mono-user mode.
Docker Compose for app plus Postgres, and a Vercel deploy button.

## TypeScript: usetrmnl/inker

- Stars: 142. License: NOASSERTION (no SPDX id reported by the API). Last push: 2026-07-30.
- URL: <https://github.com/usetrmnl/inker>

Rendering: "On-demand screen rendering via Takumi/Satori with model-driven image encoding, palette hard snap, and default image-only dithering" (same wording as byos_next; the two are close relatives).

Multi-resolution is the standout claim: automatic model detection, and "full TRMNL X support (10.3 inch, 1872x1404, 16-level grayscale) alongside the 7.5 inch OG (800x480, 1-bit)".
Also "BYOD Support: Register any e-ink device manually with custom screen resolution".

Other features: screen designer with drag and drop, snap guides, freehand drawing, auto-fit zoom for any resolution; custom widgets from JSON API or RSS with JavaScript transformations; a Grafana panel plugin; playlists with optional TRMNL X touch-bar tap-to-advance; auto-provisioning; firmware management.

Deployment: single Docker image plus your own Postgres, embedded SQLite at `/app/uploads/inker.db`, auth by `ADMIN_PIN` (the README warns to quote it in YAML because YAML strips leading zeros).

Direction of travel: the README says Inker is "heading in its own direction, focusing on homelab integrations like server monitoring, smart home dashboards, network stats" and that "the plugin ecosystem will be Inker-native", while "TRMNL device compatibility is maintained".
That is a risk for us if we adopt anything from it.

## Node: usetrmnl/byos_node_lite

- Stars: 23. License: MIT. Last push: 2025-12-26.
- URL: <https://github.com/usetrmnl/byos_node_lite>

Described as "Image server for TRMNL built with Node.js, JSX and HTML".
It is not in the official implementations matrix even though it lives under the `usetrmnl` org, and its last push is December 2025, so treat it as semi-abandoned.
I could not retrieve its README (raw fetch returned 404 on every branch and filename I tried), so its rendering mechanism, resolution handling and auth model are UNVERIFIED.

## TypeScript (community): PhyberApex/kuroshiro

- Stars: 11. License: MIT. Last push: 2026-10-05.
- URL: <https://github.com/PhyberApex/kuroshiro>

Rendering: ImageMagick. "Upload a file and Kuroshiro uses ImageMagick to fit it onto the device's panel (letterboxed, rotated if the model needs it) and dither it to the device's palette: 1-bit, 4 or 16 grays, or the colours of a colour panel."
The original is kept so switching model or palette re-generates from source. That is a good pattern for multi-resolution support: store the source, derive the panel image.

This README also contains the best written competitive analysis in the ecosystem, at the "Kuroshiro vs. the rest of the TRMNL ecosystem" section. Its claims about Terminus worth borrowing: playlist model with weekday/date windows, skip-if-stale TTL and device-grouped playlists; per-Screen day/time Schedule gates rotation eligibility; server-attached Raspberry Pi sensors as well as device-attached; per-Device-Model firmware compatibility linking in Kuroshiro (hard-blocked) versus Terminus (no model compatibility link).

Other Kuroshiro ideas worth stealing: mirroring the official trmnl.com server; per-Device night window that parks the device with an optional dedicated sleep screen; a device simulator that polls as any device; firmware binaries carrying a SHA-256 and an optional set of compatible device models so a wrong-model flash is blocked outright; Qwiic sensors whose gauge names are fixed in code and a reading sent in any other unit is omitted rather than converted.

Caveat: Kuroshiro's own README carries an alpha notice, stating it is "not feature complete", that "updates might require you to wipe your data", and that backward compatibility is not guaranteed before 1.0.0.

## Python: usetrmnl/byos_django

- Stars: 47. License: MIT. Last push: 2025-04-28.
- URL: <https://github.com/usetrmnl/byos_django>

Rendering: Playwright with Firefox. The install steps include `playwright install firefox`, which is the concrete signal.
Last push April 2025, so it is effectively unmaintained and the official matrix marks Test Suite and SemVer as red.

API is user-token based rather than device-header based: `POST /api/v1/generate_screen` with `Authorization: Bearer <key>` and a body of `{"device": "XXXXXX", "html": "..."}`, where `XXXXXX` is the friendly ID.
The README notes the API key appears only once after saving, and that the device must belong to a user before the key is created.

## Python: usetrmnl/byos_fastapi

- Stars: 30. License: NOASSERTION. Last push: 2026-08-07.
- URL: <https://github.com/usetrmnl/byos_fastapi>

Rendering: Pillow plus httpx plus pandas. "Plugin rendering pipeline: classes in `plugins/` generate images (always 1-bit and 2-bit) using Pillow... Just output an image and the server handles (configurable) dithering, grading, and persistence."
That "output an image and the server handles dithering" separation is a genuinely good plugin contract and worth copying.

Greyscale is prioritised for future firmware, with 1-bit BMP forced per-item for legacy devices.
SQLite at `var/db/trmnl.db` via SQLAlchemy, autodiscovered plugin scheduler, background workers.

The README contains an honest warning that reads like a lesson learned: "It also tries too hard to do image color grading and dithering to improve the appearance of photos and complex graphics on e-ink panels, which is a rabbit hole I fell into."
Treat that as a direct warning against the rabbit hole in our own renderer.

## Python (community): simoncozens/babbage

- Stars: 23. License: none reported (pyproject declares MIT text but the API reports no SPDX). Last push: 2025-07-08.
- URL: <https://github.com/simoncozens/babbage>

This is the closest existing thing to "HA-native BYOS". It is 26 KB of repo, has no README, and 14 commits.

What it does, from source.
It fetches a Home Assistant dashboard over the HA websocket API (`ws://{ha_url}/api/websocket`), walking `panel` and `sections` views, and builds a card model per card type.
It renders the HA dashboard HTML with Jinja2, then rasterizes it with Pillow (`babbage/render.py` `render_html`).
It serves `GET /api/display`, `POST /api/log`, `GET /api/setup/`, `GET /resources/{path}`, and static `/screens/`.
It rotates across HA views per device using an in-memory `current_screen` dict keyed by the `ID` header.

The cleverest bit, and directly relevant to us: it writes device logs back into Home Assistant as entities.
`POST /api/log` creates `sensor.trmnl_<mac with colons replaced by underscores>` and posts the log message as the state, plus a sibling `_battery` entity with `device_class: battery` and `state_class`-style attributes. So HA gets a history graph of device logs and battery for free, with no dashboard work.

Config shape, from `config-example.yaml`: `ha_url`, `access_token`, `dashboard_name`, `refresh_rate` (default 500).
Four keys total. That is a config shape worth respecting.

Gaps: 800x480 PNG output only, no dithering logic of its own (Pillow does the thresholding), no playlists beyond round-robin views, no multi-resolution, no auth on device endpoints, fixed API key `"12345"` in the setup response, and a typo bug in the setup payload key `"iamge_url"` (source, `babbage/server.py`).
That typo is a live demonstration of why golden tests on the setup response are worth having.

Also note it supports the base64 response mode: it returns `data:image/png;base64,...` when the request has `base_64` in the query string or a `BASE64` header.

## Rust: oetiker/byonk

- Stars: 58. License: MIT. Last push: 2026-08-31.
- URL: <https://github.com/oetiker/byonk>

This is the most interesting Rust project for us and it is also the only one with a real Home Assistant app.

Rendering: native SVG rasterization, no browser.
Dependencies from `Cargo.toml`: `usvg = "0.48.1"`, `tiny-skia = "0.12"`, `png = "0.17"`, plus workspace crates `crates/eink-dither` and `crates/eink-photo`.
So the pipeline is: Lua scripts plus SVG templates, rasterized by resvg/usvg on tiny-skia, then palette-quantised and dithered by a purpose-built crate.

The `eink-dither` crate is the reference implementation for e-ink dithering I found. From its source: "perceptually accurate color conversion and dithering algorithms optimized for e-ink displays with limited color palettes", with a `Palette` type, an `EinkDitherer` builder, and nine error-diffusion algorithms: Atkinson (75 percent error propagation, the default, "ideal for small palettes"), AtkinsonHybrid (100 percent achromatic / 75 percent chromatic, "fixes color drift"), Floyd-Steinberg, Jarvis-Judice-Ninke, the Sierra family, Stucki and Burkes, plus blue-noise kernel jitter via a `noise_scale` option. All are documented as palette-agnostic over an arbitrary colour list.

Home Assistant: byonk installs itself as a Home Assistant app and brings its own integration, with device onboarding, entities and automatic token provisioning.
Install path from the README: Settings, then Apps, then App store, then the Repositories menu, then add `https://github.com/oetiker/byonk`, install, start, restart Home Assistant, then add from the Byonk card in Devices and Services.

That "bring its own HA integration with automatic token provisioning" is the exact pattern we want for an HA-native server, and it is MIT licensed.

Language choice: screens are Lua scripts plus SVG templates, not a Liquid or HTML dialect. Full docs at <https://oetiker.github.io/byonk>.

## Rust: TiagoJMartins/paneld

- Stars: 0. License: MIT. Last push: 2026-09-04.
- URL: <https://github.com/TiagoJMartins/paneld>

Described as "Minimal TRMNL BYOS panel server: TOML dashboards, browserless 16-level greyscale rendering, and pushable content over HTTP".
Version 0.15.0, Rust edition 2024, axum 0.8, no README (the repo root has `paneld.example.toml` instead, which is 1000 lines of heavily commented config plus prose).

Why it matters: it is the only project I found that takes the dithering-algorithm choice seriously enough to publish measurements.
From `paneld.example.toml`: palette is one of `gray16`, `gray4`, `mono`, `bwry`, `spectra6`; dither is one of `atkinson`, `floyd-steinberg`, `dot-diffusion`, `bayer`, `cluster`, `none`.
It separates two families and says the choice is operational rather than cosmetic: diffusion (`atkinson`, `floyd-steinberg`, `dot-diffusion`) gives better tone but any pixel change moves the frame hash and forces a full repaint; ordered (`bayer`, `cluster`) picks each pixel from its own value plus its coordinates, so a change in one corner leaves every other pixel byte-identical and the panel only repaints when something visibly moved.

Its measured table (printed error, isolated ink, cost per long ticket):
floyd-steinberg 0.021, 2.03 percent, 24 ms.
dot-diffusion 0.045, 0.40 percent, 1489 ms.
atkinson 0.061, 1.11 percent, 32 ms.
cluster 0.131, 0.16 percent, 18 ms.
bayer 0.135, 1.96 percent, 27 ms.
none 0.261, 0.00 percent, 0.3 ms.

Its recommendations: `floyd-steinberg` for a photograph on glass; `dot-diffusion` for a photograph on paper where a lone dot is a speckle; `cluster` over `bayer` because it grows ink into blobs instead of scattering it; `none` for a frame that is all type on a two-level palette.
The reasoning behind that last one is worth internalising: "with one bit per pixel there is no tone to give better, and diffusion spends that bit carrying the grey of an antialiased glyph edge into the paper beside it."

Also from its Cargo.toml: it compiles the IANA timezone database into the binary, because the runtime image is a slim Debian with no tzdata package, and a panel's timezone is a property of the wall it hangs on rather than of the container rendering it.
It rejects `localhost`, `127.0.0.1` and container-internal hostnames in the configured base URL, because that must be reachable from the device.

Routes, from `src/http.rs`: `/d/{device}/api/display`, `/d/{device}/api/setup`, `/d/{device}/api/tap`, `/d/{device}/api/log`, `/d/{device}/frames/{file}`, `/d/{device}/current.png`, `PUT|GET /api/content/{widget_id}`, `/api/status`, `/api/battery`, `POST /api/print/{device}`.
Note the device prefix: multi-panel fleets get a path prefix per panel rather than an `ID`-header lookup. That is a config-shape idea, not a protocol idea, since stock firmware appends `/api/...` to whatever base URL you give it.

Config hot reload: the server re-reads `paneld.toml` on change, and if the new version fails to parse or validate it logs the error and keeps the previous configuration, so a typo never blanks the panel.
Config can be split into fragments under `paneld.toml.d/`.

Two more paneld ideas worth stealing: an icon cache directory so rendering never touches the network, which is "what keeps a frame reproducible and keeps the dashboard drawable while the internet is down"; and rounding every numeric reading at a declared precision (default `none`, capped at 6) because HA sends `21.299999237060547` and that in a 240-pixel cell is a number nobody can read.

## Rust (community, small)

- `tsangha/trmnl-rs`: "BYOS framework for TRMNL e-ink displays". 13 stars, MIT, last push 2025-12-14. <https://github.com/tsangha/trmnl-rs>. Details UNVERIFIED, README not retrieved.
- `mpobrien/rusty-trmnl`: "a BYOS implementation for TRMNL in rust", 1 star, no license reported, last push 2026-09-29, default branch master. <https://github.com/mpobrien/rusty-trmnl>. From its README: config-driven by a TOML file, targets the TRMNL OG (800x480, 1-bit e-ink), runs from Docker on port 2300, and it explicitly says it does not aim for 1:1 framework compatibility. Details beyond that UNVERIFIED.
- `junr03/mnfrm`: Rust server for TRMNL devices, 0 stars, no license, last push 2025-10-28. <https://github.com/junr03/mnfrm>. UNVERIFIED.
- `bayne/svg-trmnl-server`: trmnl-server-rs, 0 stars, no license, last push 2026-02-21. <https://github.com/bayne/svg-trmnl-server>. UNVERIFIED.
- `twinkle-astronomy/srvr`: "TRMNL eink Display API Server", 0 stars, no license, last push 2026-08-24. <https://github.com/twinkle-astronomy/srvr>. UNVERIFIED.
- `breaker-rust` style WIP firmware repos exist (`fatfingers23/rusty-trmnl`, `vortex314/trmnl-rs`, `Disasm/trmnl-firmware`) but those are client-side, out of scope here.

## Go

There is no Go implementation in the official matrix. The Go options are all community.

### gesellix/go-trmnl

- Stars: 0. License: MIT. Last push: 2026-10-05 (today).
- URL: <https://github.com/gesellix/go-trmnl>

This is the closest existing project to what we plan to build, and it is the one we must read most carefully.

Design goals, quoted from the README: "Pure Go, no CGO. SQLite via modernc.org/sqlite; images drawn with fogleman/gg and SVG rasterization: no ImageMagick, no headless browser. Builds statically and cross-compiles to ARM / Raspberry Pi." and "Single binary. HTML templates, static assets, migrations and the timezone database are embedded."

Rendering: HTML templates rasterized through SVG (`oksvg` plus `rasterx`) or drawn directly with `gg`, then `render.Process(img)` converts to 1-bit by threshold or a roughly 30-line Floyd-Steinberg loop.
Dithering is configurable, "Floyd-Steinberg or threshold, global or per screen", per the README.

The BMP encoder detail in `docs/PLAN.md` is gold and we should copy it: `golang.org/x/image/bmp.Encode` cannot emit 1 bpp, so a custom encoder is required: BITMAPFILEHEADER (14 bytes) plus BITMAPINFOHEADER (40 bytes, `biBitCount=1`, `biClrUsed=2`) plus a 2-colour black/white table, all little-endian, bottom-up scanlines (row `height-1` first), MSB-first bit packing (leftmost pixel is bit 7), row stride `((width+31)/32)*4` which is 100 bytes for 800px and already 4-aligned.

Caching design, also from `PLAN.md`: compute sha256 of the packed bytes, use it as the filename, write `<hash>.bmp` and `<hash>.png` under the uploads dir, skip if already present, and return `image_url = PublicBaseURL + "/uploads/<hash>.bmp"`. Re-render only when stale, with TTL from `refresh_rate` or a plugin hint, so the hot path is cheap. Content-addressed filenames are exactly right because `filename` is the device's cache key.

Auth model: trust-based registration. You add the device MAC in the admin UI first; there is no open registration by default. `/api/display` requires a valid `Access-Token` matching the `api_key` from setup, and `-no-device-auth` (or `TRMNL_NO_DEVICE_AUTH=1`) skips token validation entirely.
The rationale given is that "Device endpoints (`/api/*`) and `/uploads` are unauthenticated, since the firmware cannot supply credentials."
Admin UI uses HTTP Basic Auth when a password is set. Credentials stored by plugins are encrypted at rest by default with `-secret-key`, auto-generated to `<data-dir>/secret.key` if unset, and `-no-encryption` opts out.

Config shape (flags win over env): `-base-url` / `TRMNL_BASE_URL` (default auto LAN IP), `-data-dir` / `TRMNL_DATA_DIR` (default `./data`), `-admin-password` / `TRMNL_ADMIN_PASSWORD` (empty disables), `-secret-key` / `TRMNL_SECRET_KEY`, `-no-encryption`, `-https-listen` / `TRMNL_HTTPS_LISTEN`, `-metrics-password` / `TRMNL_METRICS_PASSWORD`.
That is a clean shape for a single binary.

Routes and middleware, from `docs/PLAN.md`: `/api/setup` needs only a well-formed MAC and provisions; `/api/display` needs MAC plus a constant-time token comparison; `/api/log` returns 204.
`/uploads/*` is a plain file server. `/admin` holds dashboard, devices, screens, playlists, logs, settings.

Endpoints documented at `docs/API.md`: unknown MAC on setup returns 404, a missing or malformed `ID` header returns 422 with an RFC 9457 problem-details body, and `/api/display` returns `status: 0`.
`update_firmware` and `reset_firmware` are one-shot: "the server clears them after serving once, to avoid boot loops."
`image_url_timeout` is an image fetch timeout hint in ms.

Home Assistant: not built in. The built-in plugins are Clock, Weather (Open-Meteo), Family Calendar (Google plus Apple iCal/CalDAV), Days Left in Year, Quote and Static Image. There is no HA source. This is the gap we would fill.

Multi-resolution: 800x480 only, hardcoded in the schema (`width(800), height(480)` in the `devices` table, and screens "render to 800x480").
This is the other gap.

Extras worth stealing: a per-device battery indicator drawn in the footer in four steps "so the image (and the e-ink panel) only changes when the level does", with the reserve passed to plugins as `RenderInput.FooterReserveRight` so plugins can subtract it; Prometheus metrics at `/metrics` with battery voltage, WiFi signal and last-seen per device; and a `cmd/trmnl-render` CLI that renders a plugin to image files without a server or device.

Special function values documented at `docs/PLUGINS.md`: `none`, `identify`, `sleep`, `add_wifi`, `restart_playlist`, `rewind`, `send_to_me`. The server passes the configured value through unchanged.

Footprint: no published RAM or binary size figure. UNVERIFIED, but a single static Go binary with embedded SQLite and no browser is the right shape.

### Other Go projects

- `st-vasyl/trmnl-server-go`: "A self-hosted backend for TRMNL e-ink display devices (800x480)". 3 stars, MIT, last push 2026-09-25. <https://github.com/st-vasyl/trmnl-server-go>. Single binary, no additional dependencies beyond data fetching, multi-arch Docker images on Docker Hub as `stvasyl/trmnl-server-go`, SQLite plus rendered PNGs plus cached fonts/icons under one data dir, and a 1-minute download cache where "Every device shares one download per update". Built-in calendar plugin reads plain iCalendar feeds with no OAuth, and a `custom` plugin where each configured PNG or JPEG URL becomes its own screen for Home Assistant, Grafana or a script. Its README states plainly: "only devices with resolution 800x480 and trmnl open source firmware are supported." Also documents a real HA trap: "Freshness is set by the provider, not by update_time. Google in particular caches the secret feed", and "Set timezone to your IANA zone. Without it the plugin uses the server's local zone, which inside Docker is UTC."
- `schrockwell/trmnld`: "Barebones TRMNL server for displaying images from a directory". 6 stars, MIT, last push 2025-06-23. <https://github.com/schrockwell/trmnld>. 31 KB repo. Relevant pattern: images come from a watched directory, and provisioning is done with a `--setup` flag that you then omit on restart to stop unauthorised devices connecting.
- `rmitchellscott/Stationmaster`: "A BYOS for TRMNL built with Go and React". 4 stars, AGPL-3.0, last push 2026-08-24. <https://github.com/rmitchellscott/Stationmaster>. Note the AGPL-3.0 licence: do not copy code from it. Feature list: username/password, API key, OIDC/SSO and proxy auth; multi-user with admin roles; configurable public or admin-only registration; TRMNL-compatible Liquid templates with an "embedded renderer"; mashups with webhook and polling strategies; SQLite by default or Postgres.
- `gabe565/trmnl-nightscout`: 2 stars, MIT, last push 2026-10-03. <https://github.com/gabe565/trmnl-nightscout>. A narrow single-purpose Go renderer. Good template for the shape of a tiny Go renderer.
- `fisherevans/ha2trmnl`: 2 stars, no license, last push 2025-08-06. <https://github.com/fisherevans/ha2trmnl>. Calls the Home Assistant entity API for all entities and the HA websocket API for UI labels, then publishes to a TRMNL webhook. Not a BYOS server, it targets the hosted server.
- `semaja2/trmnl-go`: 20 stars, no license, last push 2025-12-13. A virtual TRMNL device client, not a server.
- `mrfyda/trmnl-joan-bridge`: a standalone Go server that drives a Joan 6 e-ink display from a Terminus server, "no Visionect cloud required". Client-side.
- `Densentrated/TRMNL-Plugin-Server`: an Actix server hosting API endpoints for TRMNL plugins. Narrow.

## Home Assistant integrations and add-ons

Everything HA-specific I found, and what each is:

- `oetiker/byonk`: a genuine Home Assistant app with a bundled integration, device onboarding, entities and automatic token provisioning. MIT. The most complete HA story in the ecosystem.
- `lzulauf/hassio-addon-trmnl-terminus`: a Home Assistant add-on running Terminus. 1 star, last push 2026-06-08. <https://github.com/lzulauf/hassio-addon-trmnl-terminus>. Options include the app's URL/port (default `http://homeassistant.local:2300`) and `app_setup` which "Enables setup tasks (asset setup + DB migration) at startup". Documents that its Dockerfile "currently compiles Ruby 4.0.5 from source because Home Assistant" needs it, and suggests removing the `ruby-builder` stage.
- `kaffolder7/ha-app-terminus`: packages Terminus as a Home Assistant "app" with its own PostgreSQL and Valkey inside one container, runs Terminus 0.60.0, state in HA app storage. <https://github.com/kaffolder7/ha-app-terminus>.
- `HayesAshby/haos-trmnl`: 0 stars, last push 2026-02-02. A minimal Terminus add-on.
- `simoncozens/babbage`: the HA-native server described above.
- `breki/trmnl-bellwether`: Rust, MIT, last push 2026-07-16, 0 stars. "TRMNL e-ink dashboard server: Home Assistant + Windy weather, rendered server-side." Its own README says "Status: idea / scaffold (generated from rustbase)", and everything is under "What's planned": HA entity state via REST API, Open-Meteo weather, server-side e-ink friendly rendering (black/white or grayscale), serving via webhook, daemon on a Raspberry Pi, Svelte 5 plus Axum control panel. It is a plan, not code.
- `akarras/home-assistant-trmnl-entity-renderer-throwaway`: Rust, 89 KB, 2 stars, last push 2026-02-03. Self-described as "almost entirely AI slop but works for my needs so I figured I'd share it". An HA entity renderer that plugs into some existing server.
- `unverbraucht/trmnl-home-assistant-calendar` and `unverbraucht/trmnl-laravel-ha-todos`: Blade recipes/plugins for LaraPaper that read HA calendars and to-do lists. GPL-3.0.
- `derkalle4/trmnl-simple-ical-calendar`: a Blade calendar recipe for LaraPaper or other BYOS. GPL-3.0.
- `trmnl-simulator` (`deisterhold/trmnl-simulator`, 16 stars, MIT, last push 2025-08-31) and `usetrmnl/trmnl-sim` (3 stars, no license, last push 2026-10-04) are firmware test harnesses, not servers, but they are the cheapest way to validate our protocol without hardware. `trmnl-sim` runs unmodified compiled firmware binaries and has a `/mock` API to set images, playlists and the display response, inject HTTP failures, and take panel screenshots.

## Client compatibility (Nook Simple Touch, custom ESP firmware)

Nook: `usetrmnl/trmnl-nook` is an Android app for Nook Glowlight 4, 21 stars, MIT, last push 2026-02-17.
Its README states: for "Nook Simple Touch (BNRV300, BNRV350) running Android 2.1, see the community project trmnl-nook-simple-touch" at <https://github.com/bpmct/trmnl-nook-simple-touch>.
So the Nook Simple Touch path is a community Android client, not the official app.

Which servers claim Nook: LaraPaper lists Nook explicitly among supported devices.
For the Android-app clients the requirement is simply that the server behaves like a BYOS server and can return the image in the shape the client asks for; the base64 option matters here, since the app can request the image inline instead of fetching a URL.

Custom ESP firmware: Terminus, LaraPaper and Inker all list custom ESP32 with TRMNL firmware as supported, and Terminus maintains a Models table plus a firmware sync job precisely for this.
The `usetrmnl/trmnl-firmware` repo is GPL-3.0 with 1187 stars and pushes on 2026-10-05, so any firmware we flash or modify is GPL-3.0. Our server must stay independently licensed.
Unofficial client firmware that speaks the protocol to a BYOS server includes `la-lo-go/trmnl-waveshare-esp32-s3-rlcd-4.2` and `willgorman/gokrazy-trmnl`.

## Comparison table

Stars, licences and dates are from the GitHub API on 2026-10-05. "Last push" is `pushed_at`.

| Project | Lang | Stars | Licence | Last push | Rendering | 1-bit dither | Multi-res | HA | Auth | Single binary |
|---|---|---|---|---|---|---|---|---|---|---|
| usetrmnl/terminus | Ruby | 735 | MIT | 2026-10-05 | headless Chrome (Ferrum) + ImageMagick | ImageMagick | yes, Models table + palette sync | plugin/recipe | ID + Access-Token; Rodauth for admin | no (Puma, Sidekiq, Postgres, Valkey) |
| usetrmnl/larapaper | PHP | 428 | MIT | 2026-10-05 | headless Chromium (Browsershot) | Browsershot/ImageMagick | yes, OG/X/E1001/custom ESP/Nook | plugin/recipe | device headers; Sanctum for admin | no (PHP-FPM + Node) |
| usetrmnl/inker | TypeScript | 142 | NOASSERTION | 2026-07-30 | Takumi/Satori + palette hard snap | image-only dither | yes, OG + X 1872x1404 16-gray + BYOD | not stated | ADMIN_PIN; Postgres | no (NestJS + Postgres) |
| usetrmnl/byos_sinatra | Ruby | 152 | MIT | 2026-02-17 | UNVERIFIED | UNVERIFIED | UNVERIFIED | UNVERIFIED | UNVERIFIED | UNVERIFIED |
| usetrmnl/byos_next | TypeScript | 96 | MIT | 2026-07-02 | takumi / satori / browser | image-only dither | model-driven | not stated | better-auth, AUTH_ENABLED toggle | no (Next.js + Postgres) |
| usetrmnl/byos_django | Python | 47 | MIT | 2025-04-28 | Playwright + Firefox | UNVERIFIED | no | not stated | Bearer token for /api/v1/* | no (Django) |
| usetrmnl/byos_phoenix | Elixir | 39 | MIT | 2026-08-14 | puppeteer-img + ImageMagick | ImageMagick | no | not stated | UNVERIFIED | no (Phoenix) |
| oetiker/byonk | Rust | 58 | MIT | 2026-08-31 | native SVG (usvg/tiny-skia) | eink-dither crate, 9 algorithms | palette-driven, UNVERIFIED sizes | yes, HA app + integration | UNVERIFIED | UNVERIFIED |
| usetrmnl/byos_fastapi | Python | 30 | NOASSERTION | 2026-08-07 | Pillow + httpx + pandas | configurable grading/dither | 1-bit and 2-bit only | not stated | UNVERIFIED | no (FastAPI) |
| usetrmnl/byos_node_lite | TypeScript | 23 | MIT | 2025-12-26 | UNVERIFIED (JSX/HTML) | UNVERIFIED | UNVERIFIED | not stated | UNVERIFIED | no (Node) |
| simoncozens/babbage | Python | 23 | none reported | 2025-07-08 | Jinja2 HTML -> Pillow | Pillow threshold | no, 800x480 PNG | yes, HA-native via websocket | none; fixed api_key | yes, one small package |
| tsangha/trmnl-rs | Rust | 13 | MIT | 2025-12-14 | UNVERIFIED | UNVERIFIED | UNVERIFIED | no | UNVERIFIED | UNVERIFIED |
| PhyberApex/kuroshiro | TypeScript | 11 | MIT | 2026-10-05 | ImageMagick | palette dither, 1/4/16 gray + colour | yes, models synced daily | no | single admin, no login | no (NestJS + Postgres) |
| schrockwell/trmnld | Go | 6 | MIT | 2025-06-23 | images from a directory | none | no | no | --setup flag then removed | yes |
| rmitchellscott/Stationmaster | Go | 4 | AGPL-3.0 | 2026-08-24 | "embedded renderer" | UNVERIFIED | UNVERIFIED | no | user/pass, API key, OIDC, proxy | no (Go + React) |
| srsatt/tiding | TypeScript | 4 | Apache-2.0 | 2026-08-02 | Takumi | 1-bit BMP | no | no | admin PIN; MCP token | Bun-native, SQLite |
| st-vasyl/trmnl-server-go | Go | 3 | MIT | 2026-09-25 | plugins, 1-bit | device thresholds it | no, 800x480 only | via custom-image plugin | UNVERIFIED | yes |
| gesellix/go-trmnl | Go | 0 | MIT | 2026-10-05 | gg + oksvg/rasterx, native Go | Floyd-Steinberg or threshold, global or per screen | no, 800x480 only | no | pre-register MAC, Access-Token, -no-device-auth | yes, static, no CGO |
| TiagoJMartins/paneld | Rust | 0 | MIT | 2026-09-04 | native, browserless | 6 algorithms, measured | yes, per-device w/h + palette | yes, ha_entity widget | UNVERIFIED | yes, tzdata compiled in |
| breki/trmnl-bellwether | Rust | 0 | MIT | 2026-07-16 | planned server-side | UNVERIFIED | UNVERIFIED | yes, planned | UNVERIFIED | scaffold only |
| mpobrien/rusty-trmnl | Rust | 1 | none reported | 2026-09-29 | UNVERIFIED | UNVERIFIED | OG 800x480 1-bit | no | UNVERIFIED | UNVERIFIED |
| lzulauf/hassio-addon-trmnl-terminus | Shell | 1 | not reported | 2026-06-08 | wraps Terminus | wraps Terminus | wraps Terminus | yes, add-on | wraps Terminus | no |
| usetrmnl/trmnl-nook | Kotlin | 21 | MIT | 2026-02-17 | client app | client side | Nook panel | no | consumes BYOS | client |

Not listed because they are client-side or firmware: `usetrmnl/trmnl-sim`, `deisterhold/trmnl-simulator`, `usetrmnl/trmnl-kindle`, `usetrmnl/trmnl-kobo`, `usetrmnl/trmnl-android`, `usetrmnl/trmnl-display`, `usetrmnl/trmnl-remarkable`, `usetrmnl/cli`, `semaja2/trmnl-go`, `mrfyda/trmnl-joan-bridge`.

## (a) Does anything already meet "tiny, HA-native, multi-resolution, no headless browser"?

Short answer: no single project meets all four, but two projects meet three of four, and the combination of them plus babbage covers everything.

The closest single project is `TiagoJMartins/paneld`.
It is tiny (a Rust binary with no browser, 0 stars, actively maintained as of 2026-09-04).
It is browserless and it is HA-native: `[home_assistant] base_url` plus `token`, with `ha_entity`, `weather` and `list` widgets, and `tap` widgets that call HA services.
It is multi-resolution by design: per-device `width`, `height` and `palette`, with palettes `gray16`, `gray4`, `mono`, `bwry`, `spectra6`.
Its dithering is the best in the ecosystem, with six algorithms and published measurements.
What it lacks: it has no README, 0 stars, and the standard TRMNL paths are moved under a per-panel prefix (`/d/{device}/api/display`), so stock firmware can only reach it if you configure that prefix as the base URL. Its HA integration is a client library, not a Home Assistant app or add-on. And I could not find any auth documentation.

The second closest is `oetiker/byonk`.
It is browserless (native SVG), it is HA-native in the strongest sense available anywhere in this ecosystem (a real Home Assistant app with a bundled integration and automatic token provisioning), and its dithering crate is the reference implementation.
What it lacks: MIT but I found no evidence of multi-resolution panel support in what I read, and no documented auth model. Its content model is Lua plus SVG, which is a real learning curve if we want an HTML or Liquid-compatible layout.

HA-native, non-tiny: `simoncozens/babbage` is HA-native to a degree nothing else is (it reads HA dashboard structure over the websocket API and writes device logs back into HA as entities), but it is 800x480 PNG only, has no dithering of its own, no auth, and one typo'd JSON key.
`breki/trmnl-bellwether` is the HA-native Rust idea, but it is a scaffold, not code.

Tiny and browserless, not HA-native: `gesellix/go-trmnl` is the right language, the right footprint and the right protocol discipline, but it is 800x480-only and has no HA source at all. It has no competitors in the Go ecosystem for what it does.

So the honest read is that a Go server with babbage's HA integration, paneld's per-device resolution and palette model, and go-trmnl's single-binary and content-addressed-cache discipline is not a duplicate of anything that exists.
It is a genuine gap in the ecosystem, and every one of the three pieces of prior art is small enough or simple enough to learn from rather than reuse.

The counter-argument worth taking seriously: byonk already has a Home Assistant app with token provisioning, and Go is not the language it is written in.
If HA app packaging matters more to us than language, forking or contributing to byonk is a legitimate alternative to writing new code.
What we would lose: our own layout model and Go footprint.

## (b) What is worth copying

Device registration flow.
go-trmnl's pre-registration model is the safest: add the MAC in the admin UI first, then the device provisions itself on first `/api/setup` with a stable `api_key`, and setup is idempotent so a retry returns the same key.
Kuroshiro's equivalent is auto-provisioning with no allowlist, which is simpler but means anything on your LAN can register.
Terminus is auto-provisioning and, per its docs, a deleted device re-provisions on its next display request, so delete is a revoke.
Our recommendation: pre-registration by default with an explicit "open registration" switch, since we are likely running on a Home Assistant instance that already has other things on the LAN.

Registration response shape, verbatim from go-trmnl `docs/API.md` and matching the official BYOS doc:
`{"status": 200, "api_key": "...", "friendly_id": "A1B2C3", "image_url": "...", "filename": "placeholder", "message": "Welcome to ..."}`.
Note `filename` appears in setup responses as well as display responses, which the official BYOS doc's example omits.

Content-addressed image caching.
Hash the packed 1-bit bytes and use that as `filename`, since `filename` is the device's cache key and the device only re-downloads when it changes.
This is go-trmnl's design and it eliminates a whole class of stale-image bugs. babbage's alternative is `"filename": str(time.time()) + "-" + out_filename`, a deliberate nonce that forces a reload every poll, which is exactly the behaviour we do not want.

One-shot flags.
`update_firmware` and `reset_firmware` must be cleared after being served once, or the device boot-loops. go-trmnl states this explicitly.

Error screen on failure.
Terminus has a distinct error path that returns a real error screen image rather than a malformed response, and still sends firmware info.
Any fetch failure in our renderer should produce a drawn "something went wrong" panel, not a 500, because the device will show a blank screen and the user will have no idea why.

Playlists.
Copy the reference model: screens belong to a playlist, a playlist belongs to a device, and each `/api/display` advances the device's cursor within its playlist.
go-trmnl does this with one playlist per device advanced each poll and multiple devices each with their own position.
Copy Terminus's button semantics too: a `button` trigger with `screen_first`, `screen_backward`, `screen_last`, `identify`, or plain forward.
Copy Kuroshiro's per-screen day/time schedule gates as an alternative to weekday windows, because a screen that is a work dashboard should simply be ineligible outside work hours.

Screen and device overrides.
paneld's model is the cleanest: resolution and palette are per-device, not per-screen, so one dashboard renders correctly on a Kindle at 1024x758 and a TRMNL OG at 800x480.
Kuroshiro resolves the model from the `Model` header, then reported width and height, with an admin override, and falls back to OG 800x480.
Copy that fallback chain.

Mirroring.
Worth supporting because it is cheap once you already have a device: point a BYOD client at the same server and return the current screen without advancing the playlist.
Terminus's `SCREEN_SYNCHRONIZER` job and Kuroshiro's mirroring feature are the two references.

Rate limiting.
The hosted server allows 40 `/api/display` requests per 5 minutes per device and answers with a rate-limited system screen plus a 5-15 minute `refresh_rate` past that, per <https://docs.trmnl.com/go/private-api/screens>.
Terminus uses Rack Attack with an allowed-subnets list rather than a per-device throttle.
Our recommendation: copy the subnet allowlist (it stops a device on a guest network from being useful to an attacker) and copy the hosted server's per-device rate limit with the long backoff, because a bad client loop would otherwise hammer our renderer.

Config shape.
For a single Go binary, go-trmnl's flags-plus-env with flags winning is right, and the essentials are: base URL, data dir, admin password, secret key, an auth-disable switch and a metrics password.
paneld's re-read-on-change with keep-previous-on-error is worth copying verbatim; a config typo that blanks the panel on a wall-mounted device is a bad day.

Timezones.
paneld compiles the IANA database in and treats the panel's timezone as a property of the panel, not the container, with tzdata's `local` feature disabled so it never reads the host zone.
st-vasyl's README documents the opposite failure: inside Docker without an explicit `timezone`, the plugin falls back to UTC.
Either approach works as long as the timezone is configured per device rather than inherited.

Idempotent render caching keyed on data, not time.
babbage refetches the whole HA dashboard on every display request, which is why it needs a force-reload nonce.
We should instead cache the rendered panel and only re-render when the underlying HA state changed, which is what go-trmnl means by "re-render only when stale".

Separating data fetch from rendering.
byos_fastapi's contract is the one to copy: a plugin outputs an image, and the server handles dithering, grading and persistence.
That keeps the palette and dither logic in exactly one place when we add multi-resolution.

Battery indicator in four steps.
go-trmnl quantises battery to four levels so the image, and therefore the e-ink panel, only changes when the level does.
The `FooterReserveRight` plumbing so plugins do not draw under it is the detail most people miss.

Numeric precision at the config level.
paneld rounds every reading to a declared precision with a cap of 6, because HA sends `21.299999237060547` and that is unreadable in a 240-pixel cell.

Firmware safety.
Kuroshiro blocks assigning a firmware binary whose declared compatible model list does not match the device.
That prevents bricking and it is cheap: we already store the model per device.

Alert versus beacon.
paneld's distinction is worth stealing: an alert costs nothing until it fires and leaves the frame byte-identical when cleared, whereas a beacon owns a cell permanently.
On e-ink the difference is real, since a repaint costs battery and ghosting.

## (c) Protocol quirks worth adding to our spec

Header names and casing.
The firmware sends `ID` (MAC address), `Access-Token`, `FW-Version`, `Model`, `Content-Type`, and per the official BYOS doc also `Battery-Voltage`, `RSSI`, `Width`, `Height`, `Refresh-Rate`.
Terminus's actual schema at <https://github.com/usetrmnl/terminus/blob/main/app/schemas/firmware/header.rb> is the authoritative list I found, and it has more than the docs page mentions: `ACCESS_TOKEN`, `BATTERY_VOLTAGE`, `FW_VERSION`, `HEIGHT`, `HOST`, `ID`, `IMAGE_CACHED`, `MODEL`, `PERCENT_CHARGED`, `REFRESH_RATE`, `RSSI`, `SENSORS`, `TEMPERATURE_PROFILE`, `UPDATE_SOURCE`, `USB_CONNECTED`, `WAKE_TIME`, `WIDTH`, `WIFI_BAND`.
Types matter: `BATTERY_VOLTAGE` and `PERCENT_CHARGED` and `WIFI_BAND` are floats, `RSSI` is an integer and is negative, `FW_VERSION` is a version type, `ID` is a MAC address type, `IMAGE_CACHED`, `TEMPERATURE_PROFILE` and `USB_CONNECTED` are booleans.
Casing is inconsistent on purpose: `FW-Version` is capitalised while `Model`, `Width`, `Height`, `RSSI` and `ID` are not. Note `Temperature-Profile` is parsed as a bool in Terminus's schema but is returned as the string `"default"` in the display response, which looks like a bug in their schema. Worth checking ourselves.
HTTP header names are case-insensitive, so Go's `http.Header.Get` normalises them, but do not assume the device sends consistent casing, because the doc examples show two different styles.

An undocumented header that matters.
`Update-Source` is how Terminus distinguishes a button press from a normal poll, and it changes the response entirely (identify, sleep, or playlist jump).
Our spec should treat it as a first-class trigger, not an optional extra.

Base64 mode.
The hosted server honours a `base64: true` header and returns the image bytes base64-encoded inside `image_url` instead of a URL.
babbage honours both `?base_64` in the query string and a `BASE64` header.
This is how you serve Nook/Android/KOReader clients that would rather not fetch a second request, and our plan should include it.

Status codes and their meanings.
`status: 0` means draw `image_url`.
`status: 202` means not registered yet, and the device polls again in a few seconds.
HTTP 200 is used for successful setup, with a `status` field inside the body also set to 200.
HTTP 204 is the success response for `POST /api/log`, per Terminus's api doc: "answer a HTTP 204 status with no content".
HTTP 404 problem-details is used for unknown device or invalid key by Terminus and go-trmnl; go-trmnl returns 404 for unknown MAC on setup and 422 for a missing or malformed `ID` header.
RFC 9457 problem+json is the error convention in Terminus, with a `type` like `/problem_details#api_key` and an `instance`.
Any `status` other than 200 counts as a failed setup, per the official BYOS doc.

The dangerous status code.
An unknown `access-token` on the hosted server answers `{"status": 500, "error": "Device not found", "reset_firmware": true}`, and the firmware reads that as "erase WiFi credentials and API key".
Our spec must never return `reset_firmware: true` as an error response, and must be careful with 404s, because a mismatch here wipes the user's Wi-Fi config.
This is the single most dangerous footgun in the protocol.

refresh_rate type.
It is an integer number of seconds.
Terminus's response schema requires `refresh_rate` to be `filled :integer` and defaults to 300 in the model, with observed values of 900 and 1800.
The device echoes its own `Refresh-Rate` header back, so treat the header as the device's current preference and the response field as our override.
paneld clamps its own equivalent to 30..=86400 and rejects out-of-range values at config load, which is a sensible guard.

Response field defaults, from Terminus's display model.
`image_url_timeout: 0`, `maximum_compatibility: false`, `refresh_rate: 300`, `reset_firmware: false`, `special_function: "none"`, `temperature_profile: "default"`, `touchbar_mode: "tap"`, `update_firmware: false`.
`filename` and `image_url` are required; `firmware_url` is required by the schema (it is `null` when there is no update, despite `filled :string`), `firmware_version` is optional.
The full observed response includes `touchbar_mode` and `maximum_compatibility`, which are newer-firmware fields.

special_function values.
From go-trmnl `docs/PLUGINS.md`: `none`, `identify`, `sleep`, `add_wifi`, `restart_playlist`, `rewind`, `send_to_me`.
The official BYOS doc mentions `identify`, `sleep`, `rewind` as examples.
Terminus's own device `command` field uses a different vocabulary for the same idea: `identify`, `screen_first`, `screen_backward`, `screen_last`.
The two vocabularies are not identical, which means our spec should pick one set, pass it through unchanged, and document the mapping.
I could not retrieve the firmware source to enumerate the authoritative set (GitHub code search requires auth and the specific firmware source paths I guessed returned nothing), so treat the full list as UNVERIFIED against the firmware and confirmed only against go-trmnl's documentation.

Other display fields.
`reset_firmware: true` makes the device erase its Wi-Fi credentials and API key.
`update_firmware: true` plus `firmware_url` pointing at a `.bin` triggers OTA.
`filename` is a cache key, so the device only downloads `image_url` when `filename` changes.
`image_url_timeout` is an image fetch timeout hint in ms.

The setup endpoint is a GET that takes a body-ish request.
The official BYOS doc shows `GET /api/setup` with an empty JSON body and headers.
tiding implements it as both GET and POST, which is defensive and probably worth copying.
Once a device is provisioned, later setup calls are ignored, per Terminus.

Log payload shape is strict on the server side.
Terminus's log params require `battery_voltage` (float), `created_at` (integer), `firmware_version`, `free_heap_size`, `id`, `max_alloc_size`, `message`, `refresh_rate`, `sleep_duration`, `source_line`, `source_path`, `special_function`, `wake_reason`, `wifi_signal`, `wifi_status`, with only `level` and `retry` optional, and rejects a payload that fails validation with 422.
go-trmnl takes the opposite approach and treats every field as optional, rejecting only unparsable JSON with 422.
Being lenient on ingest is the right call for us, but the field list is worth having as our reference schema since it tells us exactly what the firmware sends: heap size, max allocation, sleep duration, wake reason, source path and line, wifi status and signal, battery voltage, refresh rate.

current_screen has two paths.
The current path is `/api/display/current`, which returns `{"status": 200, "refresh_rate": ..., "image_url": ..., "filename": ...}` and does NOT advance the playlist.
The older path `/api/current_screen` still works and returns the same thing.
If nothing is displayed yet you get `{"status": 404, "message": "No screen currently being displayed"}`.
It is rate limited to 6 requests per minute per device because it was designed for the Chrome extension.
LaraPaper implements `/api/current_screen`.
Terminus does not appear to implement either path: its `config/routes.rb` has `resource :display`, `resource :log`, `resource :setup` and no `current` route.
Our plan lists `/api/current_screen` in scope, so implement both paths and the 404 body.

Device log telemetry is worth persisting even if we show no UI.
Terminus stores per-device `mac_address`, `api_key`, `firmware_version`, `wifi_band`, `wifi_signal`, `battery_charge`, `battery_voltage`, `charging`, `refresh_rate`, `image_cached`, `image_timeout`, `wake_reason`, `wake_duration`, `width`, `height`, `display_compatibility`, `display_profile`, `command`, `touch_bar`, `sleep_start_at`, `sleep_stop_at`, `synced_at`.
That list is a good minimum device schema.

The Model header vocabulary needs mapping, not passthrough.
Terminus maps `og`, `og_gen2`, `xiao_epaper_display` to `og_plus` and `x` to `v2`, with `og_plus` as fallback.
Unknown model names do not error, they fall back. Our spec should do the same, since custom ESP firmware will send names we have never seen.

HTTPS is expected to be handled by a reverse proxy.
The official BYOS doc says most BYOS implementations serve plain HTTP and points at Caddy plus a community thread on self-signed certs.
go-trmnl's `-https-listen` exists for the admin UI only, which is a reasonable split: plain HTTP on the LAN for device endpoints, TLS optional for admin.

Firmware version floors are real.
Terminus documents that TRMNL OG and XTEINK X3/X4 need firmware 1.8.16 or higher, and warns that leaving auto-update on can leave you at a loading screen.
That is an outstanding firmware issue, worth a line in our own troubleshooting docs.

Base URL format matters.
go-trmnl's getting-started doc is explicit: enter `http://<your-lan-ip>:8080` with no trailing slash, because the firmware appends `/api/...` itself.
It also warns that a loopback base URL is wrong and that the server logs a warning at startup if you pass one.
Our spec should validate the configured base URL the way paneld does, rejecting `localhost`, `127.0.0.1` and container-internal hostnames.

## Things nobody has solved, which is where our value is

No Go implementation in the official matrix, and the two Go community servers that exist are both 800x480-only.
No server except byonk ships as a real Home Assistant app with an integration and automatic token provisioning, and byonk is Rust with a Lua/SVG content model.
No server combines HA-native, multi-resolution and browserless in one project.
Dithering is treated as a black box almost everywhere: ImageMagick's default in five projects, one measured and well-argued comparison in paneld, one genuinely reusable crate in byonk.
Nobody has a good answer for content-addressed caching that survives a renderer upgrade without invalidating every device's cache at once.

## Verification notes and open questions

Everything in this document is from README files, repository source files, the official TRMNL docs and the GitHub API, read on 2026-10-05.
Unverified items, all listed inline above: RAM or binary-size footprints for every project; the rendering and auth details of `byos_node_lite`, `byos_sinatra`, `byos_phoenix`, `tsangha/trmnl-rs`, `junr03/mnfrm`, `bayne/svg-trmnl-server` and `twinkle-astronomy/srvr`; byonk's multi-resolution and auth behaviour; whether Terminus rate-limits `/api/display`; the authoritative firmware-side `special_function` enumeration; and inker's Home Assistant support.
I could not retrieve `usetrmnl/terminus/app/models/entities/device.rb`, which is where `display_attributes` lives, because the path returned 404; the equivalent field list was reconstructed from the documented API response instead.
I also could not read `usetrmnl/trmnl-firmware` sources for the special-function strings, because GitHub code search needs authentication and the source paths I guessed were wrong.
Neither gap changes the conclusions, since the device response shape is documented from two independent sources.