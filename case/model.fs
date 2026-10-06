FeatureScript 2641;
import(path : "onshape/std/geometry.fs", version : "2641.0");

// edisplay case: a front tray and a back lid around the WeAct 2.9" e-paper module, a Wemos D1 mini,
// a TP4056 charger and a 1100 mAh LiPo. Everything is positioned around the imported WeAct STEP
// (part studio "ref"), so the case follows the real board, not a guess at it.
//
// Axes (part-studio frame, as the STEP lands): the board's component face is +Z, its display face is -Z.
// The viewer looks from -Z. Z = 0 is the back face of the PCB.
//
// Measured from the WeAct STEP:  PCB 91.8 x 37.5 x 1.69, holes 86.2 x 31.9 apart, 2.8 mm from the edges.
// Taken from datasheets/listings: glass 79.0 x 36.7 x 1.05, active area 66.89 x 29.05, battery 25 x 10 x 42.
// ASSUMED (check against your parts): Wemos 34.2 x 25.6 x 6.0, TP4056 26 x 17 x 4.0, foam gap 0.5,
// glass centred on the PCB, active area centred on the glass, USB connector centred on the Wemos.
// The reference bodies exist so `onshape clash` can prove nothing collides.

const mm = millimeter;

// ---- measured from the STEP
const PCB_X0 = 174.764 * mm;
const PCB_Y0 = 148.012 * mm;
const PCB_L = 91.8 * mm;
const PCB_W = 37.5 * mm;
const PCB_T = 1.69 * mm;
const HOLE_X0 = 177.56 * mm;
const HOLE_X1 = 263.76 * mm;
const HOLE_Y0 = 150.81 * mm;
const HOLE_Y1 = 182.71 * mm;

// ---- panel (published outline)
const GLASS_L = 79.0 * mm;
const GLASS_W = 36.7 * mm;
const GLASS_T = 1.05 * mm;
const AA_L = 66.89 * mm;
const AA_W = 29.05 * mm;
const FOAM = 0.5 * mm;

// ---- parts that sit in the back bay
const WEMOS_L = 34.2 * mm;
const WEMOS_W = 25.6 * mm;
const WEMOS_T = 6.0 * mm;
const TP_L = 26.0 * mm;
const TP_W = 17.0 * mm;
const TP_T = 4.0 * mm;
const BAT_L = 42.0 * mm;
const BAT_W = 25.0 * mm;
const BAT_T = 10.0 * mm;

// ---- case
const BEZEL_T = 1.6 * mm;
const LID_T = 1.6 * mm;
const BAY_START = 1.6 * mm;   // above the tallest SMD part on the PCB back (1.3 mm)
const BAY_H = 12.5 * mm;
const LIP_D = 3.0 * mm;
const LIP_T = 1.2 * mm;
const LIP_GAP = 0.15 * mm;
const POST_R = 2.5 * mm;
const PIN_R = 1.4 * mm;       // 2.8 mm pin through the 3.2 mm hole
const RECESS_R = 1.7 * mm;
const USB_W = 14.0 * mm;
const USB_H = 8.5 * mm;

function bx(context is Context, id is Id, x0, x1, y0, y1, z0, z1)
{
    fCuboid(context, id, { "corner1" : vector(x0, y0, z0), "corner2" : vector(x1, y1, z1) });
}

function cylZ(context is Context, id is Id, x, y, z0, z1, r)
{
    fCylinder(context, id, { "bottomCenter" : vector(x, y, z0), "topCenter" : vector(x, y, z1), "radius" : r });
}

function cylX(context is Context, id is Id, x0, x1, y, z, r)
{
    fCylinder(context, id, { "bottomCenter" : vector(x0, y, z), "topCenter" : vector(x1, y, z), "radius" : r });
}

function nameBody(context is Context, q is Query, n is string)
{
    setProperty(context, { "entities" : q, "propertyType" : PropertyType.NAME, "value" : n });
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
        isLength(definition.winMargin, { (millimeter) : [0.0, 1.2, 4.0] } as LengthBoundSpec);

        annotation { "Name" : "Show reference parts" }
        definition.showRef is boolean;

        annotation { "Name" : "Exploded view (slides the lid aside, for inspection)" }
        definition.explode is boolean;
    }
    {
        const wall = definition.wall;
        const clr = definition.clr;

        // ---- derived frame
        const pcbCx = PCB_X0 + PCB_L / 2;
        const pcbCy = PCB_Y0 + PCB_W / 2;
        const pcbFrontZ = -PCB_T;
        const glassFrontZ = pcbFrontZ - FOAM - GLASS_T;       // also the bezel's back face
        const zFront = glassFrontZ - BEZEL_T;                  // outside front face
        const zRim = BAY_START + BAY_H;                        // where the lid meets the tray

        const cavX0 = PCB_X0 - clr;
        const cavX1 = PCB_X0 + PCB_L + clr;
        const cavY0 = PCB_Y0 - clr;
        const cavY1 = PCB_Y0 + PCB_W + clr;
        const outX0 = cavX0 - wall;
        const outX1 = cavX1 + wall;
        const outY0 = cavY0 - wall;
        const outY1 = cavY1 + wall;

        const holes = [vector(HOLE_X0, HOLE_Y0), vector(HOLE_X0, HOLE_Y1), vector(HOLE_X1, HOLE_Y0), vector(HOLE_X1, HOLE_Y1)];

        // ---- bay layout: Wemos at the USB end, TP4056 stacked toward the panel, battery beside them
        const rest = 0.2 * mm;
        const wx0 = cavX0 + 1.8 * mm;
        const wx1 = wx0 + WEMOS_L;
        const wzB = zRim - rest;                 // back (lid side) of the Wemos
        const wzF = wzB - WEMOS_T;
        const tx0 = wx0 + 8 * mm;
        const tx1 = tx0 + TP_L;
        const tzB = wzF - 0.1 * mm;
        const tzF = tzB - TP_T;
        const bx0 = wx1 + 3.5 * mm;
        const bx1 = bx0 + BAT_L;
        const bzB = zRim - rest;
        const bzF = bzB - BAT_T;

        // =================== FRONT TRAY
        roundedBox(context, id + "tray", outX0, outX1, outY0, outY1, zFront, zRim, 3 * mm);
        opFillet(context, id + "trayFil", { "entities" : edgesOnPlane(qCreatedBy(id + "tray", EntityType.BODY), zFront), "radius" : 1.0 * mm });
        const tray = qCreatedBy(id + "tray", EntityType.BODY);

        roundedBox(context, id + "cav", cavX0, cavX1, cavY0, cavY1, glassFrontZ, zRim + 0.5 * mm, 1.4 * mm);
        cut(context, id + "cutCav", tray, qCreatedBy(id + "cav", EntityType.BODY));

        // window over the active area
        const wl = AA_L + 2 * definition.winMargin;
        const ww = AA_W + 2 * definition.winMargin;
        bx(context, id + "win", pcbCx - wl / 2, pcbCx + wl / 2, pcbCy - ww / 2, pcbCy + ww / 2, zFront - 1 * mm, glassFrontZ + 0.1 * mm);
        cut(context, id + "cutWin", tray, qCreatedBy(id + "win", EntityType.BODY));

        // USB notch through the left wall, open toward the rim so the lid closes it
        const usbY0 = pcbCy - USB_W / 2;
        const usbY1 = pcbCy + USB_W / 2;
        bx(context, id + "usbT", outX0 - 0.1 * mm, cavX0 + 0.2 * mm, usbY0, usbY1, zRim - USB_H - rest, zRim + 0.1 * mm);
        cut(context, id + "cutUsbT", tray, qCreatedBy(id + "usbT", EntityType.BODY));

        // snap grooves in the tray (match the lid bumps)
        const bumpZ = zRim - LIP_D / 2;
        const bumpR = 0.5 * mm;
        fCylinder(context, id + "gRight", { "bottomCenter" : vector(cavX1, pcbCy - 6 * mm, bumpZ), "topCenter" : vector(cavX1, pcbCy + 6 * mm, bumpZ), "radius" : bumpR });
        cylX(context, id + "gTop", pcbCx + 15 * mm - 7 * mm, pcbCx + 15 * mm + 7 * mm, cavY1, bumpZ, bumpR);
        cylX(context, id + "gBot", pcbCx + 15 * mm - 7 * mm, pcbCx + 15 * mm + 7 * mm, cavY0, bumpZ, bumpR);
        cut(context, id + "cutGroove", tray, qUnion([qCreatedBy(id + "gRight", EntityType.BODY), qCreatedBy(id + "gTop", EntityType.BODY), qCreatedBy(id + "gBot", EntityType.BODY)]));

        // glass locating blocks, left and right of the glass
        const gx0 = pcbCx - GLASS_L / 2;
        const gx1 = pcbCx + GLASS_L / 2;
        bx(context, id + "gbL", gx0 - 0.3 * mm - 1.2 * mm, gx0 - 0.3 * mm, cavY0 + 0.01 * mm, cavY1 - 0.01 * mm, glassFrontZ - 0.1 * mm, glassFrontZ + GLASS_T);
        bx(context, id + "gbR", gx1 + 0.3 * mm, gx1 + 0.3 * mm + 1.2 * mm, cavY0 + 0.01 * mm, cavY1 - 0.01 * mm, glassFrontZ - 0.1 * mm, glassFrontZ + GLASS_T);
        join(context, id + "joinGB", tray, qUnion([qCreatedBy(id + "gbL", EntityType.BODY), qCreatedBy(id + "gbR", EntityType.BODY)]));

        // posts: shoulder the PCB rests on, pin through the PCB hole
        for (var i = 0; i < 4; i += 1)
        {
            cylZ(context, id + ("sh" ~ i), holes[i][0], holes[i][1], glassFrontZ - 0.1 * mm, pcbFrontZ - 0.02 * mm, POST_R);  // 0.02 mm so contact is not read as overlap
            cylZ(context, id + ("pin" ~ i), holes[i][0], holes[i][1], pcbFrontZ - 0.1 * mm, 0.8 * mm, PIN_R);
        }
        join(context, id + "joinPosts", tray, qUnion([qCreatedBy(id + "sh0", EntityType.BODY), qCreatedBy(id + "sh1", EntityType.BODY), qCreatedBy(id + "sh2", EntityType.BODY), qCreatedBy(id + "sh3", EntityType.BODY),
                qCreatedBy(id + "pin0", EntityType.BODY), qCreatedBy(id + "pin1", EntityType.BODY), qCreatedBy(id + "pin2", EntityType.BODY), qCreatedBy(id + "pin3", EntityType.BODY)]));
        nameBody(context, tray, "Case Front");

        // =================== BACK LID
        const lidBackZ = zRim + LID_T;
        roundedBox(context, id + "lid", outX0, outX1, outY0, outY1, zRim, lidBackZ, 3 * mm);
        opFillet(context, id + "lidFil", { "entities" : edgesOnPlane(qCreatedBy(id + "lid", EntityType.BODY), lidBackZ), "radius" : 0.8 * mm });
        const lid = qCreatedBy(id + "lid", EntityType.BODY);

        // lip that slides inside the tray wall
        roundedBox(context, id + "lipO", cavX0 + LIP_GAP, cavX1 - LIP_GAP, cavY0 + LIP_GAP, cavY1 - LIP_GAP, zRim - LIP_D, zRim + 0.1 * mm, 1.2 * mm);
        bx(context, id + "lipI", cavX0 + LIP_GAP + LIP_T, cavX1 - LIP_GAP - LIP_T, cavY0 + LIP_GAP + LIP_T, cavY1 - LIP_GAP - LIP_T, zRim - LIP_D - 0.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "lipHollow", qCreatedBy(id + "lipO", EntityType.BODY), qCreatedBy(id + "lipI", EntityType.BODY));
        bx(context, id + "usbL", cavX0 - 0.1 * mm, cavX0 + LIP_GAP + LIP_T + 0.2 * mm, usbY0, usbY1, zRim - LIP_D - 0.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "lipUsb", qCreatedBy(id + "lipO", EntityType.BODY), qCreatedBy(id + "usbL", EntityType.BODY));

        // snap bumps on the lip
        fCylinder(context, id + "bRight", { "bottomCenter" : vector(cavX1 - LIP_GAP, pcbCy - 6 * mm, bumpZ), "topCenter" : vector(cavX1 - LIP_GAP, pcbCy + 6 * mm, bumpZ), "radius" : bumpR });
        cylX(context, id + "bTop", pcbCx + 15 * mm - 7 * mm, pcbCx + 15 * mm + 7 * mm, cavY1 - LIP_GAP, bumpZ, bumpR);
        cylX(context, id + "bBot", pcbCx + 15 * mm - 7 * mm, pcbCx + 15 * mm + 7 * mm, cavY0 + LIP_GAP, bumpZ, bumpR);

        // bosses that clamp the PCB from behind, with a recess for each pin tip
        for (var i = 0; i < 4; i += 1)
        {
            cylZ(context, id + ("bo" ~ i), holes[i][0], holes[i][1], 0 * mm, zRim + 0.1 * mm, POST_R);
            cylZ(context, id + ("re" ~ i), holes[i][0], holes[i][1], -0.1 * mm, 1.5 * mm, RECESS_R);
        }
        join(context, id + "joinBosses", qCreatedBy(id + "lipO", EntityType.BODY), qUnion([qCreatedBy(id + "bo0", EntityType.BODY), qCreatedBy(id + "bo1", EntityType.BODY), qCreatedBy(id + "bo2", EntityType.BODY), qCreatedBy(id + "bo3", EntityType.BODY),
                qCreatedBy(id + "bRight", EntityType.BODY), qCreatedBy(id + "bTop", EntityType.BODY), qCreatedBy(id + "bBot", EntityType.BODY)]));
        cut(context, id + "cutRecess", qCreatedBy(id + "lipO", EntityType.BODY), qUnion([qCreatedBy(id + "re0", EntityType.BODY), qCreatedBy(id + "re1", EntityType.BODY), qCreatedBy(id + "re2", EntityType.BODY), qCreatedBy(id + "re3", EntityType.BODY)]));

        // battery cradle (open on the Wemos side for the lead) and Wemos side rails
        const cr = 0.4 * mm;
        roundedBox(context, id + "cradO", bx0 - cr - 1.2 * mm, bx1 + cr + 1.2 * mm, pcbCy - BAT_W / 2 - cr - 1.2 * mm, pcbCy + BAT_W / 2 + cr + 1.2 * mm, zRim - 6 * mm, zRim + 0.1 * mm, 0 * mm);
        bx(context, id + "cradI", bx0 - cr, bx1 + cr, pcbCy - BAT_W / 2 - cr, pcbCy + BAT_W / 2 + cr, zRim - 6.1 * mm, zRim + 0.2 * mm);
        bx(context, id + "cradGap", bx0 - cr - 1.4 * mm, bx0 - cr + 0.1 * mm, pcbCy - 5 * mm, pcbCy + 5 * mm, zRim - 6.1 * mm, zRim + 0.2 * mm);
        cut(context, id + "cradHollow", qCreatedBy(id + "cradO", EntityType.BODY), qUnion([qCreatedBy(id + "cradI", EntityType.BODY), qCreatedBy(id + "cradGap", EntityType.BODY)]));
        bx(context, id + "railA", wx0, wx1, pcbCy + WEMOS_W / 2 + cr, pcbCy + WEMOS_W / 2 + cr + 1.2 * mm, zRim - 4 * mm, zRim + 0.1 * mm);
        bx(context, id + "railB", wx0, wx1, pcbCy - WEMOS_W / 2 - cr - 1.2 * mm, pcbCy - WEMOS_W / 2 - cr, zRim - 4 * mm, zRim + 0.1 * mm);

        join(context, id + "joinLid", lid, qUnion([qCreatedBy(id + "lipO", EntityType.BODY), qCreatedBy(id + "cradO", EntityType.BODY), qCreatedBy(id + "railA", EntityType.BODY), qCreatedBy(id + "railB", EntityType.BODY)]));
        nameBody(context, lid, "Case Back");
        if (definition.explode)
            opTransform(context, id + "explode", { "bodies" : lid, "transform" : transform(vector(0 * mm, 55 * mm, 0 * mm)) });

        // =================== REFERENCE ENVELOPES (for clash checks, hidden from export by name)
        if (definition.showRef)
        {
            bx(context, id + "refGlass", gx0, gx1, pcbCy - GLASS_W / 2, pcbCy + GLASS_W / 2, glassFrontZ, glassFrontZ + GLASS_T);
            nameBody(context, qCreatedBy(id + "refGlass", EntityType.BODY), "Ref Glass");
            bx(context, id + "refWemos", wx0, wx1, pcbCy - WEMOS_W / 2, pcbCy + WEMOS_W / 2, wzF, wzB);
            nameBody(context, qCreatedBy(id + "refWemos", EntityType.BODY), "Ref Wemos");
            bx(context, id + "refTp", tx0, tx1, pcbCy - TP_W / 2, pcbCy + TP_W / 2, tzF, tzB);
            nameBody(context, qCreatedBy(id + "refTp", EntityType.BODY), "Ref TP4056");
            bx(context, id + "refBat", bx0, bx1, pcbCy - BAT_W / 2, pcbCy + BAT_W / 2, bzF, bzB);
            nameBody(context, qCreatedBy(id + "refBat", EntityType.BODY), "Ref Battery");
        }
    });

// @include helpers
