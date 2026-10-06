# Case for the Wemos D1 mini + WeAct 2.9" e-paper + LiPo

A two-part 3D-printed case: a front tray with a window for the panel, and a back lid that holds the electronics.
Outer size 95.6 x 41.3 mm, 18.9 mm deep for the tray and 15.7 mm for the lid, with 3 mm rounded corners.
It was built in Onshape from a FeatureScript, around the manufacturer's own 3D model of the display board.

- Onshape document (public, because the free plan allows nothing else): <https://cad.onshape.com/documents/ac1dc627de1a42709f4c168a/w/0d73581df4ccbb87c9dc800f>
- Source of truth: [`model.fs`](model.fs). Every dimension is a named constant at the top.
- Print files: [`stl/`](stl) (each part as modelled) and [`print/`](print) (oriented for printing, with a combined `plate.stl`).

Status: the model builds, the parts are watertight, and a clash check found nothing overlapping.
**It has not been printed or test-fitted.** The "assumed" list below is where a first print is most likely to need a tweak.

## What is in the box

| Part | How it holds | Notes |
|---|---|---|
| `Case_Front` (tray) | Bezel plate with a window, a frame that locates the glass, four posts that pass through the board's mounting holes | The board rests on the posts. |
| `Case_Back` (lid) | Friction lip with three snap bumps | Four corner bosses press on the back of the board and each has a recess for the post's pin. A cradle holds the battery and two rails guide the Wemos. |

No screws are needed.
The board is clamped between the posts and the lid's bosses, and the lid is held by its lip and bumps.
If the lid rattles, stick a small piece of foam tape on each boss.

Inside the back bay, from the panel outward:

1. The panel board.
2. The TP4056 charger, stacked on top of the Wemos.
3. The Wemos D1 mini, at the left end, with its USB port at a notch in the end wall.
4. The battery, beside them, in its cradle.

## Measured, taken from datasheets, and assumed

| Item | Value | Where it came from |
|---|---|---|
| Board outline | 91.8 x 37.5 x 1.69 mm | Measured from WeAct's official STEP file |
| Mounting holes | 86.2 x 31.9 mm apart, 3.2 mm diameter, 2.8 mm from each edge | Measured from the STEP. Pin clearance to the hole wall measured at 0.196 mm. |
| Glass | 79.0 x 36.7 x 1.05 mm | Published panel outline. Not in the STEP. |
| Active area | 66.89 x 29.05 mm | Published panel outline |
| Battery | 25 x 10 x 42 mm | The Amazon listing |
| **Glass sits centred on the board** | | **Assumed.** It matches a rough measurement of WeAct's outline drawing (6.4 mm margins). |
| **Active area is centred on the glass** | | **Assumed.** The window is 1.5 mm larger than the active area on every side to allow for error. If the picture looks off-centre, change `winMargin` or shift the window. |
| **Gap between glass and board** | 0.5 mm | **Assumed** (foam). It sets how tall the posts' shoulders are. |
| **Wemos D1 mini** | 34.2 x 25.6 x 6.0 mm | Length and width are Wemos's published size. The 6.0 mm height is an estimate. |
| **TP4056 module** | 26 x 17 x 4.0 mm | **Assumed.** Modules vary. |
| **USB notch** | 14 wide x 8.5 tall | Generous guess for a USB-C or micro plug with its moulded boot. |

Print the front tray first.
It should print in around an hour (an estimate) and answers the questions that matter most: does the board seat on the posts, and is the window over the picture?

## Before you assemble

- Remove the 8-pin header from the panel board, or at least cut its pins flush. It stands 8.5 mm tall and would hit the Wemos.
- Wire the panel's pads directly with short flexible wire. There is no room for connectors. See [the wiring guide](../docs/hardware/wiring.md).
- Measure your own Wemos and TP4056. If they differ, edit the constants at the top of `model.fs` and redeploy (below).
- The battery's plug and polarity need checking before anything is connected. See the wiring guide.

## Printing

| Setting | Suggestion |
|---|---|
| Material | PLA or PETG |
| Layer height | 0.2 mm |
| Walls | 3 perimeters (1.2 mm minimum, the case wall is 1.6 mm) |
| Infill | 15 to 20 % |
| Supports | None |
| Tray orientation | Front face down. The window and the 1 mm front edge round-over are on the bed. |
| Lid orientation | Outer face down. The lip, bosses and cradle point up. |

`print/plate.stl` places both on one 201 x 41 mm plate.
Print them one at a time if your bed is smaller than that.

Fit allowances: lip gap 0.15 mm, snap bumps 0.35 mm of interference, 0.3 mm clearance around the board.
These are typical FDM values from the Onshape skill's defaults and have not been tuned for your printer.

## Changing it

The constants at the top of `model.fs` set the sizes.
The feature has five parameters: three lengths (wall thickness, clearance around the board, window margin) and two switches (show reference parts, exploded view).

```sh
cd case
onshape deploy model.fs --into ref -p winMargin="1.5 mm"   # rebuild in Onshape
onshape clash ref --only "Case,Ref"                        # prove nothing overlaps
onshape stl ref stl/ --parts "Case Front,Case Back"        # export
```

`ref` is the part studio that holds the imported WeAct board.
Turn on the exploded view (`-p explode=true`) to slide the lid aside and see both inner faces.
The `Ref ...` bodies are stand-ins for the glass, Wemos, TP4056 and battery, so clashes can be checked.
They are not part of the printed parts.

The only clash the check reports is the Wemos against the board's header pins, which are removed during assembly.

## Not done

- Wall or desk mounting. There is no keyhole or stand yet.
- A hole for the optional forget-Wi-Fi button.
- A light pipe for the charger's LEDs, so the charging state is not visible from outside.
- Anything beyond a clash check: no tolerance test print and no stress analysis.
