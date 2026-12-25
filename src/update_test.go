package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeZip(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := z.Create(n)
		w.Write([]byte(c))
	}
	z.Close()
	return b.Bytes()
}

func TestFindUpdate(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2026.12.25.2", "2026.12.25.1", true}, {"2026.12.25.10", "2026.12.25.9", true}, {"2027.1.2", "2026.12.31.5", true},
		{"2026.12.25.1", "2026.12.25.1", false}, {"2026.12.25", "2026.12.25.1", false}, {"2026.12.25.1.0", "2026.12.25.1", false}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%s, %s) must be %v", c.a, c.b, c.want)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COMMANDESWEB_MAJ_URL", "http://127.0.0.1:1/none")
	os.MkdirAll(filepath.Join(home, "Downloads"), 0o755)
	put := func(name string, data []byte) { os.WriteFile(filepath.Join(home, "Downloads", name), data, 0o644) }
	exe := func(v string) string { return "xxx" + strings.Replace(versionMark, version(), v, 1) + "yyy" }

	if findUpdate(context.Background()) != nil {
		t.Fatal("nothing to find")
	}
	put("CommandesWeb.zip", makeZip(map[string]string{"CommandesWeb/CommandesWeb.exe": "an old program without version"}))
	put("CommandesWeb (2).zip", []byte("damaged"))
	put("autre.zip", makeZip(map[string]string{"CommandesWeb.exe": exe("2099.1.1")})) // not ours by name
	if u := findUpdate(context.Background()); u != nil {
		t.Fatalf("found %s in %s", u.version, u.from)
	}
	put("CommandesWeb (3).zip", makeZip(map[string]string{"CommandesWeb/CommandesWeb.exe": exe("2027.1.9"), "CommandesWeb/LISEZ-MOI.txt": "new"}))
	put("CommandesWeb (4).zip", makeZip(map[string]string{"__MACOSX/CommandesWeb/CommandesWeb.exe": exe("2098.1.1"), "CommandesWeb/CommandesWeb.exe": exe("2027.1.10"), "CommandesWeb/config.json": "{}"}))
	put("CommandesWeb (5).zip", makeZip(map[string]string{"CommandesWeb/CommandesWeb.exe": exe("2027.1.8") + exe("2027.1.7")}))
	u := findUpdate(context.Background())
	if u == nil || u.version != "2027.1.10" || string(u.exe) != exe("2027.1.10") {
		t.Fatalf("got %+v", u)
	}
}

func TestCheckProducts(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	item := func(title, variant string, qty int, price string) map[string]any {
		return map[string]any{"title": title, "variantTitle": variant, "quantity": qty, "currentQuantity": qty, "sku": "", "customAttributes": []any{}, "originalUnitPriceSet": money(price)}
	}
	day := "jeudi 24 décembre 2026"
	order := func(id int, items ...map[string]any) {
		f.addOrder(id, fmt.Sprintf("#%d", id), time.Now().Add(-time.Duration(id)*time.Hour), map[string]any{
			"customAttributes": []map[string]any{{"key": "Date de retrait", "value": day}}, "lineItems": map[string]any{"nodes": items}})
	}
	parts, machine := item("Réservation · Raclette « 250 » (parts)", day, 2, "0"), item("Réservation · Appareil à raclette (prêts)", day, 1, "0")
	order(101, parts, machine, item(`Raclette la "250"`, "Emprunt", 2, "13"))
	order(102, parts, item(`Raclette la "250"`, "Sans", 2, "13"), item("Réservation · Fondue (parts)", day, 4, "0"), item("Fondue pour 4", "", 1, "40"))
	order(103, item("Sac offert", "", 1, "0"), item("Tartelette", "", 1, "3.5"))
	a.command(context.Background(), "Vérifier")
	got := readJournal(dir)
	for _, want := range []string{"dans les 3 commandes", "Raclette « 250 » (parts)", "caché, car le vrai produit est déjà sur le ticket (2 commande(s)",
		"affiché « À PRÊTER » (1 commande(s), ex : 101)", "Fondue (parts)", "IMPRIMÉ TEL QUEL (1 commande(s), ex : 102)", "Sac offert", "sans « Réservation » dans le nom"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Tartelette") {
		t.Error("normal products are not listed")
	}
	wantPrinted(t, dir, "")
	for _, q := range f.queries {
		if c := queryCost(q); c > 900 {
			t.Errorf("query too big: %d", c)
		}
	}
}
