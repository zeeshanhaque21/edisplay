FeatureScript 2641;
import(path : "onshape/std/geometry.fs", version : "2641.0");

// edisplay case v2: a front tray and a back lid around the WeAct 2.9" e-paper module, a Wemos D1 mini v4
// (USB-C), a TP4056 charger and a 1100 mAh LiPo, with two front buttons and a reset button.
// Everything is positioned around the imported WeAct STEP (part studio "ref").
//
// Axes (part-studio frame, as the STEP lands): the WeAct board's component face is +Z, its display face is -Z.
// The viewer looks from -Z. Z = 0 is the back face of the WeAct PCB. X runs along the long side.
//
// SOURCES
//  measured from the WeAct STEP:      PCB 91.8 x 37.5 x 1.69, holes 86.2 x 31.9 apart, 2.8 mm from the edges
//  WeAct / panel outline:             glass 79.0 x 36.7 x 1.05, active area 66.89 x 29.05
//  Wemos D1 mini v4 STEP (supplied):  board 33.5 x 25.5 x 1.0, all parts on the top face and a flat underside; USB-C 9.64 wide,
//                                     3.15 above the board; reset switch a 6.33 x 3.69 x 2.5 box on one long edge with a
//                                     5.7 x 1.9 x 2.3 slot open toward that edge (so it is pressed from the side);
//                                     I2C connector on the opposite edge; header pads 8.2 mm from the USB end, 2.54 pitch.
//  TP4056 module listing/datasheet:   26.3 x 17.1, 1 mm PCB, micro-USB at one end; layout from the Handsontec datasheet
//  Amazon listing:                    battery 25 x 10 x 42
//  Reset switch: measured from the Wemos STL, mapped into this frame (parts +Z, USB-C end at -X): it is on the +Y edge
//  (rstPlus = true); its actuator is 1.72 x 0.65 mm, tip 1.53 mm inside the board edge. The big slotted box is the I2C connector.
// (the next two lines are stale notes about the I2C connector, kept for the measurements)
// NOT VERIFIED:
//  glass centred on the board, active area
//  centred on the glass, TP4056 height 3.3 above the board, tact switch 6 x 6 x 3.5 body + 0.8 actuator.

const mm = millimeter;

// ---- measured from the WeAct STEP
const PCB_X0 = 174.764 * mm;
const PCB_Y0 = 148.012 * mm;
const PCB_L = 91.8 * mm;
const PCB_W = 37.5 * mm;
const PCB_T = 1.69 * mm;
const HOLE_X0 = 177.56 * mm;
const HOLE_X1 = 263.76 * mm;
const HOLE_Y0 = 150.81 * mm;
const HOLE_Y1 = 182.71 * mm;

// ---- panel
const GLASS_L = 79.0 * mm;
const GLASS_W = 36.7 * mm;
const GLASS_T = 1.05 * mm;
const AA_L = 66.89 * mm;
const AA_W = 29.05 * mm;
const FOAM = 0.5 * mm;

// ---- Wemos D1 mini v4 (measured from the supplied STEP)
const W_L = 33.5 * mm;
const W_W = 25.5 * mm;
const W_PCB = 1.0 * mm;
const W_USB_W = 9.64 * mm;
const W_USB_L = 8.21 * mm;              // includes 0.15 mm overhang past the board end
const W_USB_H = 3.15 * mm;
const W_I2C_FROM_USB = 3.63 * mm;       // I2C connector (6.33 long, open toward its long edge), centre along the board
const W_I2C_L = 6.33 * mm;
const W_I2C_T = 3.69 * mm;              // inward from 0.19 mm inside the edge
const W_I2C_H = 2.5 * mm;
const W_I2C_SLOT_Z = 1.25 * mm;
// reset switch (measured from the STL): body along 1.283..5.647 from the USB end, 8.380..10.472 from the centre line, 1.5 tall;
// actuator along 2.606..4.324, tip 11.222 from the centre line (1.53 inside the board edge), 0.419..1.070 above the board
const W_RST_ALONG = 3.465 * mm;         // actuator centre, along the board from the USB end
const W_RST_BODY_X0 = 1.283 * mm;
const W_RST_BODY_X1 = 5.647 * mm;
const W_RST_BODY_IN = 8.380 * mm;
const W_RST_BODY_OUT = 10.472 * mm;
const W_RST_BODY_H = 1.5 * mm;
const W_RST_ACT_X0 = 2.606 * mm;
const W_RST_ACT_X1 = 4.324 * mm;
const W_RST_ACT_TIP = 11.222 * mm;
const W_RST_ACT_Z0 = 0.419 * mm;
const W_RST_ACT_Z1 = 1.070 * mm;
const NUB_GAP = 0.4 * mm;               // nub tip to actuator tip at rest (the switch is never held pressed by tolerance)
const NUB_W = 2.8 * mm;                 // along the board: wider than the 1.72 actuator, stops on the switch body
const NUB_H = 1.0 * mm;
const W_PAD_FIRST = 8.2 * mm;           // first header pad, from the USB end
const W_CORNER = 3.5 * mm;              // antenna-end corner radius

// ---- TP4056 module
const TP_L = 26.3 * mm;
const TP_W = 17.1 * mm;
const TP_PCB = 1.0 * mm;
const TP_TOP = 3.3 * mm;                // micro-USB shell height above the board
const TP_BOT = 1.1 * mm;                // solder tails, brings the total to the listed 5.6

// ---- battery
const BAT_L = 42.0 * mm;
const BAT_W = 25.0 * mm;
const BAT_T = 10.0 * mm;

// ---- tact switch (6 x 6 x 4.3 class)
const SW_BODY = 6.0 * mm;
const SW_H = 3.5 * mm;
const SW_ACT_H = 0.8 * mm;

// ---- case
const BEZEL_T = 1.6 * mm;
const LID_T = 1.6 * mm;
const BAY_START = 1.6 * mm;
const BAY_H = 11.8 * mm;               // 10.0 mm cell + 1.0 mm for swelling and tolerance
const LIP_D = 2.4 * mm;                 // shallow enough that boards slide in beneath it (the Wemos reset switch clears it by 0.3 mm)
const LIP_T = 1.2 * mm;
const LIP_GAP = 0.15 * mm;
const POST_R = 2.5 * mm;
const PIN_R = 1.4 * mm;
const RECESS_R = 1.7 * mm;
const USB_W = 14.0 * mm;
const USB_H = 8.0 * mm;
const POD_IN = 9.4 * mm;                // inner width of the button pod beyond the board's right edge
const TAB = 8.0 * mm;                   // front button tab
const SLOT = 0.5 * mm;                  // flex-tab U slot
const RAIL_T = 1.8 * mm;
const RAIL_SLOT = 0.9 * mm;             // how far the slot cuts into a rail (boards engage 0.6, so 0.3 lateral clearance)

function bx(context is Context, id is Id, x0, x1, y0, y1, z0, z1)
{
    fCuboid(context, id, { "corner1" : vector(x0, y0, z0), "corner2" : vector(x1, y1, z1) });
}

function cylZ(context is Context, id is Id, x, y, z0, z1, r)
{
    fCylinder(context, id, { "bottomCenter" : vector(x, y, z0), "topCenter" : vector(x, y, z1), "radius" : r });
}

function cylY(context is Context, id is Id, x, y0, y1, z, r)
{
    fCylinder(context, id, { "bottomCenter" : vector(x, y0, z), "topCenter" : vector(x, y1, z), "radius" : r });
}

function cylX(context is Context, id is Id, x0, x1, y, z, r)
{
    fCylinder(context, id, { "bottomCenter" : vector(x0, y, z), "topCenter" : vector(x1, y, z), "radius" : r });
}

function nameBody(context is Context, q is Query, n is string)
{
    setProperty(context, { "entities" : q, "propertyType" : PropertyType.NAME, "value" : n });
}

// union of the bodies created under a list of ids, into the first
function mergeInto(context is Context, base is Id, opId is Id, target is Query, ids is array)
{
    var qs = [];
    for (var s in ids)
        qs = append(qs, qCreatedBy(base + s, EntityType.BODY));
    join(context, opId, target, qUnion(qs));
}

// ---------------------------------------------------------------------------------------------------
// Reference models. Only dimensions listed in the header are spec; everything else is a plausible envelope.
// ---------------------------------------------------------------------------------------------------

// Wemos D1 mini v4. USB end at x0 (-X), antenna end at x0 + W_L. Parts face +Z (the board's flat underside is -Z).
// side = +1 or -1 picks the long edge that carries the reset switch; the I2C connector is on the other.
function buildWemos(context is Context, id is Id, x0, cy, zTop, side)
{
    const x1 = x0 + W_L;
    const halfW = W_W / 2;
    bx(context, id + "pcb", x0, x1, cy - halfW, cy + halfW, zTop - W_PCB, zTop);
    const pcb = qCreatedBy(id + "pcb", EntityType.BODY);
    const vEdges = qParallelEdges(qCreatedBy(id + "pcb", EntityType.EDGE), vector(0, 0, 1));
    opFillet(context, id + "fAnt", { "entities" : qUnion([qWithinRadius(vEdges, vector(x1, cy - halfW, zTop), 1 * mm), qWithinRadius(vEdges, vector(x1, cy + halfW, zTop), 1 * mm)]), "radius" : W_CORNER });

    // holes: 16 header pads (22.86 apart) and two 2.0 mm mounting holes at the antenna end
    var tools = [];
    for (var i = 0; i < 8; i += 1)
    {
        for (var s = 0; s < 2; s += 1)
        {
            cylZ(context, id + ("hp" ~ i ~ "_" ~ s), x0 + W_PAD_FIRST + 2.54 * mm * i, cy + (s == 0 ? -11.43 : 11.43) * mm, zTop - W_PCB - 0.1 * mm, zTop + 0.1 * mm, 0.45 * mm);
            tools = append(tools, qCreatedBy(id + ("hp" ~ i ~ "_" ~ s), EntityType.BODY));
        }
    }
    for (var s = 0; s < 2; s += 1)
    {
        cylZ(context, id + ("mh" ~ s), x1 - 3.1 * mm, cy + (s == 0 ? -10.2 : 10.2) * mm, zTop - W_PCB - 0.1 * mm, zTop + 0.1 * mm, 1.0 * mm);
        tools = append(tools, qCreatedBy(id + ("mh" ~ s), EntityType.BODY));
    }
    cut(context, id + "holes", pcb, qUnion(tools));

    // USB-C
    roundedBox(context, id + "usb", x0 - 0.15 * mm, x0 - 0.15 * mm + W_USB_L, cy - W_USB_W / 2, cy + W_USB_W / 2, zTop, zTop + W_USB_H, 0.8 * mm);

    // I2C connector (the big slotted box) on the edge opposite the reset switch, its slot opening out of that edge
    const bigSide = -side;
    const edgeY = cy + bigSide * halfW;
    const swA = edgeY - bigSide * 0.19 * mm;
    const swB = edgeY - bigSide * (0.19 * mm + W_I2C_T);
    bx(context, id + "i2c", x0 + W_I2C_FROM_USB - W_I2C_L / 2, x0 + W_I2C_FROM_USB + W_I2C_L / 2, min(swA, swB), max(swA, swB), zTop, zTop + W_I2C_H);
    const sa = swA + bigSide * 0.1 * mm;
    const sb = swA - bigSide * 2.3 * mm;
    bx(context, id + "i2cP", x0 + W_I2C_FROM_USB - 2.865 * mm, x0 + W_I2C_FROM_USB + 2.865 * mm, min(sa, sb), max(sa, sb), zTop + W_I2C_SLOT_Z - 0.95 * mm, zTop + W_I2C_SLOT_Z + 0.95 * mm);
    cut(context, id + "i2cCut", qCreatedBy(id + "i2c", EntityType.BODY), qCreatedBy(id + "i2cP", EntityType.BODY));

    // reset switch on the `side` edge: a small body and its actuator, which pokes out toward the board edge
    const rA = cy + side * W_RST_BODY_IN;
    const rB = cy + side * W_RST_BODY_OUT;
    bx(context, id + "sw", x0 + W_RST_BODY_X0, x0 + W_RST_BODY_X1, min(rA, rB), max(rA, rB), zTop, zTop + W_RST_BODY_H);
    const tA = cy + side * W_RST_BODY_OUT;
    const tB = cy + side * W_RST_ACT_TIP;
    bx(context, id + "swAct", x0 + W_RST_ACT_X0, x0 + W_RST_ACT_X1, min(tA, tB) - 0.05 * mm, max(tA, tB), zTop + W_RST_ACT_Z0, zTop + W_RST_ACT_Z1);

    // everything else on the board is under 1 mm: one envelope (approximate)
    bx(context, id + "chips", x0 + 9.5 * mm, x1 - 4 * mm, cy - 7.5 * mm, cy + 7.5 * mm, zTop, zTop + 1.0 * mm);
    mergeInto(context, id, id + "merge", pcb, ["usb", "i2c", "sw", "swAct", "chips"]);
}

// TP4056 module. Micro-USB at the +X end, input pads there; battery and output pads at the -X end. Parts face +Z.
function buildTp(context is Context, id is Id, x0, cy, zTop)
{
    const x1 = x0 + TP_L;
    roundedBox(context, id + "pcb", x0, x1, cy - TP_W / 2, cy + TP_W / 2, zTop - TP_PCB, zTop, 0.8 * mm);
    const pcb = qCreatedBy(id + "pcb", EntityType.BODY);
    bx(context, id + "usb", x1 - 5.0 * mm, x1 + 0.9 * mm, cy - 3.75 * mm, cy + 3.75 * mm, zTop, zTop + TP_TOP);
    bx(context, id + "ic", x0 + 8 * mm, x0 + 12.9 * mm, cy - 1.95 * mm, cy + 1.95 * mm, zTop, zTop + 1.5 * mm);
    bx(context, id + "dw", x0 + 3 * mm, x0 + 5.9 * mm, cy + 2 * mm, cy + 3.6 * mm, zTop, zTop + 1.1 * mm);
    bx(context, id + "fs", x0 + 3 * mm, x0 + 7.4 * mm, cy - 3 * mm, cy, zTop, zTop + 1.1 * mm);
    bx(context, id + "led1", x0 + 14 * mm, x0 + 16 * mm, cy + 5.5 * mm, cy + 6.75 * mm, zTop, zTop + 0.7 * mm);
    bx(context, id + "led2", x0 + 14 * mm, x0 + 16 * mm, cy + 3.5 * mm, cy + 4.75 * mm, zTop, zTop + 0.7 * mm);
    mergeInto(context, id, id + "merge", pcb, ["usb", "ic", "dw", "fs", "led1", "led2"]);
}

// LiPo pouch with protection board at the -X end. Only a stub of the lead is modelled (the real one is 70 mm).
function buildBattery(context is Context, id is Id, x0, cy, zBack)
{
    const zF = zBack - BAT_T;
    bx(context, id + "cell", x0 + 6 * mm, x0 + BAT_L, cy - BAT_W / 2, cy + BAT_W / 2, zF, zBack);
    opFillet(context, id + "fil", { "entities" : qCreatedBy(id + "cell", EntityType.EDGE), "radius" : 1.2 * mm });
    const cell = qCreatedBy(id + "cell", EntityType.BODY);
    bx(context, id + "pcm", x0, x0 + 6.2 * mm, cy - 11.5 * mm, cy + 11.5 * mm, zF + 2 * mm, zF + 2 * mm + 3 * mm);
    cylX(context, id + "lead", x0 - 3.5 * mm, x0 + 0.5 * mm, cy, zF + 3.5 * mm, 1.2 * mm);
    mergeInto(context, id, id + "merge", cell, ["pcm", "lead"]);
}

// 6 x 6 tact switch, actuator toward -Z, legs toward +Z.
function buildSwitch(context is Context, id is Id, x, y, zActTop)
{
    const zBodyF = zActTop + SW_ACT_H;
    bx(context, id + "body", x - SW_BODY / 2, x + SW_BODY / 2, y - SW_BODY / 2, y + SW_BODY / 2, zBodyF, zBodyF + SW_H);
    const body = qCreatedBy(id + "body", EntityType.BODY);
    cylZ(context, id + "act", x, y, zActTop, zBodyF + 0.1 * mm, 1.75 * mm);
    var legs = ["act"];
    for (var i = 0; i < 4; i += 1)
    {
        bx(context, id + ("leg" ~ i), x + (i < 2 ? -2.25 : 1.75) * mm, x + (i < 2 ? -1.75 : 2.25) * mm, y + ((i % 2 == 0) ? -3.25 : 2.75) * mm, y + ((i % 2 == 0) ? -2.75 : 3.25) * mm, zBodyF + SW_H - 0.1 * mm, zBodyF + SW_H + 3 * mm);
        legs = append(legs, "leg" ~ i);
    }
    mergeInto(context, id, id + "merge", body, legs);
}

// Rail with a slot cut into its inner face: the board edge slides in from -X. A closed rail stops the board at its +X end
// (the slot ends 0.8 mm short of x1); an open one lets the board pass through.
// side = +1 or -1 picks which side of the centreline; yIn is where the rail's inner face is.
function groove(context is Context, id is Id, x0, x1, side, cy, yIn, zFace, zLow, sz0, sz1, closed is boolean)
{
    const ya = cy + side * yIn;
    const yb = cy + side * (yIn + RAIL_T);
    bx(context, id + "r", x0, x1, min(ya, yb), max(ya, yb), zLow, zFace + 0.1 * mm);
    const sa = cy + side * (yIn - 0.05 * mm);
    const sb = cy + side * (yIn + RAIL_SLOT);
    bx(context, id + "s", x0 - 0.1 * mm, closed ? x1 - 0.8 * mm : x1 + 0.1 * mm, min(sa, sb), max(sa, sb), sz0, sz1);
    cut(context, id + "c", qCreatedBy(id + "r", EntityType.BODY), qCreatedBy(id + "s", EntityType.BODY));
}

function railQ(id is Id) returns Query
{
    return qCreatedBy(id + "r", EntityType.BODY);
}

annotation { "Feature Type Name" : "edisplay case" }
export const edisplayCase = defineFeature(function(context is Context, id is Id, definition is map)
    precondition
    {
        annotation { "Name" : "Wall thickness" }
        isLength(definition.wall, { (millimeter) : [1.2, 1.6, 4.0] } as LengthBoundSpec);

        annotation { "Name" : "Cavity clearance around the PCB" }
        isLength(definition.clr, { (millimeter) : [0.1, 0.3, 1.0] } as LengthBoundSpec);

        annotation { "Name" : "Window margin around the active area" }
        isLength(definition.winMargin, { (millimeter) : [0.0, 1.5, 4.0] } as LengthBoundSpec);

        annotation { "Name" : "Reset switch is on the +Y side of the Wemos", "Default" : true }
        definition.rstPlus is boolean;

        annotation { "Name" : "Remove the WeAct pin header (wires are soldered straight to the board)", "Default" : true }
        definition.removeHeader is boolean;

        annotation { "Name" : "Show reference parts" }
        definition.showRef is boolean;

        annotation { "Name" : "Exploded view (slides the lid aside, for inspection)" }
        definition.explode is boolean;
    }
    {
        const wall = definition.wall;
        const clr = definition.clr;

        // the WeAct module's 8-pin header stands 8.5 mm tall; it is removed and wires go straight onto the pads
        if (definition.removeHeader)
        {
            // found by its bounding box (part names cannot be read while a feature regenerates):
            // 5.08 x 10.16 x 11.5 mm, z from -3 to 8.5, at the board's -X edge
            for (var hb in evaluateQuery(context, qEverything(EntityType.BODY)))
            {
                var hbb = evBox3d(context, { "topology" : hb, "tight" : true });
                if (abs(hbb.minCorner[0] - 175.424 * mm) < 0.05 * mm && abs(hbb.maxCorner[0] - 180.504 * mm) < 0.05 * mm &&
                    abs(hbb.minCorner[1] - 161.682 * mm) < 0.05 * mm && abs(hbb.maxCorner[2] - 8.5 * mm) < 0.05 * mm)
                    opDeleteBodies(context, id + "delHeader", { "entities" : hb });
            }
        }

        // ---- frame
        const pcbCx = PCB_X0 + PCB_L / 2;
        const pcbCy = PCB_Y0 + PCB_W / 2;
        const pcbFrontZ = -PCB_T;
        const glassFrontZ = pcbFrontZ - FOAM - GLASS_T;
        const zFront = glassFrontZ - BEZEL_T;
        const zRim = BAY_START + BAY_H;
        const lidBackZ = zRim + LID_T;

        const cavX0 = PCB_X0 - clr;
        const cavX1 = PCB_X0 + PCB_L + clr;
        const podX1 = cavX1 + POD_IN;                  // the cavity runs on past the board to hold the buttons
        const cavY0 = PCB_Y0 - clr;
        const cavY1 = PCB_Y0 + PCB_W + clr;
        const outX0 = cavX0 - wall;
        const outX1 = podX1 + wall;
        const outY0 = cavY0 - wall;
        const outY1 = cavY1 + wall;

        const holes = [vector(HOLE_X0, HOLE_Y0), vector(HOLE_X0, HOLE_Y1), vector(HOLE_X1, HOLE_Y0), vector(HOLE_X1, HOLE_Y1)];

        // ---- bay layout. Depth is measured from the lid's inner face, toward the panel.
        //  battery  : depth 0.2 .. 10.2, beside the boards
        //  TP4056   : parts face the lid, board plane at depth 3.6 .. 4.8
        //  Wemos    : parts face the lid, board plane at depth 6.2 .. 7.2, under the TP4056
        const rest = 0.2 * mm;
        const wx0 = cavX0 + 3.0 * mm;                 // USB end
        const wx1 = wx0 + W_L;
        const wTop = zRim - 6.2 * mm;                 // Wemos board face that carries the parts
        const tx0 = wx0 + 8.6 * mm;                  // starts past the Wemos USB-C (8.06 mm long), micro-USB toward +X
        const tx1 = tx0 + TP_L;
        const tTop = zRim - 3.6 * mm;
        const bx0 = wx1 + 4.0 * mm;
        const bzB = zRim - rest;
        const rstSide = definition.rstPlus ? 1 : -1;
        const nubX = wx0 + W_RST_ALONG;                   // centred on the switch actuator
        const plungerZ = wTop + (W_RST_ACT_Z0 + W_RST_ACT_Z1) / 2;   // centre height of the actuator

        // =================== FRONT TRAY
        roundedBox(context, id + "tray", outX0, outX1, outY0, outY1, zFront, zRim, 3 * mm);
        opFillet(context, id + "trayFil", { "entities" : edgesOnPlane(qCreatedBy(id + "tray", EntityType.BODY), zFront), "radius" : 1.0 * mm });
        const tray = qCreatedBy(id + "tray", EntityType.BODY);

        roundedBox(context, id + "cav", cavX0, podX1, cavY0, cavY1, glassFrontZ, zRim + 0.5 * mm, 1.4 * mm);
        cut(context, id + "cutCav", tray, qCreatedBy(id + "cav", EntityType.BODY));

        // window over the active area
        const wl = AA_L + 2 * definition.winMargin;
        const ww = AA_W + 2 * definition.winMargin;
        bx(context, id + "win", pcbCx - wl / 2, pcbCx + wl / 2, pcbCy - ww / 2, pcbCy + ww / 2, zFront - 1 * mm, glassFrontZ + 0.1 * mm);
        cut(context, id + "cutWin", tray, qCreatedBy(id + "win", EntityType.BODY));

        // USB notch through the left wall, open toward the rim so the lid closes it
        const usbY0 = pcbCy - USB_W / 2;
        const usbY1 = pcbCy + USB_W / 2;
        bx(context, id + "usbT", outX0 - 0.1 * mm, cavX0 + 0.2 * mm, usbY0, usbY1, zRim - USB_H, zRim + 0.1 * mm);
        cut(context, id + "cutUsbT", tray, qCreatedBy(id + "usbT", EntityType.BODY));

        // snap grooves (match the lid bumps)
        const bumpZ = zRim - LIP_D / 2;
        const bumpR = 0.5 * mm;
        const bumpCx = pcbCx + 15 * mm;
        fCylinder(context, id + "gRight", { "bottomCenter" : vector(podX1, pcbCy - 6 * mm, bumpZ), "topCenter" : vector(podX1, pcbCy + 6 * mm, bumpZ), "radius" : bumpR });
        cylX(context, id + "gTop", bumpCx - 7 * mm, bumpCx + 7 * mm, cavY1, bumpZ, bumpR);
        cylX(context, id + "gBot", bumpCx - 7 * mm, bumpCx + 7 * mm, cavY0, bumpZ, bumpR);
        cut(context, id + "cutGroove", tray, qUnion([qCreatedBy(id + "gRight", EntityType.BODY), qCreatedBy(id + "gTop", EntityType.BODY), qCreatedBy(id + "gBot", EntityType.BODY)]));

        // glass locating blocks
        const gx0 = pcbCx - GLASS_L / 2;
        const gx1 = pcbCx + GLASS_L / 2;
        bx(context, id + "gbL", gx0 - 0.3 * mm - 1.2 * mm, gx0 - 0.3 * mm, cavY0 + 0.01 * mm, cavY1 - 0.01 * mm, glassFrontZ - 0.1 * mm, glassFrontZ + GLASS_T);
        bx(context, id + "gbR", gx1 + 0.3 * mm, gx1 + 0.3 * mm + 1.2 * mm, cavY0 + 0.01 * mm, cavY1 - 0.01 * mm, glassFrontZ - 0.1 * mm, glassFrontZ + GLASS_T);
        join(context, id + "joinGB", tray, qUnion([qCreatedBy(id + "gbL", EntityType.BODY), qCreatedBy(id + "gbR", EntityType.BODY)]));

        // posts: shoulder the PCB rests on, pin through the PCB hole
        for (var i = 0; i < 4; i += 1)
        {
            cylZ(context, id + ("sh" ~ i), holes[i][0], holes[i][1], glassFrontZ - 0.1 * mm, pcbFrontZ - 0.02 * mm, POST_R);
            cylZ(context, id + ("pin" ~ i), holes[i][0], holes[i][1], pcbFrontZ - 0.1 * mm, 0.8 * mm, PIN_R);
        }
        mergeInto(context, id, id + "mergeP", tray, ["sh0", "sh1", "sh2", "sh3", "pin0", "pin1", "pin2", "pin3"]);

        // two front buttons: flex tabs in the bezel, hinged on the +X side, each with a nub over a tact switch
        const tabX = cavX1 + POD_IN / 2;
        const tabYs = [pcbCy - 9.5 * mm, pcbCy + 9.5 * mm];
        const nubTipZ = glassFrontZ + 1.0 * mm;
        for (var k = 0; k < 2; k += 1)
        {
            const ty = tabYs[k];
            bx(context, id + ("fsL" ~ k), tabX - TAB / 2 - SLOT, tabX - TAB / 2, ty - TAB / 2 - SLOT, ty + TAB / 2 + SLOT, zFront - 0.1 * mm, glassFrontZ + 0.1 * mm);
            bx(context, id + ("fsA" ~ k), tabX - TAB / 2 - SLOT, tabX + TAB / 2, ty + TAB / 2, ty + TAB / 2 + SLOT, zFront - 0.1 * mm, glassFrontZ + 0.1 * mm);
            bx(context, id + ("fsB" ~ k), tabX - TAB / 2 - SLOT, tabX + TAB / 2, ty - TAB / 2 - SLOT, ty - TAB / 2, zFront - 0.1 * mm, glassFrontZ + 0.1 * mm);
            bx(context, id + ("fhg" ~ k), tabX + TAB / 2 - 0.7 * mm, tabX + TAB / 2 + 0.7 * mm, ty - TAB / 2, ty + TAB / 2, zFront - 0.1 * mm, zFront + 0.7 * mm);
            cut(context, id + ("fcut" ~ k), tray, qUnion([qCreatedBy(id + ("fsL" ~ k), EntityType.BODY), qCreatedBy(id + ("fsA" ~ k), EntityType.BODY), qCreatedBy(id + ("fsB" ~ k), EntityType.BODY), qCreatedBy(id + ("fhg" ~ k), EntityType.BODY)]));
            cylZ(context, id + ("nub" ~ k), tabX, ty, glassFrontZ - 0.1 * mm, nubTipZ, 1.5 * mm);
            join(context, id + ("fnub" ~ k), tray, qCreatedBy(id + ("nub" ~ k), EntityType.BODY));
        }

        // reset button: a flex tab in the long wall on the switch side, hinged at its panel-side (-Z) edge, with a bar-shaped
        // nub aimed at the switch's actuator (dimensions measured from the Wemos STL). The nub stops NUB_GAP short of the
        // actuator tip, so the switch is never held pressed by tolerance, and it is wider than the actuator so it lands
        // on the switch body after 0.75 mm more, which is a hard stop.
        const rt = 4.6 * mm;
        const wy0 = rstSide > 0 ? cavY1 - 0.1 * mm : outY0 - 0.1 * mm;
        const wy1 = rstSide > 0 ? outY1 + 0.1 * mm : cavY0 + 0.1 * mm;
        bx(context, id + "rtL", nubX - rt / 2 - SLOT, nubX - rt / 2, wy0, wy1, plungerZ - rt / 2, plungerZ + rt / 2 + SLOT);
        bx(context, id + "rtR", nubX + rt / 2, nubX + rt / 2 + SLOT, wy0, wy1, plungerZ - rt / 2, plungerZ + rt / 2 + SLOT);
        bx(context, id + "rtT", nubX - rt / 2 - SLOT, nubX + rt / 2 + SLOT, wy0, wy1, plungerZ + rt / 2, plungerZ + rt / 2 + SLOT);
        const hy0 = rstSide > 0 ? outY1 - 0.7 * mm : outY0 - 0.1 * mm;
        const hy1 = rstSide > 0 ? outY1 + 0.1 * mm : outY0 + 0.7 * mm;
        bx(context, id + "rtH", nubX - rt / 2, nubX + rt / 2, hy0, hy1, plungerZ - rt / 2 - 0.7 * mm, plungerZ - rt / 2 + 0.7 * mm);
        const nubTip = pcbCy + rstSide * (W_RST_ACT_TIP + NUB_GAP);
        const nubRoot = (rstSide > 0 ? cavY1 : cavY0) + rstSide * 0.1 * mm;
        // the bar's near edge is trimmed to clear the lid's corner boss (centre 2.8 mm from the board end, radius POST_R)
        const nubX0 = max(nubX - NUB_W / 2, PCB_X0 + 2.8 * mm + POST_R + 0.35 * mm);
        bx(context, id + "rtN", nubX0, nubX + NUB_W / 2 + 0.5 * mm, min(nubTip, nubRoot), max(nubTip, nubRoot), plungerZ - NUB_H / 2, plungerZ + NUB_H / 2);
        cut(context, id + "rtCut", tray, qUnion([qCreatedBy(id + "rtL", EntityType.BODY), qCreatedBy(id + "rtR", EntityType.BODY), qCreatedBy(id + "rtT", EntityType.BODY), qCreatedBy(id + "rtH", EntityType.BODY)]));
        join(context, id + "rtJoin", tray, qCreatedBy(id + "rtN", EntityType.BODY));
        nameBody(context, tray, "Case Front");

        // =================== BACK LID
        roundedBox(context, id + "lid", outX0, outX1, outY0, outY1, zRim, lidBackZ, 3 * mm);
        opFillet(context, id + "lidFil", { "entities" : edgesOnPlane(qCreatedBy(id + "lid", EntityType.BODY), lidBackZ), "radius" : 0.8 * mm });
        const lid = qCreatedBy(id + "lid", EntityType.BODY);

        // lip that slides inside the tray wall
        roundedBox(context, id + "lipO", cavX0 + LIP_GAP, podX1 - LIP_GAP, cavY0 + LIP_GAP, cavY1 - LIP_GAP, zRim - LIP_D, zRim + 0.1 * mm, 1.2 * mm);
        const lip = qCreatedBy(id + "lipO", EntityType.BODY);
        bx(context, id + "lipI", cavX0 + LIP_GAP + LIP_T, podX1 - LIP_GAP - LIP_T, cavY0 + LIP_GAP + LIP_T, cavY1 - LIP_GAP - LIP_T, zRim - LIP_D - 0.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "lipHollow", lip, qCreatedBy(id + "lipI", EntityType.BODY));
        bx(context, id + "usbL", cavX0 - 0.1 * mm, cavX0 + LIP_GAP + LIP_T + 0.2 * mm, usbY0, usbY1, zRim - LIP_D - 0.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "lipUsb", lip, qCreatedBy(id + "usbL", EntityType.BODY));

        // snap bumps
        fCylinder(context, id + "bRight", { "bottomCenter" : vector(podX1 - LIP_GAP, pcbCy - 6 * mm, bumpZ), "topCenter" : vector(podX1 - LIP_GAP, pcbCy + 6 * mm, bumpZ), "radius" : bumpR });
        cylX(context, id + "bTop", bumpCx - 7 * mm, bumpCx + 7 * mm, cavY1 - LIP_GAP, bumpZ, bumpR);
        cylX(context, id + "bBot", bumpCx - 7 * mm, bumpCx + 7 * mm, cavY0 + LIP_GAP, bumpZ, bumpR);

        // bosses that clamp the PCB from behind
        for (var i = 0; i < 4; i += 1)
        {
            cylZ(context, id + ("bo" ~ i), holes[i][0], holes[i][1], 0 * mm, zRim + 0.1 * mm, POST_R);
            cylZ(context, id + ("re" ~ i), holes[i][0], holes[i][1], -0.1 * mm, 1.5 * mm, RECESS_R);
        }
        mergeInto(context, id, id + "mergeQ", lip, ["bRight", "bTop", "bBot", "bo0", "bo1", "bo2", "bo3"]);
        cut(context, id + "cutRecess", lip, qUnion([qCreatedBy(id + "re0", EntityType.BODY), qCreatedBy(id + "re1", EntityType.BODY), qCreatedBy(id + "re2", EntityType.BODY), qCreatedBy(id + "re3", EntityType.BODY)]));

        // ---- grooves: rails on the lid face with slots the board edges slide into
        // Wemos: two closed segments at the antenna end (the stop), and one open segment on the I2C side just past
        // the notch the board has there. The switch side has no rail near the USB end, where the reset nub works.
        const wYin = W_W / 2 - 0.6 * mm;
        const wLow = zRim - 8.2 * mm;
        const wS0 = zRim - 7.5 * mm;                  // slide fit: 1.0 mm board in a 1.6 mm slot, 0.3 mm each side
        const wS1 = zRim - 5.9 * mm;
        var railQs = [];
        for (var s = 0; s < 2; s += 1)
        {
            const side = s == 0 ? 1 : -1;
            groove(context, id + ("wA" ~ s), wx1 - 9.5 * mm, wx1 - 0.5 * mm, side, pcbCy, wYin, zRim, wLow, wS0, wS1, true);   // stop: the R3.5 corner reaches wx1 - 1.54 at the slot, closed end at wx1 - 1.3
            railQs = append(railQs, railQ(id + ("wA" ~ s)));
        }
        groove(context, id + "wB", wx0 + 7.6 * mm, wx0 + 13.0 * mm, -rstSide, pcbCy, wYin, zRim, wLow, wS0, wS1, false);
        railQs = append(railQs, railQ(id + "wB"));
        // TP4056: one segment at its +X end on each side
        const tYin = TP_W / 2 - 0.6 * mm;
        for (var s = 0; s < 2; s += 1)
        {
            const side = s == 0 ? 1 : -1;
            groove(context, id + ("tA" ~ s), tx1 - 10.3 * mm, tx1 + 1.0 * mm, side, pcbCy, tYin, zRim, zRim - 5.6 * mm, zRim - 5.0 * mm, zRim - 3.2 * mm, true);   // 1.8 mm slot: TP4056 PCBs are 1.0 to 1.4 mm
            railQs = append(railQs, railQ(id + ("tA" ~ s)));
        }

        // battery cradle, open on the Wemos side for the lead
        const cr = 0.7 * mm;                          // LiPo cells vary by about 0.5 mm in length and width
        const bx1 = bx0 + BAT_L;
        roundedBox(context, id + "cradO", bx0 - cr - 1.2 * mm, bx1 + cr + 1.2 * mm, pcbCy - BAT_W / 2 - cr - 1.2 * mm, pcbCy + BAT_W / 2 + cr + 1.2 * mm, zRim - 6 * mm, zRim + 0.1 * mm, 0 * mm);
        bx(context, id + "cradI", bx0 - cr, bx1 + cr, pcbCy - BAT_W / 2 - cr, pcbCy + BAT_W / 2 + cr, zRim - 6.1 * mm, zRim + 0.2 * mm);
        bx(context, id + "cradGap", bx0 - cr - 1.4 * mm, bx0 - cr + 0.1 * mm, pcbCy - 5 * mm, pcbCy + 5 * mm, zRim - 6.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "cradHollow", qCreatedBy(id + "cradO", EntityType.BODY), qUnion([qCreatedBy(id + "cradI", EntityType.BODY), qCreatedBy(id + "cradGap", EntityType.BODY)]));
        railQs = append(railQs, qCreatedBy(id + "cradO", EntityType.BODY));

        // switch sleeves on the lid, each with a post that presses the switch forward against its tab
        const swActTopZ = nubTipZ + 0.15 * mm;
        const swBackZ = swActTopZ + SW_ACT_H + SW_H;
        for (var k = 0; k < 2; k += 1)
        {
            const ty = tabYs[k];
            const si = SW_BODY / 2 + 0.55 * mm;      // room for the legs, which stand 0.25 mm proud of the body
            const so = si + 1.0 * mm;
            bx(context, id + ("slO" ~ k), tabX - so, tabX + so, ty - so, ty + so, swActTopZ + SW_ACT_H - 0.4 * mm, zRim + 0.1 * mm);
            bx(context, id + ("slI" ~ k), tabX - si, tabX + si, ty - si, ty + si, swActTopZ + SW_ACT_H - 0.5 * mm, zRim + 0.2 * mm);
            bx(context, id + ("slW" ~ k), tabX - so - 0.1 * mm, tabX - si + 0.1 * mm, ty - 2 * mm, ty + 2 * mm, swBackZ - 4.5 * mm, swBackZ + 4 * mm);
            cut(context, id + ("slH" ~ k), qCreatedBy(id + ("slO" ~ k), EntityType.BODY), qUnion([qCreatedBy(id + ("slI" ~ k), EntityType.BODY), qCreatedBy(id + ("slW" ~ k), EntityType.BODY)]));
            cylZ(context, id + ("slP" ~ k), tabX, ty, swBackZ + 0.02 * mm, zRim + 0.1 * mm, 1.6 * mm);
            railQs = append(railQs, qCreatedBy(id + ("slO" ~ k), EntityType.BODY));
            railQs = append(railQs, qCreatedBy(id + ("slP" ~ k), EntityType.BODY));
        }
        join(context, id + "joinLid", lid, lip);
        join(context, id + "mergeZ", lid, qUnion(railQs));   // rails, cradle and switch posts stand on the plate

        nameBody(context, lid, "Case Back");
        if (definition.explode)
            opTransform(context, id + "explode", { "bodies" : lid, "transform" : transform(vector(0 * mm, 55 * mm, 0 * mm)) });

        // =================== REFERENCE MODELS (for clash checks; not printed)
        if (definition.showRef)
        {
            bx(context, id + "refGlass", gx0, gx1, pcbCy - GLASS_W / 2, pcbCy + GLASS_W / 2, glassFrontZ, glassFrontZ + GLASS_T);
            nameBody(context, qCreatedBy(id + "refGlass", EntityType.BODY), "Ref Glass");

            buildWemos(context, id + "rw", wx0, pcbCy, wTop, rstSide);
            nameBody(context, qCreatedBy(id + "rw" + "pcb", EntityType.BODY), "Ref Wemos D1 mini v4");

            buildTp(context, id + "rt", tx0, pcbCy, tTop);
            nameBody(context, qCreatedBy(id + "rt" + "pcb", EntityType.BODY), "Ref TP4056");

            buildBattery(context, id + "rb", bx0, pcbCy, bzB);
            nameBody(context, qCreatedBy(id + "rb" + "cell", EntityType.BODY), "Ref Battery");

            buildSwitch(context, id + "rs0", tabX, tabYs[0], swActTopZ);
            nameBody(context, qCreatedBy(id + "rs0" + "body", EntityType.BODY), "Ref Switch A");
            buildSwitch(context, id + "rs1", tabX, tabYs[1], swActTopZ);
            nameBody(context, qCreatedBy(id + "rs1" + "body", EntityType.BODY), "Ref Switch B");
        }
    });

// @include helpers
