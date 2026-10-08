"use strict";
// edisplay web app. No build step: this file is served exactly as written.

const PAPER = "#d9d7ca", INK = "#1d1d1b";
const S = { token: localStorage.getItem("edToken") || "", cleanup: [] };
const $ = (s, r = document) => r.querySelector(s);
// A picture by MIME type or, for HEIC/HEIF/AVIF (browsers often report no type), by extension.
const PICTURE_ACCEPT = "image/*,.heic,.heif,.avif";
const isPicture = (f) => f.type.startsWith("image/") || /\.(heic|heif|avif)$/i.test(f.name || "");

// h("div.cls", {onclick}, child, ...) -> element
function h(tag, attrs, ...kids) {
  const [name, ...cls] = tag.split(".");
  const el = document.createElement(name || "div");
  if (cls.length) el.className = cls.join(" ");
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "value") el.value = v;
    else if (v === true) el.setAttribute(k, "");
    else if (v !== false && v != null) el.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k != null && k !== false) el.append(k.nodeType ? k : document.createTextNode(k));
  return el;
}

let toastTimer;
function toast(msg, err) {
  const t = $("#toast");
  t.textContent = msg; t.className = "show" + (err ? " err" : "");
  clearTimeout(toastTimer); toastTimer = setTimeout(() => (t.className = ""), err ? 5000 : 2200);
}

async function api(path, opts = {}) {
  const headers = new Headers(opts.headers || {});
  if (S.token) headers.set("Authorization", "Bearer " + S.token);
  const r = await fetch(path, { ...opts, headers });
  if (r.status === 401) { askToken(); throw new Error("admin token required"); }
  return r;
}
async function apiJSON(path, opts) {
  const r = await api(path, opts);
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || r.statusText);
  return body;
}
async function errorOf(r) { return (await r.json().catch(() => ({}))).error || r.statusText; }

function askToken() {
  const dlg = $("#tokenDlg");
  if (dlg.open) return;
  $("#tokenInput").value = "";
  dlg.showModal();
  dlg.addEventListener("close", () => {
    if (dlg.returnValue === "ok" && $("#tokenInput").value) { S.token = $("#tokenInput").value; localStorage.setItem("edToken", S.token); route(); }
  }, { once: true });
}
$("#tokenBtn").onclick = askToken;

function ago(iso) {
  const t = Date.parse(iso);
  if (!t || new Date(t).getFullYear() < 2000) return "never";
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 90) return Math.round(s) + "s ago";
  if (s < 5400) return Math.round(s / 60) + " min ago";
  if (s < 129600) return Math.round(s / 3600) + " h ago";
  return Math.round(s / 86400) + " d ago";
}
const dur = (s) => (s % 3600 === 0 ? s / 3600 + " h" : s % 60 === 0 ? s / 60 + " min" : s + " s");

// ------------------------------------------------------------------ e-paper emulator

const capFor = (d) => (d.height > d.width ? 420 : 640);
function Emulator(display, scale, maxW) {
  const { width: w, height: hgt } = display;
  const sc = scale || Math.max(1, Math.floor(640 / w));
  const canvas = h("canvas", { width: w, height: hgt });
  canvas.style.width = w * sc + "px"; canvas.style.height = "auto"; canvas.style.maxWidth = "100%";
  canvas.style.aspectRatio = w + " / " + hgt;
  const ctx = canvas.getContext("2d");
  const bezel = h("div.bezel" + (hgt > w ? ".tall" : ""), {}, canvas);
  if (maxW) bezel.style.width = Math.min(w * sc + 20, maxW) + "px"; // scales down to fit, never up
  const el = h("div.stage", {}, bezel);
  let have = false, run = 0;
  const fill = (c) => { ctx.globalCompositeOperation = "source-over"; ctx.fillStyle = c; ctx.fillRect(0, 0, w, hgt); };
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  function paint(bmp) {
    ctx.globalCompositeOperation = "source-over"; ctx.drawImage(bmp, 0, 0);
    ctx.globalCompositeOperation = "multiply"; ctx.fillStyle = PAPER; ctx.fillRect(0, 0, w, hgt); // white -> paper
    ctx.globalCompositeOperation = "lighten"; ctx.fillStyle = INK; ctx.fillRect(0, 0, w, hgt); // black -> ink
    ctx.globalCompositeOperation = "source-over";
  }
  return {
    el, canvas,
    async show(blob) {
      const id = ++run;
      const bmp = await createImageBitmap(blob);
      if (have && $("#anim").checked) { // a full e-paper refresh flashes the panel
        for (const c of [INK, PAPER, INK, PAPER]) { fill(c); await sleep(90); if (id !== run) return; }
      }
      paint(bmp); have = true;
    },
  };
}

// ------------------------------------------------------------------ devices

function deviceCard(info) {
  const emu = Emulator(info.display, null, info.display.height > info.display.width ? 380 : 620);
  let mode = "device", lastHash = null, cur = info;
  const caption = h("div.sub", { style: "margin: 8px 0 0; text-align: center" });
  const meta = h("div.meta");
  const badge = h("span.badge");
  const pushed = h("span.badge.warn", { hidden: true });
  const screenSel = h("select");
  const secSel = h("select", {}, [[600, "10 min"], [3600, "1 h"], [86400, "24 h"]].map(([v, l]) => h("option", { value: v }, l)));
  const file = h("input", { type: "file", accept: PICTURE_ACCEPT, hidden: true, onchange: () => file.files[0] && sendImage(file.files[0]) });
  const seg = (m, label) => h("button", { class: "ghost", "data-m": m, onclick: () => { mode = m; lastHash = null; refreshFrame(); } }, label);

  async function refreshFrame() {
    for (const b of seg_els) b.style.background = b.dataset.m === mode ? "#262a2f" : "transparent";
    const fresh = mode === "now" || !cur.frame;
    const r = await api(`/api/devices/${encodeURIComponent(cur.id)}/frame${fresh ? "?fresh=1" : ""}`);
    if (!r.ok) { caption.textContent = await errorOf(r); return; }
    const hash = r.headers.get("X-Frame-Hash");
    const label = r.headers.get("X-Frame-Screen");
    caption.textContent = fresh ? `Rendered now: ${label}` : `Last sent to the device: ${label} (${ago(r.headers.get("X-Frame-At"))})`;
    if (hash !== lastHash) { lastHash = hash; await emu.show(await r.blob()); }
  }
  async function act(fn, ok) { try { await fn(); toast(ok); lastHash = null; await poll(); } catch (e) { toast(e.message, true); } }
  async function sendImage(f) {
    await act(async () => {
      const r = await api(`/api/devices/${encodeURIComponent(cur.id)}/image?seconds=${secSel.value}&name=${encodeURIComponent(f.name)}`, { method: "POST", body: f, headers: { "Content-Type": f.type || "application/octet-stream" } });
      if (!r.ok) throw new Error(await errorOf(r));
    }, `Image will show for ${dur(+secSel.value)} from the next wake`);
    file.value = "";
  }
  const call = (method, path, body) => async () => {
    const r = await api(path, { method, body: body && JSON.stringify(body), headers: body ? { "Content-Type": "application/json" } : {} });
    if (!r.ok) throw new Error(await errorOf(r));
  };
  const id = encodeURIComponent(info.id);

  const seg_els = [seg("device", "On device"), seg("now", "Render now")];
  const el = h("div.card", {},
    h("div.head", {}, h("span.name", {}, info.id), h("span.badge", {}, info.display.name || info.profile), badge, pushed),
    h("div.row", { style: "margin-bottom:8px" }, seg_els),
    emu.el, caption, meta,
    h("div.actions", {},
      screenSel,
      h("button", { onclick: () => act(call("POST", `/api/devices/${id}/override`, { screen: screenSel.value, seconds: +secSel.value }), `Pinned ${screenSel.value}`) }, "Pin screen"),
      h("button", { onclick: () => act(call("DELETE", `/api/devices/${id}/override`), "Back to the playlist") }, "Unpin")),
    h("div.actions", {},
      h("button", { onclick: () => file.click() }, "Push image"), file, h("span", { style: "color:var(--dim);align-self:center" }, "for"), secSel,
      h("button", { onclick: () => act(call("DELETE", `/api/devices/${id}/image`), "Pushed image removed") }, "Remove image")),
    h("div.actions", {}, h("button.danger", { onclick: () => confirm(`Make ${info.id} forget its Wi-Fi and server on its next wake?`) && act(call("POST", `/api/devices/${id}/reset`), "Reset queued") }, "Reset device")));
  el.addEventListener("dragover", (e) => e.preventDefault());
  el.addEventListener("drop", (e) => { e.preventDefault(); const f = e.dataTransfer.files[0]; f && isPicture(f) && sendImage(f); });

  async function fill(d) {
    cur = d;
    const seen = Date.parse(d.last_seen), age = (Date.now() - seen) / 1000, never = !seen || new Date(seen).getFullYear() < 2000;
    badge.textContent = never ? "never seen" : age < d.refresh * 2.5 ? "online" : "quiet " + ago(d.last_seen);
    badge.className = "badge " + (never ? "" : age < d.refresh * 2.5 ? "good" : "bad");
    pushed.hidden = !d.pushed; if (d.pushed) pushed.textContent = "image: " + d.pushed.name;
    const pct = d.battery_percent;
    meta.replaceChildren(
      ...[["Seen", ago(d.last_seen)], ["Wakes every", dur(d.refresh)], ["Panel", `${d.display.width}x${d.display.height}, ${d.display.levels === 2 ? "1-bit" : d.display.levels + " grays"}${d.display.rotate ? ", raw rotated " + d.display.rotate : ""}`],
        ["Signal", d.rssi != null ? d.rssi + " dBm" : "-"],
        ["Firmware", d.fw_version ? `${d.fw_version}${d.board ? " (" + d.board + ")" : ""}${d.firmware_latest && d.firmware_latest !== d.fw_version ? ", " + d.firmware_latest + " available" : ""}` : "-"],
        ["Battery", pct != null ? h("span", {}, `${pct}%${d.battery_voltage ? " (" + d.battery_voltage + " V)" : ""}`, h("div.bar", {}, h("i", { style: `width:${pct}%;background:${pct < 20 ? "var(--bad)" : "var(--good)"}` }))) : "-"],
      ].flatMap(([k, v]) => [h("span", {}, k), h("b", {}, v)]));
    const sel = screenSel.value;
    if (screenSel.options.length !== d.playlist.length) screenSel.replaceChildren(...d.playlist.map((s) => h("option", {}, s)));
    if (sel) screenSel.value = sel;
    await refreshFrame();
  }
  const poll = async () => { const list = await apiJSON("/api/devices"); const d = list.find((x) => x.id === info.id); if (d) await fill(d); };
  return { el, fill };
}

async function viewDevices(root) {
  root.append(h("h2", {}, "Devices"), h("p.sub", {}, "Each card is an emulator of the real panel, showing the exact pixels the device was sent. Drop an image on a card to push it."));
  const grid = h("div.grid"); root.append(grid);
  const cards = new Map();
  async function poll() {
    let list;
    try { list = await apiJSON("/api/devices"); } catch (e) { return; }
    if (!list.length && !cards.size) grid.replaceChildren(h("div.empty", {}, "No devices yet. Flash one and let it call /api/setup, or list it under devices: in the config."));
    for (const d of list) {
      let c = cards.get(d.id);
      if (!c) { if (!cards.size) grid.replaceChildren(); c = deviceCard(d); cards.set(d.id, c); grid.append(c.el); }
      await c.fill(d).catch(() => {});
    }
  }
  await poll();
  const t = setInterval(poll, 8000);
  S.cleanup.push(() => clearInterval(t));
}

// ------------------------------------------------------------------ studio

const SAMPLE = `type: rows
pad: 4
gap: 4
children:
  - type: cols
    flex: 3
    gap: 8
    children:
      - {type: value, label: Living room, entity: sensor.living_room_temperature}
      - {type: value, label: Power, entity: sensor.house_power, unit: W}
  - {type: rule, flex: 0.1}
  - type: cols
    gap: 8
    children:
      - {type: bar, label: Battery, entity: sensor.phone_battery}
      - {type: clock, time: "Mon 15:04", align: right}
`;

async function viewStudio(root) {
  const [profiles, screens] = await Promise.all([apiJSON("/api/profiles"), apiJSON("/api/screens")]);
  const saved = JSON.parse(localStorage.getItem("edStudio") || "{}");
  const prof = h("select", {}, profiles.map((p) => h("option", { value: p.name }, `${p.name} (${p.width}x${p.height})`)));
  prof.value = [saved.profile, "weact29", profiles[0].name].find((n) => profiles.some((p) => p.name === n));
  const load = h("select", {}, h("option", { value: "" }, "load a screen..."), screens.map((s) => h("option", {}, s.name)));
  const ta = h("textarea.mono", { rows: 26, spellcheck: false, value: saved.yaml || SAMPLE });
  const out = h("div"), msg = h("div");
  let emu, timer, busy = false, again = false;

  const display = () => profiles.find((p) => p.name === prof.value);
  function mount() { emu = Emulator(display(), null, capFor(display())); out.replaceChildren(emu.el); render(); }
  async function render() {
    if (busy) { again = true; return; }
    busy = true;
    localStorage.setItem("edStudio", JSON.stringify({ profile: prof.value, yaml: ta.value }));
    try {
      const r = await api("/api/render?profile=" + encodeURIComponent(prof.value), { method: "POST", body: ta.value, headers: { "Content-Type": "text/yaml" } });
      if (!r.ok) msg.replaceChildren(h("div.errbox", {}, await errorOf(r)));
      else {
        const w = r.headers.get("X-Render-Warnings");
        msg.replaceChildren(w ? h("div.warnbox", {}, w.split("; ").join("\n")) : "");
        await emu.show(await r.blob());
      }
    } catch (e) { msg.replaceChildren(h("div.errbox", {}, e.message)); }
    busy = false;
    if (again) { again = false; render(); }
  }
  prof.onchange = mount;
  ta.oninput = () => { clearTimeout(timer); timer = setTimeout(render, 350); };
  load.onchange = async () => {
    if (!load.value) return;
    const r = await api(`/api/screens/${encodeURIComponent(load.value)}/layout?profile=${encodeURIComponent(prof.value)}`);
    if (r.ok) { ta.value = await r.text(); render(); } else toast(await errorOf(r), true);
    load.value = "";
  };
  root.append(h("h2", {}, "Studio"), h("p.sub", {}, "Edit a layout and see the real panel output with live Home Assistant data. Nothing is saved to the server: copy the YAML into screens.<name>.root in your config."),
    h("div.split", {},
      h("div", {}, h("div.row", { style: "margin-bottom:8px" }, prof, load,
        h("button", { onclick: () => navigator.clipboard.writeText(ta.value).then(() => toast("Copied")) }, "Copy YAML")), ta),
      h("div", {}, out, msg)));
  mount();
  const t = setInterval(render, 20000); // live data
  S.cleanup.push(() => { clearInterval(t); clearTimeout(timer); });
}

// ------------------------------------------------------------------ image

async function viewImage(root) {
  const [profiles, devices] = await Promise.all([apiJSON("/api/profiles"), apiJSON("/api/devices")]);
  let blob = null, name = "image", emu, timer;
  const opt = (label, el) => h("label.field", {}, h("span", {}, label), el);
  const prof = h("select", {}, profiles.map((p) => h("option", { value: p.name }, `${p.name} (${p.width}x${p.height})`)));
  const dev = h("select", {}, devices.map((d) => h("option", { value: d.id }, d.id)));
  const fit = h("select", {}, ["contain", "cover", "stretch"].map((v) => h("option", {}, v)));
  const dither = h("select", {}, ["floyd_steinberg", "atkinson", "bayer", "none"].map((v) => h("option", {}, v)));
  const invert = h("input", { type: "checkbox" }), level = h("input", { type: "checkbox", checked: true });
  const secs = h("select", {}, [["", "until removed"], [600, "10 min"], [3600, "1 hour"], [86400, "24 hours"]].map(([v, l]) => h("option", { value: v }, l)));
  const out = h("div"), msg = h("div"), send = h("button.primary", { disabled: true }, "Send to device"), dl = h("button", { disabled: true }, "Download preview");
  const input = h("input", { type: "file", accept: PICTURE_ACCEPT, hidden: true, onchange: () => input.files[0] && setFile(input.files[0]) });
  const drop = h("div.drop", { onclick: () => input.click() }, "Drop an image here, click to choose, or paste from the clipboard");

  const qs = (extra = {}) => new URLSearchParams({ fit: fit.value, dither: dither.value, invert: invert.checked, auto_level: level.checked, ...extra });
  function mount() { const d = profiles.find((p) => p.name === prof.value); emu = Emulator(d, null, capFor(d)); out.replaceChildren(emu.el); preview(); }
  async function preview() {
    if (!blob) return;
    try {
      const r = await api(`/api/image/preview?profile=${encodeURIComponent(prof.value)}&${qs()}`, { method: "POST", body: blob, headers: { "Content-Type": blob.type || "application/octet-stream" } });
      if (!r.ok) { msg.replaceChildren(h("div.errbox", {}, await errorOf(r))); return; }
      msg.replaceChildren(); const png = await r.blob(); dl.onclick = () => h("a", { href: URL.createObjectURL(png), download: name.replace(/\.[^.]+$/, "") + "-" + prof.value + ".png" }).click();
      dl.disabled = false; await emu.show(png);
    } catch (e) { msg.replaceChildren(h("div.errbox", {}, e.message)); }
  }
  function setFile(f) { blob = f; name = f.name || "pasted image"; drop.textContent = name + " (click to change)"; send.disabled = !devices.length; preview(); }
  const later = () => { clearTimeout(timer); timer = setTimeout(preview, 200); };
  [prof, fit, dither, invert, level].forEach((e) => (e.onchange = e === prof ? mount : later));
  dev.onchange = () => { const d = devices.find((x) => x.id === dev.value); if (d) { prof.value = d.display.name; mount(); } };
  send.onclick = async () => {
    const q = qs({ name }); if (secs.value) q.set("seconds", secs.value);
    try {
      const r = await api(`/api/devices/${encodeURIComponent(dev.value)}/image?${q}`, { method: "POST", body: blob, headers: { "Content-Type": blob.type || "application/octet-stream" } });
      if (!r.ok) throw new Error(await errorOf(r));
      toast(`Pushed to ${dev.value}. It will show on the device's next wake.`);
    } catch (e) { toast(e.message, true); }
  };
  const paste = (e) => { const f = [...(e.clipboardData?.files || [])].find(isPicture); f && setFile(f); };
  document.addEventListener("paste", paste); S.cleanup.push(() => document.removeEventListener("paste", paste));
  drop.addEventListener("dragover", (e) => { e.preventDefault(); drop.classList.add("over"); });
  drop.addEventListener("dragleave", () => drop.classList.remove("over"));
  drop.addEventListener("drop", (e) => { e.preventDefault(); drop.classList.remove("over"); const f = e.dataTransfer.files[0]; f && setFile(f); });

  root.append(h("h2", {}, "Image"), h("p.sub", {}, "See how a picture will look on a panel, then send it to a device. It replaces the playlist until it expires or you remove it."),
    h("div.split", {}, h("div", {}, drop, input, h("div", { style: "margin-top:12px" }),
      opt("Preview as", prof), opt("Fit", fit), opt("Dither", dither),
      h("div.row", { style: "margin-bottom:10px" }, h("label.chk", {}, invert, " invert"), h("label.chk", {}, level, " auto contrast")),
      h("hr", { style: "border:0;border-top:1px solid var(--line);margin:14px 0" }),
      opt("Device", dev), opt("Show for", secs), h("div.row", {}, send, dl)),
      h("div", {}, out, msg)));
  if (devices.length) { prof.value = devices[0].display.name; }
  mount();
}

// ------------------------------------------------------------------ pictures

// The photos shown in the Scribe dashboard's picture box. One shows per day, rotating
// through the collection; each is converted on upload to exactly what the panel draws.
async function viewPictures(root) {
  const grid = h("div.pgrid"), info = h("p.sub");
  const urls = []; S.cleanup.push(() => urls.forEach((u) => URL.revokeObjectURL(u)));
  const fit = h("select", {}, [["cover", "Fill the box (crops the edges)"], ["contain", "Show the whole picture"]].map(([v, l]) => h("option", { value: v }, l)));
  const input = h("input", { type: "file", accept: PICTURE_ACCEPT, multiple: true, hidden: true, onchange: () => upload([...input.files]) });
  const drop = h("div.drop", { onclick: () => input.click() }, "Drop pictures here or click to choose. JPEG, PNG, WebP, GIF, BMP, TIFF or HEIC (iPhone photos).");
  drop.addEventListener("dragover", (e) => { e.preventDefault(); drop.classList.add("over"); });
  drop.addEventListener("dragleave", () => drop.classList.remove("over"));
  drop.addEventListener("drop", (e) => { e.preventDefault(); drop.classList.remove("over"); upload([...e.dataTransfer.files]); });

  async function upload(files) {
    let ok = 0;
    for (const f of files.filter(isPicture)) {
      drop.textContent = `Uploading ${f.name}...`;
      const r = await api(`/api/pictures?${new URLSearchParams({ fit: fit.value, name: f.name })}`, { method: "POST", body: f, headers: { "Content-Type": f.type || "application/octet-stream" } });
      if (r.ok) ok++; else toast(`${f.name}: ${await errorOf(r)}`, true);
    }
    drop.textContent = "Drop pictures here or click to choose. JPEG, PNG, WebP, GIF, BMP, TIFF or HEIC (iPhone photos).";
    input.value = "";
    if (ok) toast(ok === 1 ? "Picture added" : `${ok} pictures added`);
    load();
  }

  async function load() {
    const d = await apiJSON("/api/pictures");
    info.textContent = d.items.length
      ? `${d.items.length} ${d.items.length === 1 ? "picture" : "pictures"}. The dashboard shows one per day, rotating at midnight. Pictures are stored at ${d.width}x${d.height} in 16 grays, exactly as the Scribe draws them.`
      : "No pictures yet. The dashboard shows \"No picture set\" until you add one.";
    const cards = await Promise.all(d.items.map(async (it) => {
      const img = h("img.thumb", { alt: it.name });
      api(`/api/pictures/${it.id}/image`).then((r) => r.blob()).then((b) => { const u = URL.createObjectURL(b); urls.push(u); img.src = u; });
      return h("div.pic", {}, img,
        h("div.name", { title: it.name }, it.name),
        h("div.row", {}, h("span.when", {}, "added " + ago(it.added)), it.id === d.current ? h("span.badge.good", {}, "showing today") : null,
          h("div.spacer"),
          h("button.danger", { onclick: async () => {
            if (!confirm(`Remove ${it.name}?`)) return;
            const r = await api(`/api/pictures/${it.id}`, { method: "DELETE" });
            if (!r.ok) return toast(await errorOf(r), true);
            toast("Picture removed"); load();
          } }, "Remove")));
    }));
    grid.replaceChildren(...cards);
  }

  root.append(h("h2", {}, "Pictures"), info,
    h("div.card", {}, h("div.field", {}, h("span", {}, "When the picture is not the same shape as the box"), fit), drop, input), grid);
  await load();
}

// ------------------------------------------------------------------ firmware

async function viewFirmware(root) {
  const list = h("div");
  async function load() {
    const imgs = await apiJSON("/api/firmware");
    list.replaceChildren(imgs.length ? h("table", {}, h("tr", {}, ["Board", "Version", "Size", "MD5", ""].map((t) => h("th", {}, t))),
      imgs.map((i) => h("tr", {}, h("td", {}, i.board), h("td", {}, i.version), h("td", {}, (i.bytes / 1024).toFixed(0) + " KB"), h("td", {}, h("code", {}, i.md5.slice(0, 12))),
        h("td", {}, h("button.danger", { onclick: async () => { if (!confirm(`Delete ${i.board} ${i.version}?`)) return; await api(`/api/firmware/${i.board}/${i.version}`, { method: "DELETE" }); load(); } }, "Delete")))))
      : h("div.empty", {}, "No firmware uploaded yet."));
  }
  const board = h("select", {}, ["esp8266", "esp32s3"].map((b) => h("option", {}, b)));
  const ver = h("input", { placeholder: "0.1.1", pattern: "\\d+\\.\\d+\\.\\d+" });
  const file = h("input", { type: "file", accept: ".bin" });
  const up = h("button.primary", { onclick: async () => {
    if (!file.files[0] || !ver.value) return toast("Choose a .bin and a version", true);
    const r = await api(`/api/firmware/${board.value}/${encodeURIComponent(ver.value)}`, { method: "POST", body: file.files[0] });
    if (!r.ok) return toast(await errorOf(r), true);
    toast(`Uploaded ${board.value} ${ver.value}`); load();
  } }, "Upload");
  root.append(h("h2", {}, "Firmware"),
    h("p.sub", {}, "Over-the-air updates. A device that wakes while running an older version than the newest image for its board is told to update, once. Versions never downgrade."),
    h("div.card", {}, h("h3", {}, "Upload"), h("div.row", {}, board, ver, file, up),
      h("p.sub", { style: "margin-top:10px" }, "Build with ", h("code", {}, "make fw-esp8266"), " after raising FW_VERSION in platformio.ini, then upload ", h("code", {}, "firmware/.pio/build/<env>/firmware.bin"), ".")),
    h("div.card", { style: "margin-top:16px" }, h("h3", {}, "Available"), list));
  await load();
}

// ------------------------------------------------------------------ router

const views = { devices: viewDevices, studio: viewStudio, image: viewImage, pictures: viewPictures, firmware: viewFirmware };
async function route() {
  const name = location.hash.slice(1) in views ? location.hash.slice(1) : "devices";
  for (const f of S.cleanup.splice(0)) f();
  document.querySelectorAll("#nav a").forEach((a) => a.classList.toggle("on", a.dataset.view === name));
  const root = $("#view"); root.replaceChildren();
  try { await views[name](root); } catch (e) { if (e.message !== "admin token required") root.append(h("div.errbox", {}, e.message)); }
}
addEventListener("hashchange", route);
route();
