package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Money is an amount in cents.
type Money struct {
	Cents    int64
	Currency string
}

func parseMoney(amount, currency string) Money {
	amount = strings.TrimSpace(amount)
	neg := strings.HasPrefix(amount, "-")
	amount = strings.TrimPrefix(amount, "-")
	whole, frac, _ := strings.Cut(amount, ".")
	frac = (frac + "00")[:2]
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	c := w*100 + f
	if neg {
		c = -c
	}
	return Money{Cents: c, Currency: currency}
}

func (m Money) String() string {
	c := m.Cents
	sign := ""
	if c < 0 {
		sign = "−"
		c = -c
	}
	whole := strconv.FormatInt(c/100, 10)
	// thousands separator
	var parts []string
	for len(whole) > 3 {
		parts = append([]string{whole[len(whole)-3:]}, parts...)
		whole = whole[:len(whole)-3]
	}
	parts = append([]string{whole}, parts...)
	s := fmt.Sprintf("%s%s,%02d", sign, strings.Join(parts, " "), c%100)
	switch m.Currency {
	case "", "EUR":
		return s + " €"
	default:
		return s + " " + m.Currency
	}
}

func (m Money) IsZero() bool { return m.Cents == 0 }

type Attr struct{ Key, Value string }

type LineItem struct {
	Title     string
	Variant   string
	SKU       string
	Qty       int
	UnitPrice Money
	Props     []Attr
}

func (li LineItem) Total() Money {
	return Money{Cents: li.UnitPrice.Cents * int64(li.Qty), Currency: li.UnitPrice.Currency}
}

type Order struct {
	ID        string // gid://shopify/Order/123
	Name      string // #1052
	CreatedAt time.Time
	Cancelled bool
	Test      bool
	Financial string // PAID, PENDING, ...
	Source    string

	CustomerName string
	Phone        string
	Email        string
	NoPII        bool // Shopify refused access to name/phone/email

	Note  string
	Attrs []Attr
	Items []LineItem

	Subtotal      Money // sum of unit price × qty (before discounts)
	Discounts     Money
	DiscountCodes []string
	Shipping      Money
	Total         Money
	Outstanding   Money
}

// LegacyID is the numeric id used in admin URLs.
func (o *Order) LegacyID() string {
	if i := strings.LastIndex(o.ID, "/"); i >= 0 {
		return o.ID[i+1:]
	}
	return o.ID
}

// ---------- French formatting ----------

var (
	joursFR     = []string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}
	moisFR      = []string{"", "janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
	moisCourtFR = []string{"", "janv.", "févr.", "mars", "avril", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}
)

func dateLongFR(t time.Time) string {
	return fmt.Sprintf("%s %d %s", joursFR[t.Weekday()], t.Day(), moisFR[t.Month()])
}

func capitalize(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}

func hourFR(t time.Time) string { return t.Format("15:04") }

// formatPhone turns +33612345678 into 06 12 34 56 78.
func formatPhone(p string) string {
	p = strings.TrimSpace(p)
	var d strings.Builder
	for i, r := range p {
		if unicode.IsDigit(r) || (r == '+' && i == 0) {
			d.WriteRune(r)
		}
	}
	s := d.String()
	switch {
	case strings.HasPrefix(s, "+33") && len(s) == 12:
		s = "0" + s[3:]
	case strings.HasPrefix(s, "0033") && len(s) == 13:
		s = "0" + s[4:]
	}
	if len(s) == 10 && s[0] == '0' {
		return s[0:2] + " " + s[2:4] + " " + s[4:6] + " " + s[6:8] + " " + s[8:10]
	}
	return p
}

// fold lowercases and strips accents, for matching attribute names.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var pickupWords = []string{"retrait", "pickup", "pick-up", "pick up", "collect", "creneau", "date", "heure", "horaire", "livraison", "delivery", "time", "jour"}

func isPickupKey(k string) bool {
	f := fold(k)
	for _, w := range pickupWords {
		if strings.Contains(f, w) {
			return true
		}
	}
	return false
}

// visibleAttrs drops private attributes (Shopify convention: key starts with "_").
func visibleAttrs(attrs []Attr) []Attr {
	var out []Attr
	for _, a := range attrs {
		if strings.HasPrefix(a.Key, "_") || strings.TrimSpace(a.Value) == "" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (o *Order) PickupAttrs() []Attr {
	var out []Attr
	for _, a := range visibleAttrs(o.Attrs) {
		if isPickupKey(a.Key) {
			out = append(out, a)
		}
	}
	return out
}

func (o *Order) OtherAttrs() []Attr {
	var out []Attr
	for _, a := range visibleAttrs(o.Attrs) {
		if !isPickupKey(a.Key) {
			out = append(out, a)
		}
	}
	return out
}

var dateLayouts = []string{
	"2006-01-02", "02/01/2006", "2/1/2006", "2006/01/02", "02-01-2006", "02.01.2006",
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04", "02/01/2006 15:04",
}

// Attribute names used by common pickup / delivery date apps, in French.
var keyFR = map[string]string{
	"pickup-date": "Date de retrait", "pickup date": "Date de retrait", "pickup_date": "Date de retrait",
	"pickup-time": "Heure de retrait", "pickup time": "Heure de retrait", "pickup_time": "Heure de retrait",
	// everything is picked up at the shop, so "delivery" dates are pickup dates too
	"delivery-date": "Date de retrait", "delivery date": "Date de retrait", "delivery_date": "Date de retrait",
	"delivery-time": "Heure de retrait", "delivery time": "Heure de retrait", "delivery_time": "Heure de retrait",
	"checkout-method": "Mode", "checkout method": "Mode", "checkout_method": "Mode",
	"pickup-location-company": "Lieu de retrait", "pickup location": "Lieu de retrait",
}

var valueFR = map[string]string{"pickup": "Retrait en magasin"}

func prettyKey(k string) string {
	if v, ok := keyFR[strings.ToLower(strings.TrimSpace(k))]; ok {
		return v
	}
	return strings.TrimSpace(k)
}

// prettyValue renders dates as "Jeudi 24 décembre", leaves anything else as typed.
func prettyValue(v string) string {
	v = strings.TrimSpace(v)
	if fr, ok := valueFR[strings.ToLower(v)]; ok {
		return fr
	}
	for _, l := range dateLayouts {
		if t, err := time.ParseInLocation(l, v, time.Local); err == nil {
			s := capitalize(dateLongFR(t))
			if strings.Contains(l, "15:04") && (t.Hour() != 0 || t.Minute() != 0) {
				s += " · " + t.Format("15h04")
			}
			return s
		}
	}
	return v
}
