package main

import "time"

// sampleOrder is used for the test ticket and the preview images.
func sampleOrder() *Order {
	created := time.Now().Local().Truncate(time.Minute)
	pickup := created.AddDate(0, 0, 2)
	eur := func(c int64) Money { return Money{Cents: c, Currency: "EUR"} }
	return &Order{
		ID:           "gid://shopify/Order/5791234567890",
		Name:         "#1052",
		CreatedAt:    created,
		Financial:    "PAID",
		CustomerName: "Marie Dupont",
		Phone:        "+33612345678",
		Email:        "marie.dupont@exemple.fr",
		Attrs: []Attr{
			{Key: "Date de retrait", Value: pickup.Format("2006-01-02")},
			{Key: "Créneau", Value: "10h00 – 11h00"},
		},
		Note: "Je passerai avec ma fille 😊 Pouvez-vous mettre les tartelettes dans une boîte à part ? Merci !",
		Items: []LineItem{
			{Title: "Bûche de Noël 6 pers.", Variant: "Chocolat praliné", Qty: 1, UnitPrice: eur(3200),
				Props: []Attr{{Key: "Inscription", Value: "Joyeux Noël Mamie !"}}},
			{Title: "Tartelette maison", Variant: "Myrtille", Qty: 2, UnitPrice: eur(350)},
			{Title: "Tartelette maison", Variant: "Framboise", Qty: 2, UnitPrice: eur(350)},
			{Title: "Poulet fermier rôti", Qty: 1, UnitPrice: eur(2000)},
		},
		Subtotal:      eur(6600),
		Discounts:     eur(330),
		DiscountCodes: []string{"NOEL5"},
		Total:         eur(6270),
	}
}

// sampleOrders returns a few variations, used to check the layout.
func sampleOrders() []*Order {
	a := sampleOrder()

	b := sampleOrder()
	b.Name = "#1053"
	b.Test = true
	b.Financial = "PENDING"
	b.CustomerName = "Jean-Baptiste de la Montagne-Fréjusienne"
	b.Phone = "06 98 76 54 32"
	b.Email = ""
	b.Note = ""
	b.Attrs = []Attr{{Key: "Date de retrait", Value: "31/12/2026"}}
	b.Discounts = Money{}
	b.DiscountCodes = nil
	b.Items = []LineItem{
		{Title: "Coffret Sentier des Alpes – sélection de fromages et charcuteries de Maurienne", Variant: "Grand modèle (4-6 personnes)", Qty: 1, UnitPrice: Money{Cents: 5490, Currency: "EUR"}},
		{Title: "Opinel n°8 hêtre", Qty: 3, UnitPrice: Money{Cents: 1170, Currency: "EUR"},
			Props: []Attr{{Key: "Gravure", Value: "Papa"}, {Key: "_internal", Value: "x"}}},
		{Title: "Baguette rustique", Qty: 12, UnitPrice: Money{Cents: 110, Currency: "EUR"}},
	}
	b.Subtotal = Money{Cents: 5490 + 3*1170 + 12*110, Currency: "EUR"}
	b.Total = b.Subtotal
	b.Outstanding = b.Total

	c := sampleOrder()
	c.Name = "#1054"
	c.NoPII = true
	c.Note = ""
	c.Attrs = []Attr{{Key: "Pickup-Date", Value: "24/12/2026"}, {Key: "Pickup-Time", Value: "16:30"}, {Key: "Comment nous avez-vous connus ?", Value: "Bouche à oreille"}}
	c.Items = c.Items[:2]
	c.Subtotal = Money{Cents: 3900, Currency: "EUR"}
	c.Discounts = Money{}
	c.DiscountCodes = nil
	c.Total = c.Subtotal

	// as sent by the website: 0 € "Réservation" lines count the daily stock
	d := sampleOrder()
	d.Name = "#1055"
	d.Attrs = []Attr{{Key: "Date de retrait", Value: "lundi 28 décembre 2026"}, {Key: "Heure de retrait", Value: "18h00"}}
	d.Note = "Retrait en boutique : lundi 28 décembre 2026 à 18h00"
	d.Items = []LineItem{
		{Title: "Réservation · Appareil à raclette (prêts)", Variant: "lundi 28 décembre 2026", Qty: 1, UnitPrice: Money{Currency: "EUR"}},
		{Title: "Réservation · Raclette « 250 » (parts)", Variant: "lundi 28 décembre 2026", Qty: 2, UnitPrice: Money{Currency: "EUR"}},
		{Title: `Raclette la "250"`, Variant: "Emprunt d'appareil à raclette", Qty: 2, UnitPrice: Money{Cents: 1300, Currency: "EUR"}},
	}
	d.Subtotal = Money{Cents: 2600, Currency: "EUR"}
	d.Discounts, d.DiscountCodes, d.Total = Money{}, nil, d.Subtotal
	return []*Order{a, b, c, d}
}
