package render

import (
	"context"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"
)

// Result is a rendered canvas plus non-fatal problems (unavailable entities, bad templates).
type Result struct {
	Image    *image.Gray
	Warnings []string
}

type painter struct {
	img    *image.Gray
	ctx    context.Context
	data   Data
	now    time.Time
	levels int
	ink    uint8
	faces  faceCache
	warns  []string
}

// Render draws root onto a white canvas sized for profile p. It never fails:
// a widget whose data is missing shows "--" and records a warning.
func Render(ctx context.Context, p Profile, root *Node, d Data, now time.Time) Result {
	img := image.NewGray(image.Rect(0, 0, p.Width, p.Height))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	pt := &painter{img: img, ctx: ctx, data: d, now: now, levels: p.Levels, faces: faceCache{}}
	pt.draw(root, img.Bounds())
	return Result{Image: img, Warnings: pt.warns}
}

func (p *painter) warn(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	for _, w := range p.warns {
		if w == msg {
			return
		}
	}
	p.warns = append(p.warns, msg)
}

func (p *painter) draw(n *Node, r image.Rectangle) {
	if r.Empty() {
		return
	}
	prev := p.ink
	defer func() { p.ink = prev }()
	if n.Invert {
		p.fill(r, 0)
		p.ink = 255
	}
	if n.Border {
		p.stroke(r, p.ink)
		r = r.Inset(1)
	}
	r = r.Inset(n.Pad)
	if r.Empty() {
		return
	}
	switch n.Type {
	case "rows":
		p.split(n, r, false)
	case "cols":
		p.split(n, r, true)
	case "text":
		p.text(n, r)
	case "clock":
		layout := n.Time
		if layout == "" {
			layout = "15:04"
		}
		p.drawText(r, p.now.Format(layout), styleOf(n))
	case "value":
		p.value(n, r)
	case "bar":
		p.bar(n, r)
	case "spark":
		p.spark(n, r)
	case "list":
		p.list(n, r)
	case "rule":
		p.rule(r)
	}
}

func flexOf(n *Node) float64 {
	if n.Flex <= 0 {
		return 1
	}
	return n.Flex
}

// split divides r among the children by flex, rounding on cumulative sums so no pixels drift.
func (p *painter) split(n *Node, r image.Rectangle, horizontal bool) {
	span, start := r.Dy(), r.Min.Y
	if horizontal {
		span, start = r.Dx(), r.Min.X
	}
	span -= n.Gap * (len(n.Children) - 1)
	if span <= 0 {
		return
	}
	var sum float64
	for i := range n.Children {
		sum += flexOf(&n.Children[i])
	}
	var cum float64
	prev := 0
	for i := range n.Children {
		c := &n.Children[i]
		cum += flexOf(c)
		end := int(math.Round(float64(span) * cum / sum))
		lo, hi := start+prev+n.Gap*i, start+end+n.Gap*i
		if horizontal {
			p.draw(c, image.Rect(lo, r.Min.Y, hi, r.Max.Y))
		} else {
			p.draw(c, image.Rect(r.Min.X, lo, r.Max.X, hi))
		}
		prev = end
	}
}

func alignOf(n *Node) string {
	if n.Align == "" {
		return "left"
	}
	return n.Align
}

// str renders a Home Assistant template when s contains one, otherwise returns s unchanged.
func (p *painter) str(s string) string {
	if !strings.Contains(s, "{{") && !strings.Contains(s, "{%") {
		return s
	}
	out, err := p.data.Template(p.ctx, s)
	if err != nil {
		p.warn("template: %v", err)
		return "--"
	}
	return strings.TrimSpace(out)
}

func (p *painter) text(n *Node, r image.Rectangle) {
	s := p.str(n.Text)
	if n.Text == "" {
		val, unit := p.entityValue(n.Entity, n.Attribute, n.Format)
		if n.Unit != "" {
			unit = n.Unit
		}
		s = joinUnit(val, unit)
	}
	st := styleOf(n)
	st.align = alignOf(n)
	p.drawText(r, s, st)
}

func joinUnit(val, unit string) string {
	switch {
	case unit == "" || val == "--":
		return val
	case unit == "%" || strings.HasPrefix(unit, "°"):
		return val + unit
	}
	return val + " " + unit
}

// entityValue reads an entity (or one attribute) and formats it. "--" means unavailable.
func (p *painter) entityValue(entity, attr, format string) (val, unit string) {
	st, err := p.data.State(p.ctx, entity)
	if err != nil {
		p.warn("%s: %v", entity, err)
		return "--", ""
	}
	raw := st.State
	if attr != "" {
		v, ok := st.Attrs[attr]
		if !ok {
			p.warn("%s: no attribute %q", entity, attr)
			return "--", ""
		}
		raw = fmt.Sprint(v)
	} else {
		unit, _ = st.Attrs["unit_of_measurement"].(string)
	}
	if raw == "" || raw == "unavailable" || raw == "unknown" {
		return "--", ""
	}
	return formatValue(raw, format), unit
}

func formatValue(raw, format string) string {
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return raw
	}
	if format != "" {
		return fmt.Sprintf(format, f)
	}
	if math.Abs(f) >= 100 {
		return strconv.FormatFloat(math.Round(f), 'f', 0, 64)
	}
	s := strconv.FormatFloat(f, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

func (p *painter) number(entity, attr string) (float64, bool) {
	st, err := p.data.State(p.ctx, entity)
	if err != nil {
		p.warn("%s: %v", entity, err)
		return 0, false
	}
	raw := st.State
	if attr != "" {
		raw = fmt.Sprint(st.Attrs[attr])
	}
	f, err := strconv.ParseFloat(raw, 64)
	return f, err == nil
}

// value: small label on top, large number with its unit below.
func (p *painter) value(n *Node, r image.Rectangle) {
	align := alignOf(n)
	if label := p.str(n.Label); label != "" {
		lh := max(10, r.Dy()*3/10)
		lh = min(lh, r.Dy()/2)
		p.drawText(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+lh), label, textStyle{align: align})
		r.Min.Y += lh
	}
	val, unit := p.entityValue(n.Entity, n.Attribute, n.Format)
	if n.Unit != "" {
		unit = n.Unit
	}
	p.valueUnit(r, val, unit, textStyle{bold: true, mono: n.Mono, size: n.Size, align: align})
}

// valueUnit draws a big value with a smaller unit on the same baseline.
func (p *painter) valueUnit(r image.Rectangle, val, unit string, st textStyle) {
	if unit == "" || val == "--" {
		p.drawText(r, val, st)
		return
	}
	px := p.fit(st, val, r.Dx()*78/100, r.Dy())
	var f, uf = p.faces.get(p.kindFor(st, px), px), p.faces.get(kindRegular, minPx)
	var vw, uw, gap int
	for ; ; px-- {
		upx := max(minPx, px*45/100)
		f, uf = p.faces.get(p.kindFor(st, px), px), p.faces.get(p.kindFor(textStyle{}, upx), upx)
		vw, uw, gap = width(f, val), width(uf, unit), max(2, px/10)
		if vw+gap+uw <= r.Dx() || px <= minPx || st.size > 0 {
			break
		}
	}
	x := r.Min.X
	switch st.align {
	case "center":
		x += (r.Dx() - (vw + gap + uw)) / 2
	case "right":
		x = r.Max.X - (vw + gap + uw)
	}
	baseline := r.Min.Y + (r.Dy()-lineHeight(f))/2 + f.Metrics().Ascent.Ceil()
	p.drawAt(f, val, x, baseline)
	p.drawAt(uf, unit, x+vw+gap, baseline)
}

// header draws "label ........ value" in the top share of r and returns the rest.
func (p *painter) header(r image.Rectangle, label, val string, share int) image.Rectangle {
	if label == "" && val == "" {
		return r
	}
	h := min(max(10, r.Dy()*share/100), r.Dy()/2)
	row := image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+h)
	st := textStyle{}
	px := min(p.fit(st, label, row.Dx()*58/100, h), p.fit(st, val, row.Dx()*42/100-4, h))
	if label == "" {
		px = p.fit(st, val, row.Dx(), h)
	}
	if val == "" || val == "--" && label == "" {
		px = p.fit(st, label, row.Dx(), h)
	}
	st.size = px
	st.align = "left"
	p.drawText(row, label, st)
	st.align = "right"
	p.drawText(row, val, st)
	r.Min.Y += h + 1
	return r
}

func (p *painter) bar(n *Node, r image.Rectangle) {
	lo, hi := n.Min, n.Max
	if lo == 0 && hi == 0 {
		hi = 100
	}
	val, unit := p.entityValue(n.Entity, n.Attribute, n.Format)
	if n.Unit != "" {
		unit = n.Unit
	}
	r = p.header(r, p.str(n.Label), joinUnit(val, unit), 45)
	if r.Dy() < 4 {
		return
	}
	p.stroke(r, p.ink)
	frac := 0.0
	if f, ok := p.number(n.Entity, n.Attribute); ok {
		frac = math.Max(0, math.Min(1, (f-lo)/(hi-lo)))
	}
	in := r.Inset(2)
	if in.Empty() {
		return
	}
	in.Max.X = in.Min.X + int(math.Round(frac*float64(in.Dx())))
	p.fill(in, p.ink)
}

func (p *painter) spark(n *Node, r image.Rectangle) {
	val, unit := p.entityValue(n.Entity, n.Attribute, n.Format)
	if n.Unit != "" {
		unit = n.Unit
	}
	if r.Dy() >= 40 {
		r = p.header(r, p.str(n.Label), joinUnit(val, unit), 30)
	}
	plot := r.Inset(1)
	if plot.Dx() < 2 || plot.Dy() < 2 {
		return
	}
	hours := n.Hours
	if hours == 0 {
		hours = 24
	}
	pts, err := p.data.History(p.ctx, n.Entity, hours, plot.Dx())
	if err != nil {
		p.warn("history %s: %v", n.Entity, err)
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range pts {
		if !math.IsNaN(v) {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	if math.IsInf(lo, 1) {
		p.drawText(plot, "--", textStyle{align: "center"})
		return
	}
	thick := 1
	if plot.Dx() >= 400 {
		thick = 2
	}
	yOf := func(v float64) int {
		if hi == lo {
			return plot.Min.Y + plot.Dy()/2
		}
		return plot.Max.Y - 1 - int(math.Round((v-lo)/(hi-lo)*float64(plot.Dy()-1)))
	}
	px, py, have := 0, 0, false
	for i, v := range pts {
		if math.IsNaN(v) {
			have = false
			continue
		}
		x, y := plot.Min.X+i, yOf(v)
		if have {
			p.line(px, py, x, y, thick)
		} else {
			p.dot(x, y, thick)
		}
		px, py, have = x, y, true
	}
}

// list: rows of "label ........ value" sharing one font size.
func (p *painter) list(n *Node, r image.Rectangle) {
	type row struct{ label, val string }
	rows := make([]row, len(n.Items))
	rowH := r.Dy() / len(n.Items)
	if rowH < minPx {
		p.warn("list: %d items do not fit in %dpx", len(n.Items), r.Dy())
		return
	}
	lw, vw := r.Dx()*55/100, r.Dx()*45/100
	px := maxPx
	st := textStyle{}
	for i, it := range n.Items {
		rw := row{label: p.str(it.Label)}
		if it.Text != "" {
			rw.val = p.str(it.Text)
		} else {
			val, unit := p.entityValue(it.Entity, it.Attribute, it.Format)
			if it.Unit != "" {
				unit = it.Unit
			}
			rw.val = joinUnit(val, unit)
		}
		rows[i] = rw
		px = min(px, p.fit(st, rw.label, lw, rowH), p.fit(st, rw.val, vw, rowH))
	}
	st.size = px
	for i, rw := range rows {
		top := r.Min.Y + i*rowH
		st.align = "left"
		p.drawText(image.Rect(r.Min.X, top, r.Min.X+lw, top+rowH), rw.label, st)
		st.align = "right"
		p.drawText(image.Rect(r.Max.X-vw, top, r.Max.X, top+rowH), rw.val, st)
	}
}

func (p *painter) rule(r image.Rectangle) {
	if r.Dx() >= r.Dy() {
		y := r.Min.Y + r.Dy()/2
		p.fill(image.Rect(r.Min.X, y, r.Max.X, y+1), p.ink)
		return
	}
	x := r.Min.X + r.Dx()/2
	p.fill(image.Rect(x, r.Min.Y, x+1, r.Max.Y), p.ink)
}

func (p *painter) fill(r image.Rectangle, v uint8) {
	r = r.Intersect(p.img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := p.img.Pix[y*p.img.Stride+r.Min.X : y*p.img.Stride+r.Max.X]
		for i := range row {
			row[i] = v
		}
	}
}

func (p *painter) stroke(r image.Rectangle, v uint8) {
	p.fill(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), v)
	p.fill(image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y), v)
	p.fill(image.Rect(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y), v)
	p.fill(image.Rect(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y), v)
}

func (p *painter) dot(x, y, thick int) {
	p.fill(image.Rect(x, y, x+thick, y+thick), p.ink)
}

// line is Bresenham with a square pen.
func (p *painter) line(x0, y0, x1, y1, thick int) {
	dx, dy := abs(x1-x0), -abs(y1-y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for {
		p.dot(x0, y0, thick)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
