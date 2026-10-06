#!/usr/bin/env -S uv run -q --script
# /// script
# dependencies = ["trimesh", "numpy", "scipy", "manifold3d", "rtree"]
# ///
"""Fit check of the printed case against the REAL Wemos D1 mini v4 mesh (the STL that ships with the Amazon listing).

The Wemos STL is not one closed solid, so the checks use surface points of the Wemos tested against the (watertight) case
parts, plus closest-point distances.  Run from case/ after `onshape stl ref stl/ --parts "Case Front,Case Back"`.
"""
import sys
import numpy as np
import trimesh

WEMOS = "reference/amazon-wemos/model/wemos d1 mini V4.STL"
# STL frame -> case frame (derived from the STEP: parts face +Z, USB-C end at -X).
# ZOFF puts the Wemos board bottom at zRim - 7.2 (zRim = BAY_START + BAY_H in model.fs); PCB_TOP is the board face.
ZOFF = 6.12
PCB_TOP = 7.2
def to_case(p):
    p = np.asarray(p, float)
    return np.column_stack([237.604 - p[:, 2], 204.772 - p[:, 0], p[:, 1] + ZOFF])

front = trimesh.load("stl/Case_Front.stl")
back = trimesh.load("stl/Case_Back.stl")
wem = trimesh.load(WEMOS)
wem.vertices = to_case(wem.vertices)
print("front watertight", front.is_watertight, "back watertight", back.is_watertight)
print("wemos bbox in case frame", wem.bounds.round(3).tolist())

pts = wem.sample(150000)
pts = np.vstack([pts, wem.vertices])
fails = 0


def penetration(mesh, p):
    return int(mesh.contains(p).sum())


print("\n[1] real Wemos at its final position, penetration (points inside the case solid)")
for name, m in (("Case Front", front), ("Case Back", back)):
    n = penetration(m, pts)
    d = trimesh.proximity.closest_point(m, pts[::20])[1].min()
    print(f"  {name}: {n} points inside, closest distance {d:.3f} mm")
    fails += n > 0

print("\n[2] slide the real Wemos out toward -X (the USB end) beneath the lid, 1 mm steps over 50 mm")
bad = []
for i in range(0, 51):
    q = pts.copy()
    q[:, 0] -= i
    n = penetration(back, q)
    if n:
        bad.append((i, n))
print("  clear along the whole path" if not bad else f"  COLLIDES at steps (mm, points): {bad[:8]}")
fails += bool(bad)

print("\n[3] reset nub: push the nub bar toward the real switch and classify what it touches")
# the Wemos in board terms: along = from the USB end, across = from the centre line (+Y), h = above the PCB top
cy = 0.5 * (wem.bounds[0][1] + wem.bounds[1][1])
x0 = wem.bounds[0][0] + 0.15
def board(p):
    return np.column_stack([p[:, 0] - x0, p[:, 1] - cy, p[:, 2] - PCB_TOP])
edge_y = wem.bounds[1][1]                      # reset switch is on the +Y edge (rstPlus = true)
box = trimesh.creation.box(extents=[5.0, 7.0, 3.0])
box.apply_translation([x0 + 3.465 + 0.5, edge_y + 1.0, PCB_TOP + 0.745])
nub = trimesh.boolean.intersection([front, box], engine="manifold")
if nub.is_empty:
    print("  could not isolate the nub: FAIL")
    fails += 1
else:
    b = nub.bounds
    print(f"  nub: along {b[0][0]-x0:.2f}..{b[1][0]-x0:.2f}  across(tip) {b[0][1]-cy:.3f}  h {b[0][2]-PCB_TOP:.2f}..{b[1][2]-PCB_TOP:.2f}")
    print(f"  gap from nub tip to actuator tip (11.222): {b[0][1]-cy-11.222:.3f} mm")
    first = body = None
    for k in range(0, 61):
        step = k * 0.05
        moved = nub.copy()
        moved.apply_translation([0, -step, 0])
        hit = pts[moved.contains(pts)]
        if not len(hit):
            continue
        bh = board(hit)
        on_act = (bh[:, 0] > 2.55) & (bh[:, 0] < 4.38) & (bh[:, 1] > 10.4) & (bh[:, 2] > 0.37) & (bh[:, 2] < 1.12)
        if first is None:
            first = step
            print(f"  first contact after {step:.2f} mm: {on_act.sum()} of {len(hit)} points on the actuator" + ("" if on_act.all() else "  <-- touches something else"))
            if not on_act.all():
                fails += 1
        if (bh[:, 1] < 10.5).any():
            body = step
            break
    print("  no contact within 3 mm: FAIL" if first is None else f"  nub reaches the switch body (hard stop) after {body} mm of travel")
    fails += first is None

import os
print("\n[4] stand-in bodies exported from Onshape (TP4056 and battery from listing dimensions): reference/standins/")
if not os.path.isdir("reference/standins"):
    print("  skipped (run: onshape stl ref reference/standins/ --parts \"Ref TP4056,Ref Battery\")")
else:
    tp = trimesh.load("reference/standins/Ref_TP4056.stl")
    bat = trimesh.load("reference/standins/Ref_Battery.stl")
    both = trimesh.util.concatenate([front, back])
    # front vs back: the two printed parts must not overlap each other
    ov = trimesh.boolean.intersection([front, back], engine="manifold")
    vol = 0.0 if ov.is_empty else ov.volume
    print(f"  Case Front / Case Back overlap volume: {vol:.4f} mm3")
    fails += vol > 0.01
    # TP4056 slides out toward -X beneath the lid
    hits = []
    for i in range(0, 51):
        m = tp.copy(); m.apply_translation([-i, 0, 0])
        v = trimesh.boolean.intersection([m, back], engine="manifold")
        if not v.is_empty and v.volume > 0.001:
            hits.append((i, round(v.volume, 3)))
    print("  TP4056 stand-in slides out clear over 50 mm" if not hits else f"  TP4056 COLLIDES: {hits[:6]}")
    fails += bool(hits)
    # battery: grow the stand-in by absolute amounts, about its lid-side face, so growth goes toward the display
    # (the body is the 42 x 25 x 10 cell plus about 3.5 mm of protection board and lead on the Wemos side)
    size = bat.bounds[1] - bat.bounds[0]
    c = bat.bounds.mean(axis=0); top = bat.bounds[1][2]
    for grow in ((0, 0, 0), (0.5, 0.5, 0.5), (1.0, 1.0, 1.0)):
        m = bat.copy()
        m.apply_translation(-np.array([c[0], c[1], top]))
        m.apply_scale([(size[0] + grow[0]) / size[0], (size[1] + grow[1]) / size[1], (size[2] + grow[2]) / size[2]])
        m.apply_translation([c[0], c[1], top])
        v = trimesh.boolean.intersection([m, both], engine="manifold")
        vv = 0.0 if v.is_empty else v.volume
        print(f"  battery oversize by {grow[0]} x {grow[1]} x {grow[2]} mm: overlap {vv:.3f} mm3" + ("" if vv < 0.01 else "  <-- FAIL"))
        fails += vv >= 0.01

print("\nRESULT:", "PASS" if not fails else f"{fails} FAIL(S)")
sys.exit(1 if fails else 0)
