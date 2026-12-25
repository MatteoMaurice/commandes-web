package main

import (
	"fmt"
	"image"
	"math"
	"strings"

	"golang.org/x/image/font"
)

type ticketOptions struct {
	Width       int    // printable width in dots: 576 for 80 mm paper, 384 for 58 mm
	ShopName    string // printed in the header
	StoreHandle string // "ma-boutique" (for the QR code link to the Shopify admin)
}

type ticket struct {
	c   *canvas
	o   *Order
	opt ticketOptions
	s   float64 // scale factor relative to 576 dots
	W   int     // full width
	P   int     // side padding
	CW  int     // content width
	y   int     // cursor
}

func (t *ticket) px(v float64) int                      { return int(math.Round(v * t.s)) }
func (t *ticket) f(name string, size float64) font.Face { return face(name, size*t.s) }

// renderTicket draws the whole order ticket and returns a pure black & white image.
func renderTicket(o *Order, opt ticketOptions) *image.Gray {
	if opt.Width <= 0 {
		opt.Width = 576
	}
	h := min(6000+len(o.Items)*500, 60000)
	t := &ticket{c: newCanvas(opt.Width, h), o: o, opt: opt}
	t.s = float64(opt.Width) / 576
	t.W = opt.Width
	t.P = t.px(10)
	t.CW = t.W - 2*t.P

	t.header()
	if o.Test {
		t.y += t.px(14)
		t.testBand()
	}
	t.y += t.px(14)
	t.orderBlock()
	t.y += t.px(16)
	t.pickupBlock()
	t.y += t.px(22)
	t.customer()
	t.y += t.px(20)
	t.items()
	t.y += t.px(6)
	t.totals()
	if clean(o.Note) != "" {
		t.y += t.px(24)
		t.note()
	}
	if extra := o.OtherAttrs(); len(extra) > 0 {
		t.y += t.px(20)
		t.infos(extra)
	}
	t.y += t.px(28)
	t.checklist()
	t.y += t.px(26)
	t.footer()
	t.y += t.px(16)
	return t.c.mono(t.y)
}

// ---------- header: mountains + shop name ----------

func (t *ticket) header() {
	W := float32(t.W)
	artH := float32(t.px(104))
	top := float32(t.y)
	m := func(nx, ny float32) pt { return pt{nx * W, top + ny*artH} }
	poly := func(n []float32) []pt {
		var out []pt
		for i := 0; i+1 < len(n); i += 2 {
			out = append(out, m(n[i], n[i+1]))
		}
		return out
	}

	// distant range, hatched
	back := poly([]float32{0, 0.55, 0.06, 0.40, 0.12, 0.48, 0.20, 0.20, 0.28, 0.40, 0.36, 0.30, 0.44, 0.46, 0.55, 0.14, 0.64, 0.38, 0.75, 0.08, 0.84, 0.34, 0.92, 0.24, 1, 0.40, 1, 1.01, 0, 1.01})
	t.c.polygon(back, hatch(t.px(5), max(1, t.px(2))))

	// main range, solid
	front := poly([]float32{0, 0.82, 0.08, 0.62, 0.14, 0.70, 0.30, 0.05, 0.38, 0.38, 0.45, 0.30, 0.53, 0.58, 0.66, 0.18, 0.76, 0.52, 0.85, 0.44, 1, 0.74, 1, 1.01, 0, 1.01})
	t.c.polygon(front, image.NewUniform(black))

	// snow caps on the tall peaks
	ridge := front[:len(front)-2]
	for i := 1; i+1 < len(ridge); i++ {
		p, l, r := ridge[i], ridge[i-1], ridge[i+1]
		if !(p.Y < l.Y && p.Y < r.Y) || (p.Y-top)/artH > 0.36 {
			continue
		}
		depth := 0.52 * (min(l.Y, r.Y) - p.Y)
		ys := p.Y + depth
		at := func(a pt) pt { k := (ys - p.Y) / (a.Y - p.Y); return pt{p.X + (a.X-p.X)*k, ys} }
		pl, pr := at(l), at(r)
		snow := []pt{p, pr}
		const n = 5
		for k := 1; k < n; k++ {
			x := pr.X + (pl.X-pr.X)*float32(k)/n
			yy := ys - depth*0.16
			if k%2 == 1 {
				yy = ys + depth*0.22
			}
			snow = append(snow, pt{x, yy})
		}
		snow = append(snow, pl)
		t.c.polygon(snow, image.NewUniform(white))
	}
	// crisp ridge line, which also outlines the snow
	for i := 0; i+1 < len(ridge); i++ {
		t.c.thickLine(ridge[i], ridge[i+1], float32(t.px(3)), black)
		t.c.circle(ridge[i+1].X, ridge[i+1].Y, float32(t.px(3))/2, black)
	}

	// pine trees in front, with a white halo so they read against the mountains
	base := top + artH
	for _, tr := range []struct{ x, h float32 }{{0.045, 0.62}, {0.105, 0.46}, {0.155, 0.34}, {0.86, 0.38}, {0.905, 0.52}, {0.955, 0.66}} {
		t.tree(tr.x*W, base, tr.h*artH)
	}

	// black band with the shop name
	bandH := t.px(64)
	y0 := int(base)
	t.c.fillRect(0, y0-1, t.W, y0+bandH, black)
	name := strings.ToUpper(clean(t.opt.ShopName))
	if name == "" {
		name = "COMMANDE WEB"
	}
	sp := t.px(4)
	nf := fitFace(condBlack, 50*t.s, name, sp, t.W-2*t.px(26))
	t.c.textSpacedCenter(nf, t.W/2, y0+bandH/2+capHeight(nf)/2, name, sp, white)
	t.y = y0 + bandH

	// subtitle between two rules
	t.y += t.px(28)
	sf := t.f(condSemiBold, 23)
	label := "COMMANDE EN LIGNE"
	sw := spacedWidth(sf, label, t.px(5))
	t.c.textSpacedCenter(sf, t.W/2, t.y, label, t.px(5), black)
	ly := t.y - capHeight(sf)/2 - t.px(1)
	gap := t.px(16)
	t.c.hline(t.P, t.W/2-sw/2-gap, ly, t.px(2))
	t.c.hline(t.W/2+sw/2+gap, t.W-t.P, ly, t.px(2))
	t.y += t.px(6)
}

func (t *ticket) tree(cx, base, h float32) {
	draw := func(grow float32, col image.Image) {
		trunkW, trunkH := h*0.10+grow, h*0.14
		t.c.polygon([]pt{{cx - trunkW/2, base - trunkH - grow}, {cx + trunkW/2, base - trunkH - grow}, {cx + trunkW/2, base}, {cx - trunkW/2, base}}, col)
		tiers := []struct{ top, bottom, halfW float32 }{{0.00, 0.42, 0.20}, {0.20, 0.66, 0.29}, {0.40, 0.88, 0.38}}
		for _, ti := range tiers {
			yt := base - h + ti.top*h - grow*1.6
			yb := base - h + ti.bottom*h + grow*0.7
			hw := ti.halfW*h + grow
			t.c.polygon([]pt{{cx, yt}, {cx + hw, yb}, {cx - hw, yb}}, col)
		}
	}
	draw(float32(t.px(4)), image.NewUniform(white))
	draw(0, image.NewUniform(black))
}

// ---------- big order number ----------

func (t *ticket) orderBlock() {
	o := t.o
	x0, x1 := t.P, t.W-t.P
	h := t.px(116)
	y0 := t.y
	t.c.roundRect(x0, y0, x1, y0+h, float32(t.px(14)), black)

	// right: when the order was placed
	right := x1 - t.px(18)
	ct := o.CreatedAt.Local()
	fDay := t.f(condSemiBold, 24)
	fBig := t.f(condExtraBold, 40)
	day := strings.ToUpper(joursFR[ct.Weekday()])
	dm := fmt.Sprintf("%d %s", ct.Day(), strings.ToUpper(moisCourtFR[ct.Month()]))
	hm := hourFR(ct)
	rw := max(spacedWidth(fDay, day, t.px(2)), textWidth(fBig, dm), textWidth(fBig, hm))
	t.c.textSpaced(fDay, right-spacedWidth(fDay, day, t.px(2)), y0+t.px(29), day, t.px(2), white)
	t.c.textRight(fBig, right, y0+t.px(72), dm, white)
	t.c.textRight(fBig, right, y0+t.px(106), hm, white)
	// thin divider
	dx := right - rw - t.px(16)
	t.c.fillRect(dx, y0+t.px(18), dx+t.px(2), y0+h-t.px(18), white)

	// left: order number, as big as it fits
	t.c.textSpaced(t.f(condSemiBold, 24), x0+t.px(20), y0+t.px(32), "N° DE COMMANDE", t.px(3), white)
	maxW := dx - x0 - t.px(34)
	nf := fitFace(condBlack, 84*t.s, o.Name, 0, maxW)
	t.c.text(nf, x0+t.px(16), y0+h-t.px(14), o.Name, white)
	t.y = y0 + h
}

// ---------- test banner ----------

func (t *ticket) testBand() {
	h := t.px(58)
	y0 := t.y
	t.c.polygon([]pt{{float32(t.P), float32(y0)}, {float32(t.W - t.P), float32(y0)}, {float32(t.W - t.P), float32(y0 + h)}, {float32(t.P), float32(y0 + h)}},
		stripes(t.px(30), t.px(15)))
	label := "TEST · NE PAS PRÉPARER"
	sp := t.px(2)
	f := fitFace(condBlack, 32*t.s, label, sp, t.CW-t.px(80))
	w := spacedWidth(f, label, sp) + t.px(30)
	t.c.fillRect(t.W/2-w/2, y0+t.px(8), t.W/2+w/2, y0+h-t.px(8), white)
	t.c.textSpacedCenter(f, t.W/2, y0+h/2+capHeight(f)/2, label, sp, black)
	t.y = y0 + h
}

// ---------- pickup / delivery ----------

type line struct {
	f       font.Face
	s       string
	lh      int // line height
	before  int // extra space above
	spacing int
	bullet  bool
}

func (t *ticket) stackHeight(lines []line) int {
	h := 0
	for _, l := range lines {
		h += l.before + l.lh
	}
	return h
}

// drawStack draws lines from top y; each line's baseline sits at the bottom of its line box minus descent.
func (t *ticket) drawStack(x, y int, lines []line) int {
	for _, l := range lines {
		y += l.before
		baseline := y + (l.lh+capHeight(l.f))/2
		if l.spacing > 0 {
			t.c.textSpaced(l.f, x, baseline, l.s, l.spacing, black)
		} else {
			t.c.text(l.f, x, baseline, l.s, black)
		}
		y += l.lh
	}
	return y
}

func (t *ticket) pickupBlock() {
	o := t.o
	x0, x1 := t.P, t.W-t.P
	pad := t.px(18)
	innerW := x1 - x0 - 2*pad
	th := t.px(4)

	var rows []line
	labelF := t.f(condSemiBold, 22)
	bigF := t.f(sansBold, 40)
	for i, a := range o.PickupAttrs() {
		before := t.px(4)
		if i > 0 {
			before = t.px(12)
		}
		rows = append(rows, line{f: labelF, s: strings.ToUpper(clean(prettyKey(a.Key))), lh: t.px(28), before: before, spacing: t.px(2)})
		for _, l := range wrap(bigF, clip(clean(prettyValue(a.Value)), 200), innerW) {
			rows = append(rows, line{f: bigF, s: l, lh: t.px(46)})
		}
	}
	if len(rows) == 0 {
		rows = append(rows, line{f: t.f(sansMedium, 30), s: "Pas de date de retrait indiquée", lh: t.px(40)})
	}

	stripH := t.px(48)
	h := stripH + pad + t.stackHeight(rows) + pad - t.px(4)
	y0 := t.y
	r := float32(t.px(12))
	// frame: black rounded box, white inside below the title strip
	t.c.roundRect(x0, y0, x1, y0+h, r, black)
	ir := max(0, r-float32(th))
	t.c.fillRect(x0+th, y0+stripH, x1-th, y0+h-th-int(ir), white)
	t.c.roundRect(x0+th, y0+h-th-2*int(ir)-1, x1-th, y0+h-th, ir, white)

	// title with a small bag icon
	tf := t.f(condExtraBold, 30)
	ix := x0 + pad
	iconW := t.bagIcon(ix, y0+stripH/2, t.px(26))
	t.c.textSpaced(tf, ix+iconW+t.px(12), y0+stripH/2+capHeight(tf)/2, "RETRAIT EN MAGASIN", t.px(2), white)

	t.drawStack(x0+pad, y0+stripH+pad-t.px(6), rows)
	t.y = y0 + h
}

// bagIcon draws a white shopping bag centered vertically on cy; returns its width.
func (t *ticket) bagIcon(x, cy, size int) int {
	w, h := size, size
	top := cy - h/2 + h/4
	t.c.roundRect(x, top, x+w, cy+h/2, float32(size)/8, white)
	// handle
	hx0, hx1 := x+w/4, x+w-w/4
	ht := max(2, size/8)
	t.c.fillRect(hx0, cy-h/2, hx0+ht, top+1, white)
	t.c.fillRect(hx1-ht, cy-h/2, hx1, top+1, white)
	t.c.fillRect(hx0, cy-h/2, hx1, cy-h/2+ht, white)
	return w
}

// ---------- customer ----------

func (t *ticket) sectionLabel(label, right string) {
	f := t.f(condExtraBold, 26)
	sp := t.px(3)
	base := t.y + capHeight(f)
	w := t.c.textSpaced(f, t.P, base, label, sp, black)
	x1 := t.W - t.P
	if right != "" {
		rf := t.f(condSemiBold, 26)
		t.c.textRight(rf, x1, base, right, black)
		x1 -= textWidth(rf, right) + t.px(14)
	}
	ly := base - capHeight(f)/2 - t.px(1)
	t.c.hline(t.P+w+t.px(14), x1, ly, t.px(3))
	t.y = base + t.px(14)
}

func (t *ticket) customer() {
	o := t.o
	t.sectionLabel("CLIENT", "")
	if o.NoPII {
		f := t.f(sansItalic, 26)
		for _, l := range wrap(f, "Nom et téléphone du client : voir la commande dans Shopify (accès aux données client non activé).", t.CW) {
			t.y += t.px(32)
			t.c.text(f, t.P, t.y, l, black)
		}
		t.y += t.px(8)
		return
	}
	name := clip(clean(o.CustomerName), 80)
	if name == "" {
		name = "Client sans nom"
	}
	nf := t.f(sansBold, 44)
	for _, l := range wrap(nf, name, t.CW) {
		t.y += t.px(48)
		t.c.text(nf, t.P, t.y, l, black)
	}
	if p := strings.TrimSpace(o.Phone); p != "" {
		pf := t.f(sansSemiBold, 40)
		t.y += t.px(52)
		iw := t.phoneIcon(t.P, t.y-capHeight(pf)/2, t.px(30))
		t.c.text(pf, t.P+iw+t.px(12), t.y, formatPhone(p), black)
	}
	if e := clip(clean(o.Email), 120); e != "" {
		ef := t.f(sansRegular, 26)
		for _, l := range wrap(ef, e, t.CW) {
			t.y += t.px(36)
			t.c.text(ef, t.P, t.y, l, black)
		}
	}
	t.y += t.px(10)
}

// phoneIcon draws a small smartphone centered on cy; returns its width.
func (t *ticket) phoneIcon(x, cy, h int) int {
	w := h * 6 / 10
	th := max(2, t.px(3))
	t.c.strokeRoundRect(x, cy-h/2, x+w, cy+h/2, float32(h)/7, th)
	t.c.fillRect(x+w/2-t.px(4), cy+h/2-th-t.px(5), x+w/2+t.px(4), cy+h/2-th-t.px(2), black)
	return w
}

// ---------- items ----------

func (t *ticket) items() {
	o := t.o
	lines := o.ticketLines()
	t.sectionLabel("ARTICLES", o.countLabel())
	t.y += t.px(6)

	nf := t.f(sansBold, 32)
	vf := t.f(sansSemiBold, 30)
	propF := t.f(sansRegular, 25)
	pf := t.f(sansSemiBold, 30)
	uf := t.f(sansRegular, 22)
	qf := t.f(condBlack, 38)
	lf := t.f(condExtraBold, 27)

	const maxItems = 100
	for i, li := range lines {
		if i == maxItems {
			t.y += t.px(10)
			t.c.text(t.f(sansBold, 30), t.P, t.y+t.px(26), fmt.Sprintf("… et %d autres lignes : voir Shopify", len(lines)-maxItems), black)
			t.y += t.px(44)
			break
		}
		y0 := t.y
		box := t.px(30)
		bh := t.px(46)
		t.c.checkbox(t.P, y0+(bh-box)/2, box, max(2, t.px(3)))

		qs := fmt.Sprintf("%d×", li.Qty)
		bw := max(t.px(60), textWidth(qf, qs)+t.px(18))
		bx := t.P + box + t.px(12)
		t.c.roundRect(bx, y0, bx+bw, y0+bh, float32(t.px(9)), black)
		t.c.textCenter(qf, bx+bw/2+t.px(1), y0+bh/2+capHeight(qf)/2, qs, white)

		priceS := li.Total().String()
		pw := textWidth(pf, priceS)
		if li.Loan {
			pw = spacedWidth(lf, "À PRÊTER", t.px(1)) + t.px(28)
		}
		unitS := ""
		if li.Qty > 1 && !li.Loan {
			unitS = li.UnitPrice.String() + " / u."
			pw = max(pw, textWidth(uf, unitS))
		}
		nameX := bx + bw + t.px(14)
		nameMax := t.W - t.P - nameX - pw - t.px(14)

		first := y0 + bh/2 + capHeight(nf)/2
		ly := first
		for k, l := range wrap(nf, clip(clean(li.Title), 160), nameMax) {
			if k > 0 {
				ly += t.px(38)
			}
			t.c.text(nf, nameX, ly, l, black)
		}
		if li.Loan {
			x0 := t.W - t.P - pw
			t.c.roundRect(x0, y0+t.px(3), t.W-t.P, y0+bh-t.px(3), float32(bh-t.px(6))/2, black)
			t.c.textSpaced(lf, x0+t.px(14), y0+bh/2+capHeight(lf)/2, "À PRÊTER", t.px(1), white)
		} else {
			t.c.textRight(pf, t.W-t.P, first, priceS, black)
		}
		bottom := y0 + bh
		if unitS != "" {
			t.c.textRight(uf, t.W-t.P, first+t.px(30), unitS, black)
			bottom = max(bottom, first+t.px(36))
		}

		variant := clip(clean(li.Variant), 160)
		if variant != "" && variant != "Default Title" {
			for k, l := range wrap(vf, variant, nameMax-t.px(22)) {
				ly += t.px(40)
				if k == 0 {
					// ▸ bullet
					cy := float32(ly - capHeight(vf)/2)
					sz := float32(t.px(9))
					t.c.polygon([]pt{{float32(nameX), cy - sz}, {float32(nameX) + sz*1.4, cy}, {float32(nameX), cy + sz}}, image.NewUniform(black))
				}
				t.c.text(vf, nameX+t.px(22), ly, l, black)
			}
		}
		for _, p := range visibleAttrs(li.Props) {
			txt := clip(clean(p.Key), 80) + " : " + clip(clean(p.Value), 300)
			for _, l := range wrap(propF, txt, t.W-t.P-nameX) {
				ly += t.px(33)
				t.c.text(propF, nameX, ly, l, black)
			}
		}
		bottom = max(bottom, ly+t.px(10))
		t.y = bottom + t.px(12)
		if i < len(lines)-1 {
			t.c.dottedLine(t.P, t.W-t.P, t.y, t.px(3), t.px(5), max(1, t.px(2)))
			t.y += t.px(14)
		}
	}
}

// ---------- totals & payment ----------

func (t *ticket) totals() {
	o := t.o
	x1 := t.W - t.P
	t.c.hline(t.P, x1, t.y, t.px(3))
	t.y += t.px(8)

	rf := t.f(sansMedium, 28)
	row := func(label, amount string) {
		t.y += t.px(38)
		t.c.text(rf, t.P, t.y, label, black)
		t.c.textRight(rf, x1, t.y, amount, black)
	}
	row("Sous-total", o.Subtotal.String())
	if o.Discounts.Cents != 0 {
		label := "Remise"
		if len(o.DiscountCodes) > 0 {
			label += " (" + clean(strings.Join(o.DiscountCodes, ", ")) + ")"
		}
		if textWidth(rf, label) > t.CW-t.px(160) {
			label = "Remise"
		}
		row(label, Money{Cents: -abs64(o.Discounts.Cents), Currency: o.Discounts.Currency}.String())
	}
	if o.Shipping.Cents != 0 { // never for pickup orders; kept only so the total always adds up
		row("Frais", o.Shipping.String())
	}
	t.y += t.px(14)
	t.c.hline(t.P, x1, t.y, t.px(3))

	tf := t.f(condBlack, 46)
	af := t.f(condBlack, 58)
	t.y += t.px(14) + capHeight(af)
	t.c.textSpaced(tf, t.P, t.y, "TOTAL", t.px(2), black)
	t.c.textRight(af, x1, t.y, o.Total.String(), black)
	t.y += t.px(20)

	// payment status pill
	h := t.px(60)
	y0 := t.y
	pillF := t.f(condExtraBold, 34)
	noteF := t.f(sansItalic, 24)
	var label, sub string
	filled := false
	switch o.Financial {
	case "PAID":
		label, filled = "PAYÉE EN LIGNE", true
		sub = "Kwisatz : encaisser en « Paiement Ligne »"
	case "PARTIALLY_PAID":
		label = "À ENCAISSER : " + o.Outstanding.String()
		sub = "Commande payée en partie en ligne"
	case "AUTHORIZED":
		label = "PAIEMENT AUTORISÉ"
		sub = "À valider (capturer) dans Shopify"
	case "REFUNDED":
		label = "REMBOURSÉE"
	case "PARTIALLY_REFUNDED":
		label, filled = "PAYÉE · REMBOURSÉE EN PARTIE", true
	case "VOIDED", "EXPIRED":
		label = "PAIEMENT ANNULÉ"
	default:
		amount := o.Outstanding
		if amount.Cents == 0 {
			amount = o.Total
		}
		label = "À ENCAISSER : " + amount.String()
		sub = "Paiement non reçu en ligne"
	}
	sp := t.px(2)
	lf := fitFace(condExtraBold, 34*t.s, label, sp, t.CW-t.px(90))
	_ = pillF
	lw := spacedWidth(lf, label, sp)
	if filled {
		t.c.roundRect(t.P, y0, x1, y0+h, float32(h)/2, black)
		cs := t.px(30)
		cx := t.W/2 - (lw+cs+t.px(12))/2
		t.c.checkmark(float32(cx), float32(y0+h/2-cs/2), float32(cs), float32(t.px(5)), white)
		t.c.textSpaced(lf, cx+cs+t.px(12), y0+h/2+capHeight(lf)/2, label, sp, white)
	} else {
		t.c.strokeRoundRect(t.P, y0, x1, y0+h, float32(h)/2, t.px(5))
		t.c.textSpacedCenter(lf, t.W/2, y0+h/2+capHeight(lf)/2, label, sp, black)
	}
	t.y = y0 + h
	if sub != "" {
		t.y += t.px(34)
		t.c.textCenter(noteF, t.W/2, t.y, sub, black)
		t.y += t.px(4)
	}
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// ---------- customer note & extra info ----------

func (t *ticket) note() {
	text := clip(clean(t.o.Note), 900)
	pad := t.px(18)
	f := t.f(sansItalic, 30)
	lines := wrap(f, "« "+text+" »", t.CW-2*pad)
	if len(lines) > 14 {
		lines = append(lines[:14], "[…] (suite dans Shopify)")
	}
	lf := t.f(condExtraBold, 24)
	h := pad + capHeight(lf) + t.px(10) + len(lines)*t.px(38) + pad
	y0 := t.y
	t.c.dashedRect(t.P, y0, t.W-t.P, y0+h, t.px(10), t.px(7), max(2, t.px(3)))
	y := y0 + pad + capHeight(lf)
	t.c.textSpaced(lf, t.P+pad, y, "NOTE DU CLIENT", t.px(3), black)
	y += t.px(10)
	for _, l := range lines {
		y += t.px(38)
		t.c.text(f, t.P+pad, y-t.px(6), l, black)
	}
	t.y = y0 + h
}

func (t *ticket) infos(attrs []Attr) {
	t.sectionLabel("INFOS", "")
	kf := t.f(sansSemiBold, 26)
	vf := t.f(sansRegular, 26)
	for _, a := range attrs {
		k := clip(clean(prettyKey(a.Key)), 120) + " : "
		kw := textWidth(kf, k)
		if kw > t.CW*45/100 {
			// long question: key on its own line(s), answer below
			for _, l := range wrap(kf, clip(clean(prettyKey(a.Key)), 120), t.CW) {
				t.y += t.px(34)
				t.c.text(kf, t.P, t.y, l, black)
			}
			for _, l := range wrap(vf, clip(clean(a.Value), 400), t.CW-t.px(20)) {
				t.y += t.px(34)
				t.c.text(vf, t.P+t.px(20), t.y, l, black)
			}
			continue
		}
		for i, l := range wrap(vf, clip(clean(a.Value), 400), t.CW-kw) {
			t.y += t.px(34)
			if i == 0 {
				t.c.text(kf, t.P, t.y, k, black)
			}
			t.c.text(vf, t.P+kw, t.y, l, black)
		}
	}
	t.y += t.px(6)
}

// ---------- to-do boxes ----------

func (t *ticket) checklist() {
	labels := []string{"Saisie Kwisatz", "Préparée", "Retirée"}
	box := t.px(32)
	gapIn := t.px(10)
	var f font.Face
	total := 0
	for size := 30.0; size >= 18; size-- {
		f = t.f(condBold, size)
		total = 0
		for _, l := range labels {
			total += box + gapIn + textWidth(f, l)
		}
		if t.CW-total >= t.px(24)*(len(labels)-1) {
			break
		}
	}
	gap := (t.CW - total) / (len(labels) - 1)
	x := t.P
	for _, l := range labels {
		t.c.checkbox(x, t.y, box, max(2, t.px(3)))
		t.c.text(f, x+box+gapIn, t.y+box/2+capHeight(f)/2, l, black)
		x += box + gapIn + textWidth(f, l) + gap
	}
	t.y += box
}

// ---------- footer: QR code to open the order ----------

func (t *ticket) footer() {
	o := t.o
	t.c.dottedLine(t.P, t.W-t.P, t.y, t.px(3), t.px(5), max(1, t.px(2)))
	t.y += t.px(18)
	handle := t.opt.StoreHandle
	if handle == "" {
		handle = "boutique"
	}
	url := fmt.Sprintf("https://admin.shopify.com/store/%s/orders/%s", handle, o.LegacyID())
	drawn := t.c.qrCode(t.P, t.y, t.px(132), url)

	x := t.P + drawn + t.px(18)
	ct := o.CreatedAt.Local()
	lines := []line{
		{f: t.f(sansSemiBold, 24), s: "Scannez avec un téléphone", lh: t.px(30)},
		{f: t.f(sansRegular, 24), s: "pour ouvrir la commande", lh: t.px(30)},
		{f: t.f(sansRegular, 24), s: "dans Shopify.", lh: t.px(30)},
		{f: t.f(sansRegular, 21), s: "Reçue le " + dateLongFR(ct) + " à " + hourFR(ct), lh: t.px(28), before: t.px(10)},
	}
	maxW := t.W - t.P - x
	for i := range lines {
		for size := 24.0; textWidth(lines[i].f, lines[i].s) > maxW && size > 12; size-- {
			lines[i].f = t.f(sansRegular, size)
		}
	}
	th := t.stackHeight(lines)
	top := t.y + max(0, (drawn-th)/2)
	end := t.drawStack(x, top, lines)
	t.y = max(t.y+drawn, end)

	// small closing mountains
	t.y += t.px(34)
	cx := float32(t.W / 2)
	b := float32(t.y)
	u := float32(t.px(9))
	t.c.polygon([]pt{{cx - 3*u, b}, {cx - 1.2*u, b - 2.2*u}, {cx - 0.2*u, b - 1.1*u}, {cx + 1*u, b - 2.8*u}, {cx + 3*u, b}}, image.NewUniform(black))
	t.c.hline(t.P+t.px(70), int(cx-3.8*u), t.y-t.px(2), t.px(2))
	t.c.hline(int(cx+3.8*u), t.W-t.P-t.px(70), t.y-t.px(2), t.px(2))
	t.y += t.px(4)
}

// clip shortens s to at most n characters.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// renderPlainTicket is the emergency version: plain lines of text, no drawings.
func renderPlainTicket(o *Order, opt ticketOptions) *image.Gray {
	w := opt.Width
	if w <= 0 {
		w = 576
	}
	k := float64(w) / 576
	c := newCanvas(w, min(4000+len(o.Items)*300, 60000))
	y := 10
	put := func(name string, size float64, s string) {
		f := face(name, size*k)
		for _, l := range wrap(f, clip(clean(s), 600), w-20) {
			y += int(size * 1.3 * k)
			c.text(f, 10, y, l, black)
		}
	}
	put(sansBold, 44, "COMMANDE WEB "+o.Name)
	put(sansRegular, 26, "Reçue le "+dateLongFR(o.CreatedAt.Local())+" à "+hourFR(o.CreatedAt.Local()))
	put(sansBold, 34, "RETRAIT EN MAGASIN")
	for _, a := range o.PickupAttrs() {
		put(sansBold, 32, prettyKey(a.Key)+" : "+prettyValue(a.Value))
	}
	put(sansBold, 36, o.CustomerName)
	put(sansSemiBold, 34, formatPhone(o.Phone))
	for _, li := range o.ticketLines() {
		title := fmt.Sprintf("%d x %s", li.Qty, li.Title)
		if li.Loan {
			title += " : À PRÊTER"
		}
		put(sansBold, 32, title)
		if li.Variant != "" && li.Variant != "Default Title" {
			put(sansSemiBold, 30, "    "+li.Variant)
		}
		for _, p := range visibleAttrs(li.Props) {
			put(sansRegular, 26, "    "+p.Key+" : "+p.Value)
		}
	}
	put(sansBold, 40, "TOTAL "+o.Total.String())
	switch o.Financial {
	case "PAID":
		put(sansBold, 30, "PAYÉE EN LIGNE")
	default:
		put(sansBold, 30, "PAIEMENT À VÉRIFIER DANS SHOPIFY")
	}
	put(sansRegular, 28, o.Note)
	return c.mono(y + 40)
}
