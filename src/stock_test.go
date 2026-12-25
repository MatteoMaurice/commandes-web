package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestReservationLines(t *testing.T) {
	const day = "lundi 28 décembre 2026"
	free := Money{Currency: "EUR"}
	parts := func(q int) LineItem {
		return LineItem{Title: "Réservation · Raclette « 250 » (parts)", Variant: day, Qty: q, UnitPrice: free}
	}
	machine := func(q int) LineItem {
		return LineItem{Title: "Réservation · Appareil à raclette (prêts)", Variant: day, Qty: q, UnitPrice: free}
	}
	raclette := func(q int, variant string) LineItem {
		return LineItem{Title: `Raclette la "250"`, Variant: variant, Qty: q, UnitPrice: Money{Cents: 1300, Currency: "EUR"}}
	}
	with := func(li LineItem, f func(*LineItem)) LineItem { f(&li); return li }
	tart := LineItem{Title: "Tartelette maison", Variant: "Myrtille", Qty: 3, UnitPrice: Money{Cents: 350, Currency: "EUR"}}

	cases := []struct {
		name  string
		items []LineItem
		want  string // "qty title/variant", loans marked with *
		label string
	}{
		{"the real order from the shop", []LineItem{machine(1), parts(2), raclette(2, "Emprunt d'appareil à raclette")},
			`2 Raclette la "250"/Emprunt d'appareil à raclette | *1 Appareil à raclette/`, "2 articles + 1 prêt"},
		{"no machine needed", []LineItem{parts(1), raclette(1, "Sans appareil")}, `1 Raclette la "250"/Sans appareil`, "1 article"},
		{"two machines and another product", []LineItem{tart, machine(2), parts(12), raclette(12, "Emprunt d'appareil à raclette")},
			`3 Tartelette maison/Myrtille | 12 Raclette la "250"/Emprunt d'appareil à raclette | *2 Appareil à raclette/`, "15 articles + 2 prêts"},
		{"same product with and without machine", []LineItem{parts(5), machine(1), raclette(2, "Emprunt d'appareil à raclette"), raclette(3, "Sans appareil")},
			`2 Raclette la "250"/Emprunt d'appareil à raclette | 3 Raclette la "250"/Sans appareil | *1 Appareil à raclette/`, "5 articles + 1 prêt"},
		{"reservation split in two lines", []LineItem{parts(2), parts(3), raclette(5, "")}, `5 Raclette la "250"/`, "5 articles"},
		// in doubt, nothing is hidden
		{"different quantity", []LineItem{parts(3), raclette(2, "")}, `2 Raclette la "250"/ | 3 Réservation · Raclette « 250 » (parts)/` + day, "5 articles"},
		{"product missing", []LineItem{parts(2), tart}, `3 Tartelette maison/Myrtille | 2 Réservation · Raclette « 250 » (parts)/` + day, "5 articles"},
		{"another day", []LineItem{with(parts(2), func(l *LineItem) { l.Variant = "mardi 29 décembre 2026" }), raclette(2, "")},
			`2 Raclette la "250"/ | 2 Réservation · Raclette « 250 » (parts)/mardi 29 décembre 2026`, "4 articles"},
		{"machine for another day keeps its date", []LineItem{with(machine(1), func(l *LineItem) { l.Variant = "mardi 29 décembre 2026" })},
			`*1 Appareil à raclette/mardi 29 décembre 2026`, "0 article + 1 prêt"},
		{"a paid reservation is a normal product", []LineItem{{Title: "Réservation · Table d'hôtes (parts)", Qty: 2, UnitPrice: Money{Cents: 2500}}},
			`2 Réservation · Table d'hôtes (parts)/`, "2 articles"},
		{"written differently", []LineItem{{Title: "RESERVATION - Appareil à fondue (prêt)", Variant: "Default Title", Qty: 1, UnitPrice: free},
			{Title: "Re\u0301servation : Fondue savoyarde (parts)", Variant: day, Qty: 4, UnitPrice: free}, {Title: "La fondue savoyarde", Qty: 4, UnitPrice: Money{Cents: 1500}}},
			`4 La fondue savoyarde/ | *1 Appareil à fondue/`, "4 articles + 1 prêt"},
	}
	for _, c := range cases {
		o := &Order{Name: "#1", Items: c.items, Attrs: []Attr{{Key: "Date de retrait", Value: day}, {Key: "Heure de retrait", Value: "18h00"}}}
		var got []string
		for _, l := range o.ticketLines() {
			s := fmt.Sprintf("%d %s/%s", l.Qty, l.Title, l.Variant)
			if l.Loan {
				s = "*" + s
			}
			got = append(got, s)
		}
		if g := strings.Join(got, " | "); g != c.want || o.countLabel() != c.label {
			t.Errorf("%s:\n got %s (%s)\nwant %s (%s)", c.name, g, o.countLabel(), c.want, c.label)
		}
	}
	// the pickup day can also be sent as 2026-12-28; without any pickup day nothing is hidden
	o := &Order{Items: []LineItem{parts(2), raclette(2, "")}, Attrs: []Attr{{Key: "Date de retrait", Value: "2026-12-28"}}}
	if n := len(o.ticketLines()); n != 1 {
		t.Errorf("ISO date: %d lines", n)
	}
	o.Attrs = nil
	if n := len(o.ticketLines()); n != 2 {
		t.Errorf("no pickup day: %d lines, want both", n)
	}
	if n := len(o.Items); n != 2 {
		t.Errorf("the order itself must not change")
	}
}
