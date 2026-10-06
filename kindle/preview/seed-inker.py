"""Seed one editable, synthetic Scribe layout in the localhost-only Inker sandbox.

No real account data or credentials are used. Reruns preserve user design edits.
Run: python3 kindle/preview/seed-inker.py
"""

import base64
import json
import os
from pathlib import Path
import struct
import sys
import urllib.request
import zlib

BASE = "http://127.0.0.1:8097/api"
NAME = "Scribe - 6 AM to midnight (16 grays, live clocks)"


def design(templates, dots):
    widgets = []

    def add(kind, x, y, width, height, config):
        widgets.append(dict(templateId=templates[kind], x=x, y=y,
                            width=width, height=height,
                            zIndex={"rectangle": 0, "divider": 1, "image": 2, "text": 3, "clock": 4}[kind], config=config))

    def text(value, x, y, width, size=24, bold=False, height=None):
        add("text", x, y, width, height or size * 2,
            dict(text=value, fontFamily="sans-serif", fontSize=size,
                 fontWeight="bold" if bold else "normal", color="#000000", textAlign="left"))

    def rule(y):
        add("divider", 70, y, 2340, 3,
            dict(orientation="horizontal", color="#000000", thickness=2, style="solid"))

    def button(label, x, y, width):
        add("rectangle", x, y, width, 86,
            dict(backgroundColor="#FFFFFF", borderColor="#000000", borderWidth=2))
        text(label, x + 22, y + 18, width - 44, 34, True, 50)

    def rect(x, y, width, height, fill="#FFFFFF", border=0):
        add("rectangle", x, y, width, height,
            dict(backgroundColor=fill, borderColor="#000000", borderWidth=border))

    text("FOCUS & FAMILY", 70, 28, 800, 36, True)
    text("NOW", 1000, 32, 110, 30, True, 46)
    add("clock", 1110, 18, 350, 66,
        dict(timezone="America/Los_Angeles", format="12h", showSeconds=False,
             fontSize=42, fontFamily="sans-serif", textAlign="left"))
    text("Tuesday, October 6", 1510, 28, 620, 34)
    text("Exit to reading", 2150, 28, 270, 32)
    text("25:00", 70, 94, 460, 116, True, 158)
    text("Ready to focus", 565, 106, 720, 48, True)
    text("Choose an event or name your task", 565, 169, 820, 32)
    button("Start focus", 1430, 119, 320)
    button("Name / recent", 1780, 119, 340)
    button("25 / 5 min", 2150, 119, 270)
    rule(275)
    text("FOCUS LOG", 100, 306, 850, 50, True)
    text("Actual time / 1h 45m today", 100, 378, 850, 34)
    text("CALENDAR", 1430, 306, 620, 50, True)
    text("Primary / Layla / Akkasuddin", 1430, 378, 1000, 32)
    button("+ Event", 2150, 309, 270)

    def ordinate(minutes):
        return round(510 + (minutes - 6 * 60) * 1190 / (18 * 60))

    # One chronological scale for both sides; narrow bars encode real duration.
    rect(1238, 510, 4, 1190, "#000000")
    for hour in range(6, 25):
        y = ordinate(hour * 60)
        rect(1225, y, 30, 2, "#000000")
        label = f"{hour % 12 or 12} {'AM' if hour < 12 or hour == 24 else 'PM'}"
        rect(1295, y - 25, 125, 50)
        widgets[-1]["zIndex"] = 5
        text(label, 1300, y - 20, 130, 28, height=40)
        widgets[-1]["zIndex"] = 6

    samples = [
        ("focus", 550, 575, "Project planning", "09:10 - 09:35 / 25 min"),
        ("focus", 620, 645, "Deep work", "10:20 - 10:45 / 25 min"),
        ("focus", 780, 805, "Inbox and admin", "13:00 - 13:25 / 25 min"),
        ("focus", 970, 1000, "Follow-ups", "16:10 - 16:40 / 30 min"),
        ("calendar", 540, 585, "Project planning", "09:00 - 09:45 / Primary"),
        ("calendar", 690, 735, "Family lunch", "11:30 - 12:15 / Layla"),
        ("calendar", 810, 870, "Catch up", "13:30 - 14:30 / Akkasuddin"),
        ("calendar", 960, 1020, "School pickup", "16:00 - 17:00 / Layla"),
    ]
    for side, start, end, title, detail in samples:
        y, end_y = ordinate(start), ordinate(end)
        left = side == "focus"
        x = 100 if left else 1430
        rect(x, y - 8, 970, 68, "#F0F0F0" if left else "#FFFFFF", 2)
        text(title, x + 24, y - 6, 920, 32, True, 36)
        text(detail, x + 24, y + 28, 920, 26, height=30)
        rect(1070 if left else 1240, y, 170 if left else 190, 2, "#000000")
        rect(1216 if left else 1253, y, 12, end_y - y, "#777777" if left else "#FFFFFF", 2)
        rect(1216 if left else 1240, end_y, 24 if left else 25, 2, "#000000")
        add("image", 1234, y - 6, 12, 12, {"url": dots[side]})

    add("clock", 1212, 482, 56, 1246,
        dict(display="timelineAnalog", timezone="America/Los_Angeles"))
    widgets[-1]["zIndex"] = 50
    text("Filled dot / tracked focus", 100, 1764, 650, 28, height=42)
    text("Open dot / scheduled event", 1430, 1764, 590, 28, height=42)
    text("NEST 79 F / Cool 77 F", 2040, 1764, 380, 30, True, 42)
    text("16-LEVEL GRAYSCALE / sample events / live clocks / controls not connected", 70, 1814, 2250, 26, height=42)
    result = dict(name=NAME, description="2480x1860 landscape, 16 gray levels. Shared 6 AM to midnight timeline and live clocks in America/Los_Angeles. Synthetic events only.",
                  width=2480, height=1860, background="#FFFFFF", widgets=widgets)
    assert all(w["x"] >= 0 and w["y"] >= 0 and w["x"] + w["width"] <= 2480
               and w["y"] + w["height"] <= 1860 for w in widgets)
    assert sum(end - start for side, start, end, *_ in samples if side == "focus") == 105
    assert len([w for w in widgets if w["templateId"] == templates["image"]]) == 8
    assert ordinate(360) == 510 and ordinate(1440) == 1700
    assert len([w for w in widgets if w["templateId"] == templates["clock"]]) == 2
    return result


def call(path, body=None, token=None, method=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    request = urllib.request.Request(BASE + path, headers=headers, method=method,
                                     data=None if body is None else json.dumps(body).encode())
    with urllib.request.urlopen(request, timeout=60) as response:
        return json.load(response)["data"]


def upload_dot(side, token):
    # Two tiny, deterministic grayscale PNGs, made in memory and uploaded normally.
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    pixels = bytearray()
    for y in range(24):
        pixels.append(0)
        for x in range(24):
            radius2 = (x - 11.5) ** 2 + (y - 11.5) ** 2
            pixels.append(0 if radius2 <= 100 and (side == "focus" or radius2 >= 49) else 255)
    image = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 24, 24, 8, 0, 0, 0, 0))
             + chunk(b"IDAT", zlib.compress(pixels)) + chunk(b"IEND", b""))
    return upload_png("/screen-designs/upload-widget-image", "file", side + "-dot.png", image, token)["url"]


def upload_png(path, field, filename, image, token):
    boundary = "edisplay-image-upload"
    body = (f'--{boundary}\r\nContent-Disposition: form-data; name="{field}"; filename="{filename}"\r\n'
            'Content-Type: image/png\r\n\r\n').encode() + image + f"\r\n--{boundary}--\r\n".encode()
    request = urllib.request.Request(BASE + path, data=body,
                                     headers={"Authorization": "Bearer " + token,
                                              "Content-Type": "multipart/form-data; boundary=" + boundary})
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)["data"]


if __name__ == "__main__":
    token = call("/auth/login", {"pin": os.environ.get("INKER_REVIEW_PIN", "1111")})["token"]
    templates = {w["name"]: w["id"] for w in call("/widget-templates", token=token)["items"]}
    design(templates, {"focus": "/test-focus.png", "calendar": "/test-calendar.png"})
    existing = call("/screen-designs?limit=100", token=token)["items"]
    screen = next((s for s in existing if s["name"] == NAME), None)
    if screen is None:
        dots = {side: upload_dot(side, token) for side in ("focus", "calendar")}
        payload = design(templates, dots)
        screen = call("/screen-designs", payload, token)
    saved = call(f"/screen-designs/{screen['id']}", token=token)
    assert (saved["width"], saved["height"]) == (2480, 1860)
    assert len(saved["widgets"]) > 0
    rendered = call(f"/screen-designs/{screen['id']}/render", token=token)
    image = base64.b64decode(rendered["data"], validate=True)
    assert image[:8] == b"\x89PNG\r\n\x1a\n"
    assert struct.unpack(">II", image[16:24]) == (2480, 1860)
    if "--check-pixels" in sys.argv:
        import io
        from datetime import datetime
        from zoneinfo import ZoneInfo
        from PIL import Image

        raster = Image.open(io.BytesIO(image)).convert("L")
        levels = {v for _, v in raster.getcolors(raster.width * raster.height)}
        assert 2 < len(levels) <= 16 and levels <= set(range(0, 256, 17))
        assert raster.getpixel((0, 0)) == 255
        analog = next(w for w in saved['widgets'] if w['config'].get('display') == 'timelineAnalog')
        scale_top = analog['y'] + analog['width'] / 2
        scale_height = analog['config'].get('timelineHeight', 1190)
        band_y = round(scale_top + (550 - 360) * scale_height / 1080) + 3
        assert 0 < raster.getpixel((1221, band_y)) < 255
        now = datetime.now(ZoneInfo("America/Los_Angeles"))
        now_y = scale_top + (now.hour * 60 + now.minute - 360) * scale_height / 1080
        for start, expected in [(550, 0), (620, 0), (780, 0), (970, 0),
                                (540, 255), (690, 255), (810, 255), (960, 255)]:
            y = round(scale_top + (start - 360) * scale_height / 1080)
            if now.hour < 6 or abs(y - now_y) > 31:
                assert raster.getpixel((1240, y)) == expected
        strong = any(w['config'].get('backgroundColor') == '#666666' for w in saved['widgets'])
        if strong or any(w['config'].get('backgroundColor') == '#888888' for w in saved['widgets']):
            faces = [w for w in saved['widgets'] if w['height'] == 86 and w['config'].get('borderWidth') == 2]
            assert len(faces) == 4
            for face in faces:
                x, y, width, height = (face[k] for k in ('x', 'y', 'width', 'height'))
                assert raster.getpixel((x + width + 2, y + 20)) == (102 if strong else 136)
                assert raster.getpixel((x + 20, y + height + 2)) == (102 if strong else 136)
                assert raster.getpixel((x + width - 4, y + 20)) == (187 if strong else 221)
                assert raster.getpixel((x + 20, y + height - 4)) == (187 if strong else 221)
                if strong:
                    assert raster.getpixel((x + 20, y + 8)) == 238
                    assert raster.getpixel((x + 20, y + 3)) == 255
            print('Raised-button pixel checks passed: four hard grayscale shadows and bevels.')
        print(f"Sample pixel checks passed: {len(levels)} gray levels, white background and unobscured start dots.")
    print(f"Real Inker render verified: 2480x1860 PNG, {len(image)} bytes.")
    print(f"Editable sample ready: screen {screen['id']}, {len(saved['widgets'])} widgets, 2480x1860.")
    if "--publish-sample" in sys.argv:
        capture = Path(__file__).resolve().parents[1] / "reference/inker-preview-data/captures" / f"capture_{screen['id']}.png"
        if saved.get("captureUrl") is not None or capture.exists():
            raise RuntimeError("Capture already exists; refusing to overwrite it.")
        result = upload_png(f"/screen-designs/{screen['id']}/upload-capture", "image", "sample.png", image, token)
        print("Grayscale native-resolution sample:", BASE.removesuffix("/api") + result["captureUrl"])
