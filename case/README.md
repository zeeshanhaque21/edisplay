# Case for the Wemos D1 mini + WeAct 2.9" e-paper + LiPo

A two-part 3D-printed case: a front tray with a window for the panel and two front buttons, and a back lid with grooved rails that the electronics slide into.
Outer size 105.0 x 41.3 mm, 18.2 mm deep for the tray and 16.7 mm for the lid, with 3 mm rounded corners.
It was built in Onshape from a FeatureScript, around the manufacturer's own 3D model of the display board.

- Onshape document (public, because the free plan allows nothing else): <https://cad.onshape.com/documents/ac1dc627de1a42709f4c168a/w/0d73581df4ccbb87c9dc800f>
- Source of truth: [`model.fs`](model.fs). Every dimension is a named constant at the top.
- Print files: [`stl/`](stl) (each part as modelled) and [`print/`](print) (oriented for printing, with a combined `plate.stl`).

Status: the model builds, the parts are watertight, and the fit is checked against real geometry where it exists:

- The WeAct board is the manufacturer's STEP, checked for clashes inside Onshape.
- The Wemos is the real STL that ships with the Amazon listing, checked by [`verify_fit.py`](verify_fit.py): no penetration, slides out along a 50 mm path, and the reset nub lands on the real switch actuator.
- The TP4056, tactile switches and battery are stand-ins built from listing dimensions, so they carry extra clearance (see below).
**It has not been printed or test-fitted.** The "assumed" list below is where a first print is most likely to need a tweak.

## What is in the box

| Part | How it holds | Notes |
|---|---|---|
| `Case_Front` (tray) | Bezel plate with a window, a frame that locates the glass, four posts through the board's mounting holes | The board rests on the posts. |
| `Case_Back` (lid) | Friction lip with three snap bumps | Four corner bosses press on the back of the board, each with a recess for a post's pin. Grooved rails hold the Wemos and TP4056, and a cradle holds the battery. |

No screws are needed.
The board is clamped between the posts and the lid's bosses, and the lid is held by its lip and bumps.
If the lid rattles, stick a small piece of foam tape on each boss.

Buttons:

- **Two front buttons.**
  They are flex tabs cut into the bezel, in a 9.4 mm pod past the end of the display board opposite the Wemos.
  Each tab has a nub that presses a 6 x 6 mm tactile switch, and each switch sits in a sleeve on the lid.
  Wiring is in [the wiring guide](../docs/hardware/wiring.md).
- **Reset button.**
  A flex tab in the +Y long wall near the USB end, with a bar-shaped nub aimed at the Wemos's reset switch.
  The switch is a small side-facing tactile switch whose actuator (1.72 x 0.65 mm) pokes out 0.75 mm toward the board edge, 3.47 mm from the USB end.
  The nub stops 0.4 mm short of the actuator tip, so tolerance cannot hold the switch pressed.
  The nub is wider than the actuator, so after 1.15 mm of travel it lands on the switch body, which is a hard stop that cannot crush the switch.
  `rstPlus` picks which long side carries it (default on, from the Wemos STL).
  The big white box with a slot on the other edge is the I2C connector, not the switch.

Inside the back bay, from the panel outward:

1. The panel board.
2. The TP4056 charger, on top of the Wemos, starting past the Wemos's USB-C connector.
3. The Wemos D1 mini v4, at the USB end, with its USB-C port at a notch in the end wall.
4. The battery, beside them, in its cradle.

The Wemos and TP4056 slide into their rails from the USB end of the lid, before the front is closed.
The rails are 1.8 mm thick and the lid's lip is only 2.4 mm deep so the boards slide in beneath it.
Slide fits: the Wemos (1.0 mm board) sits in a 1.6 mm slot, the TP4056 in a 1.8 mm slot because those PCBs vary, with 0.3 mm of side clearance.
The Wemos can slide back about 3 mm toward the USB end once the case is closed, so a cable pulled out cannot drag it far.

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
| Wemos D1 mini v4 | 33.5 x 25.5 x 1.0 mm board, USB-C 9.64 wide and 3.15 above the board | Measured from the real Wemos STEP and STL supplied with the Amazon listing |
| Wemos reset switch | Body 4.37 x 2.09 x 1.5 mm on the +Y edge, actuator 1.72 x 0.65 mm, tip 1.53 mm inside the board edge | Measured from the STL. The nub is verified against the real mesh. |
| **TP4056 module** | 26.3 x 17.1 x 1.0 mm, 3.3 mm tall | Length and width from the listing, layout from the Handsontec datasheet. Height **assumed**. |
| **Tactile switches** | 6 x 6 x 3.5 mm body, 0.8 mm actuator | **Assumed**, the common size. |
| **Battery** | 25 x 10 x 42 mm listed. The pocket takes up to 43.4 x 26.4 x 11.2 mm | Cradle has 0.7 mm clearance per side and the pocket is 1.0 mm deeper than the listed thickness, because LiPo cells swell and vary. |
| **USB notch** | 14 wide x 8.0 tall | Generous guess for a USB-C plug with its moulded boot. |

Print the front tray first.
It should print in around an hour (an estimate) and answers the questions that matter most: does the board seat on the posts, and is the window over the picture?

## Before you assemble

- Remove the 8-pin header from the panel board and solder the wires straight onto its pads.
  The header stands 8.5 mm tall and would hit the Wemos.
  The model has it removed (`removeHeader`, on by default).
- Use short flexible wire. There is no room for connectors. See [the wiring guide](../docs/hardware/wiring.md).
- Check that your Wemos is the LOLIN D1 mini v4 with USB-C. A v3 or a clone has the switch elsewhere; deploy with `-p rstPlus=false` and re-run `verify_fit.py` against its model.
- Measure your own TP4056 and tactile switches. If they differ, edit the constants at the top of `model.fs` and redeploy (below).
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

`print/plate.stl` places both on one 220 x 41 mm plate.
Print them one at a time if your bed is smaller than that.

Fit allowances: lip gap 0.15 mm, snap bumps 0.35 mm of interference, 0.3 mm clearance around the board.
These are typical FDM values from the Onshape skill's defaults and have not been tuned for your printer.

## Changing it

The constants at the top of `model.fs` set the sizes.
The feature has seven parameters: three lengths (wall thickness, clearance around the board, window margin) and four switches (`rstPlus`, `removeHeader`, show reference parts, exploded view).

```sh
cd case
onshape deploy model.fs --into ref -p wall="1.6 mm" -p clr="0.3 mm" -p winMargin="1.5 mm" -p rstPlus=true -p removeHeader=true -p showRef=true -p explode=false
onshape clash ref --only "Case,Ref"                        # nothing overlaps in Onshape
onshape stl ref stl/ --parts "Case Front,Case Back"        # export
onshape stl ref reference/standins/ --parts "Ref TP4056,Ref Battery"
./verify_fit.py                                            # real-mesh fit check, see below
```

Onshape's free plan throttles API calls hard (HTTP 429 after a handful, recovering after several minutes).
Leave a minute between steps if you hit it.

`verify_fit.py` needs the Wemos STL from the Amazon listing in `reference/amazon-wemos/model/`, which is gitignored.
It checks, against the real mesh:

1. No Wemos surface point lies inside either case part, and the closest approach.
2. The Wemos slides out along a 50 mm path under the lid without touching it.
3. The reset nub's first contact is on the switch actuator, at the designed 0.4 mm, with a hard stop on the switch body after 1.15 mm.
4. The TP4056 stand-in slides out clear, and a battery up to 1.0 mm oversize in every dimension still fits.

`ref` is the part studio that holds the imported WeAct board.
Turn on the exploded view (`-p explode=true`) to slide the lid aside and see both inner faces.
The `Ref ...` bodies are stand-ins for the glass, Wemos, TP4056 and battery, so clashes can be checked.
They are not part of the printed parts.

With `removeHeader` on (the default) the check reports no clashes.

## Not done

- Wall or desk mounting. There is no keyhole or stand yet.
- A light pipe for the charger's LEDs, so the charging state is not visible from outside.
- Anything beyond a clash check: no tolerance test print and no stress analysis.
