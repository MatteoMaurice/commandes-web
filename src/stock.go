package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// The website counts the stock of each day with extra products at 0 €, whose variant is the pickup day:
//
//	"Réservation · Raclette « 250 » (parts)"      the portions of the real product: only repeats it
//	"Réservation · Appareil à raclette (prêts)"   something the shop lends to the customer
//
// On the ticket, the first kind is left out and the second is shown as something to lend.

type ticketLine struct {
	LineItem
	Loan bool // shown as "À PRÊTER" instead of a price
}

// parseReservation splits "Réservation · Appareil à raclette (prêts)" into its name and "prets".
func parseReservation(li LineItem) (name, kind string, ok bool) {
	const prefix = "reservation"
	title := []rune(norm.NFC.String(strings.TrimSpace(li.Title)))
	if li.UnitPrice.Cents != 0 || len(title) <= len(prefix) || fold(string(title[:len(prefix)])) != prefix {
		return "", "", false
	}
	name = strings.TrimLeft(string(title[len(prefix):]), " \u00a0·•:-–—")
	if i := strings.LastIndex(name, "("); i > 0 && strings.HasSuffix(name, ")") {
		kind = fold(strings.TrimSpace(name[i+1 : len(name)-1]))
		name = strings.TrimSpace(name[:i])
	}
	return name, kind, name != ""
}

// isLoan: "(prêts)", "(prêt)", "(emprunts)"...
func isLoan(kind string) bool {
	return strings.HasPrefix(kind, "pret") || strings.HasPrefix(kind, "emprunt")
}

var smallWords = map[string]bool{"a": true, "l": true, "d": true, "la": true, "le": true, "les": true, "un": true, "une": true,
	"de": true, "du": true, "des": true, "au": true, "aux": true, "et": true, "en": true, "pour": true}

func keyWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !smallWords[w] {
			out[w] = true
		}
	}
	return out
}

// sameProduct: every word of the reservation's name is in the product's name (Raclette « 250 » / Raclette la "250").
func sameProduct(name string, li LineItem) bool {
	have, want := keyWords(li.Title+" "+li.Variant), keyWords(name)
	for w := range want {
		if !have[w] {
			return false
		}
	}
	return len(want) > 0
}

// onPickupDay: the reservation's day is the pickup day already printed at the top of the ticket.
func (o *Order) onPickupDay(li LineItem) bool {
	day := fold(strings.TrimSpace(li.Variant))
	if day == "" || day == "default title" {
		return true
	}
	for _, a := range o.PickupAttrs() {
		if v := fold(prettyValue(a.Value)); len(v) > 5 && (strings.Contains(v, day) || strings.Contains(day, v)) {
			return true
		}
	}
	return false
}

// ticketLines returns the lines to print: real products first, then what to lend.
// A reservation is left out only when it adds nothing (same product, quantity and day);
// in any doubt it is printed as it is in Shopify.
func (o *Order) ticketLines() []ticketLine {
	type reservation struct {
		li         LineItem
		name, kind string
	}
	var lines, loans []ticketLine
	var others []reservation
	for _, li := range o.Items {
		name, kind, ok := parseReservation(li)
		switch {
		case !ok:
			lines = append(lines, ticketLine{LineItem: li})
		case isLoan(kind):
			loan := li
			loan.Title = name
			if o.onPickupDay(li) {
				loan.Variant = ""
			}
			loans = append(loans, ticketLine{LineItem: loan, Loan: true})
		default:
			others = append(others, reservation{li, name, kind})
		}
	}
	products := lines
	for _, r := range others {
		reserved, ordered := 0, 0
		for _, x := range others {
			if fold(x.name) == fold(r.name) {
				reserved += x.li.Qty
			}
		}
		for _, p := range products {
			if sameProduct(r.name, p.LineItem) {
				ordered += p.Qty
			}
		}
		if reserved != ordered || !o.onPickupDay(r.li) {
			lines = append(lines, ticketLine{LineItem: r.li})
		}
	}
	return append(lines, loans...)
}

// countLabel is "2 articles" or "2 articles + 1 prêt".
func (o *Order) countLabel() string {
	n, lent := 0, 0
	for _, l := range o.ticketLines() {
		if l.Loan {
			lent += l.Qty
		} else {
			n += l.Qty
		}
	}
	s := articles(n)
	switch {
	case lent == 1:
		s += " + 1 prêt"
	case lent > 1:
		s += " + " + strings.Replace(articles(lent), "articles", "prêts", 1)
	}
	return s
}

// checkProducts is the "verifier" command: how did the 0 € products of the last 60 days come out on the tickets?
func (a *App) checkProducts(ctx context.Context) {
	fmt.Println("  Lecture des commandes des 60 derniers jours (jusqu'à une minute)…")
	cctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	orders, err := a.shop.recentItems(cctx, a.shop.Now().Add(-60*24*time.Hour))
	if err != nil {
		a.logLine("[!] Vérification impossible : %v", err)
		return
	}
	type seen struct {
		title, how, example string
		orders              int
	}
	var list []*seen
	note := func(o *Order, title, how string) {
		for _, s := range list {
			if s.title == title && s.how == how {
				if s.example != o.Name {
					s.orders, s.example = s.orders+1, o.Name
				}
				return
			}
		}
		list = append(list, &seen{title, how, o.Name, 1})
	}
	const (
		hidden = "[OK] caché, car le vrai produit est déjà sur le ticket"
		loan   = "[OK] affiché « À PRÊTER »"
		asIs   = "[!]  IMPRIMÉ TEL QUEL"
		other  = "[?]  produit à 0 € sans « Réservation » dans le nom, imprimé normalement"
	)
	for _, o := range orders {
		printed := map[string]bool{}
		for _, l := range o.ticketLines() {
			printed[l.Title+"\n"+l.Variant] = true
		}
		for _, li := range o.Items {
			_, kind, ok := parseReservation(li)
			switch {
			case ok && isLoan(kind):
				note(o, li.Title, loan)
			case ok && !printed[li.Title+"\n"+li.Variant]:
				note(o, li.Title, hidden)
			case ok:
				note(o, li.Title, asIs)
			case li.UnitPrice.Cents == 0:
				note(o, li.Title, other)
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].how > list[j].how })
	a.logLine("Produits à 0 € dans les %d commandes des 60 derniers jours :", len(orders))
	for _, s := range list {
		a.logLine("  %s", clip(s.title, 100))
		a.logLine("       %s (%d commande(s), ex : %s)", s.how, s.orders, strings.TrimPrefix(s.example, "#"))
	}
	if len(list) == 0 {
		a.logLine("  aucun.")
	}
}
