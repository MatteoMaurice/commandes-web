package main

// What happens when things go wrong at the shop: power cuts, no internet,
// printer off, damaged files, odd orders.

import (
	"bufio"
	"context"
	"errors"
	"image"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func readJournal(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "journal.txt"))
	return string(b)
}

func clearPrints(dir string) { os.RemoveAll(filepath.Join(dir, "sortie-test")) }

// reboot starts a brand new program on the same folder, as after a PC restart.
func reboot(old *App) *App {
	a := &App{dir: old.dir, cfg: old.cfg, st: loadState(old.dir), in: bufio.NewReader(strings.NewReader(""))}
	a.shop = newShopify(old.cfg)
	a.shop.BaseURL = old.shop.BaseURL
	a.startState()
	return a
}

func wantPrinted(t *testing.T, dir, want string) {
	t.Helper()
	if got := strings.Join(printedFiles(t, dir), ","); got != want {
		t.Fatalf("printed %q, want %q\njournal:\n%s", got, want, readJournal(dir))
	}
}

func TestRestartPrintsMissedOrdersOnly(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-5*time.Hour), now.Add(-5*time.Hour)
	f.addOrder(1, "#1", now.Add(-4*time.Hour), nil)
	a.poll(context.Background())
	wantPrinted(t, dir, "Commande-1")

	clearPrints(dir)
	f.addOrder(2, "#2", now.Add(-time.Minute), nil) // while the PC is off
	reboot(a).poll(context.Background())
	wantPrinted(t, dir, "Commande-2")
}

func TestPowerCutDamagesMemoryFile(t *testing.T) {
	for name, damaged := range map[string][]byte{
		"empty": {}, "zeros": make([]byte, 400), "truncated": []byte(`{"debut": "2026-12-`), "null": []byte("null"),
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeShop{allowPII: true}
			a, dir := newTestApp(t, f)
			now := time.Now()
			a.st.Start, a.st.Checked = now.Add(-5*time.Hour), now.Add(-3*time.Hour)
			f.addOrder(1, "#1", now.Add(-4*time.Hour), nil)
			a.poll(context.Background())
			clearPrints(dir)
			f.addOrder(2, "#2", now.Add(-10*time.Minute), nil)
			os.WriteFile(filepath.Join(dir, "etat.json"), damaged, 0o600)
			reboot(a).poll(context.Background())
			wantPrinted(t, dir, "Commande-2") // the missed one, and no duplicate

			// even the backup is damaged: reprint the last 48 h rather than miss one
			clearPrints(dir)
			os.WriteFile(filepath.Join(dir, "etat.json"), damaged, 0o600)
			os.WriteFile(filepath.Join(dir, "etat.json.bak"), damaged, 0o600)
			reboot(a).poll(context.Background())
			wantPrinted(t, dir, "Commande-1,Commande-2")
			if !strings.Contains(readJournal(dir), "abîmée") {
				t.Fatal("the shop must be told why tickets print again")
			}
		})
	}
}

func TestDamagedConfigUsesBackup(t *testing.T) {
	dir := t.TempDir()
	cfg := defaultConfig()
	cfg.Shop, cfg.ClientID, cfg.ClientSecret, cfg.Printer = "x.myshopify.com", "id", "secret", "P"
	if err := cfg.save(dir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "config.json"), make([]byte, 300), 0o600)
	got, err := loadConfig(dir)
	if err != nil || !got.complete() || got.Printer != "P" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestInternetDownThenBack(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	good := a.shop.BaseURL
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)

	a.shop.BaseURL = "http://127.0.0.1:1" // nothing answers
	for i := 0; i < 3; i++ {
		a.poll(context.Background())
	}
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>Connectez-vous au Wi-Fi</html>")) // e.g. a router login page
	}))
	defer broken.Close()
	a.shop.BaseURL = broken.URL
	a.poll(context.Background())
	wantPrinted(t, dir, "")

	f.addOrder(1, "#1", now.Add(-time.Minute), nil)
	a.shop.BaseURL = good
	a.poll(context.Background())
	wantPrinted(t, dir, "Commande-1")
	if a.lastErr != "" || !strings.Contains(readJournal(dir), "Tout refonctionne") {
		t.Fatalf("must recover, lastErr=%q", a.lastErr)
	}
	if a.shopName == "" {
		t.Fatal("shop name must be fetched once internet is back")
	}
}

func TestPrinterRefusesThenWorks(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(1, "#1", now.Add(-2*time.Minute), nil)
	f.addOrder(2, "#2", now.Add(-time.Minute), nil)
	a.saveState() // the program always does this when it starts

	block := filepath.Join(dir, "sortie-test") // a file where the output folder should be: every print fails
	os.WriteFile(block, nil, 0o600)
	a.poll(context.Background())
	if len(a.st.Printed) != 0 || a.lastErr == "" {
		t.Fatal("a refused ticket must stay to be printed, and be reported")
	}
	os.Remove(block)
	reboot(a).poll(context.Background()) // even after a restart in between
	wantPrinted(t, dir, "Commande-1,Commande-2")
}

func TestDrawingBugStillPrints(t *testing.T) {
	defer func() { drawTicket = renderTicket }()
	drawTicket = func(o *Order, opt ticketOptions) *image.Gray {
		if o.Name == "#2" {
			panic("simulated bug")
		}
		return renderTicket(o, opt)
	}
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	for i, n := range []string{"#1", "#2", "#3"} {
		f.addOrder(i+1, n, now.Add(time.Duration(i-10)*time.Minute), nil)
	}
	a.poll(context.Background())
	wantPrinted(t, dir, "Commande-1,Commande-2,Commande-3")
	if !strings.Contains(readJournal(dir), "version simple") {
		t.Fatal("the plain version must be mentioned")
	}
	if _, _, err := a.safeRender(nil); !errors.Is(err, errRender) {
		t.Fatalf("hopeless order must give errRender, got %v", err)
	}
}

func TestUnexpectedBugDoesNotStopTheLoop(t *testing.T) {
	a, dir := newTestApp(t, &fakeShop{})
	if w := a.guard(func() time.Duration { panic("boom") }); w != 30*time.Second {
		t.Fatalf("wait %v", w)
	}
	if !strings.Contains(readJournal(dir), "boom") {
		t.Fatal("must be written to the journal")
	}
}

// Thousands of absurd orders: the ticket must always come out.
func TestRandomOrdersNeverCrash(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	pieces := []string{"", " ", "é", "Tartelette", "🎄🎁", "\n", "\t", "\x00", "\xff\xfe", "مرحبا", "日本語", "‮abc", "'\"<>&%s%d",
		strings.Repeat("W", 300), "Réservation · Raclette (parts)", "Réservation · Appareil (prêts)", "Raclette", "2026-12-24", "31/02/2026", "_x", "#", "€", "–", "a̐é"}
	text := func() string {
		var b strings.Builder
		for n := r.Intn(6); n > 0; n-- {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		return b.String()
	}
	cash := func() Money {
		if r.Intn(4) == 0 {
			return Money{Currency: "EUR"}
		}
		return Money{Cents: r.Int63n(1<<uint(1+r.Intn(50))) - 1000, Currency: []string{"EUR", "", "USD"}[r.Intn(3)]}
	}
	list := func() (out []Attr) {
		for n := r.Intn(4); n > 0; n-- {
			out = append(out, Attr{Key: []string{"Date de retrait", "Créneau", text()}[r.Intn(3)], Value: text()})
		}
		return
	}
	n := 250 // 1500 were run once when this was written
	for i := 0; i < n; i++ {
		o := &Order{ID: text(), Name: text(), Test: r.Intn(4) == 0, NoPII: r.Intn(5) == 0,
			Financial:    []string{"PAID", "PENDING", "PARTIALLY_PAID", "REFUNDED", "VOIDED", "AUTHORIZED", "???", ""}[r.Intn(8)],
			CustomerName: text(), Phone: text(), Email: text(), Note: strings.Repeat(text(), r.Intn(8)), Attrs: list(),
			Subtotal: cash(), Discounts: cash(), Shipping: cash(), Total: cash(), Outstanding: cash(), DiscountCodes: []string{text()}}
		if r.Intn(5) > 0 {
			o.CreatedAt = time.Unix(r.Int63n(4e9), 0)
		}
		items := r.Intn(6)
		if i%100 == 0 {
			items = 150
		}
		for ; items > 0; items-- {
			o.Items = append(o.Items, LineItem{Title: text(), Variant: text(), Qty: r.Intn(20000) - 5, UnitPrice: cash(), Props: list()})
		}
		opt := ticketOptions{Width: []int{384, 512, 576, 640}[r.Intn(4)], ShopName: text(), StoreHandle: text()}
		escposRaster(renderTicket(o, opt), true)
		renderPlainTicket(o, opt)
	}
}

func TestNoRoomForNameDoesNotHang(t *testing.T) {
	o := sampleOrder()
	o.Items[0].UnitPrice = Money{Cents: 1 << 50, Currency: "EUR"}
	o.Items[0].Qty = 20000
	done := make(chan bool, 1)
	go func() { renderTicket(o, ticketOptions{Width: 384}); done <- true }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("endless loop")
	}
}

func FuzzTicket(f *testing.F) {
	f.Add("Tartelette maison", "Myrtille", "Merci 😊", "Marie", "2026-12-24", 2, int64(350), 576)
	f.Add("", "", "", "", "", 0, int64(0), 384)
	f.Fuzz(func(t *testing.T, title, variant, note, name, date string, qty int, cents int64, width int) {
		if width < 200 || width > 1000 { // same limits as config.sanitize
			width = 576
		}
		o := &Order{ID: "gid://shopify/Order/1", Name: "#" + name, CustomerName: name, Phone: date, Email: note, Note: note, CreatedAt: time.Now(),
			Attrs: []Attr{{Key: "Date de retrait", Value: date}, {Key: title, Value: variant}},
			Items: []LineItem{{Title: title, Variant: variant, Qty: qty, UnitPrice: Money{Cents: cents, Currency: "EUR"}, Props: []Attr{{Key: name, Value: note}}}},
			Total: Money{Cents: cents, Currency: "EUR"}, Discounts: Money{Cents: cents, Currency: name}, DiscountCodes: []string{variant}}
		opt := ticketOptions{Width: width, ShopName: name}
		escposRaster(renderTicket(o, opt), true)
		renderPlainTicket(o, opt)
	})
}

// A week of checks every 30 s (about 20 000) plus 700 orders. Slow, so only on request:
// COMMANDESWEB_LONG=1 go test -run TestOneWeek
func TestOneWeekWithoutLeaking(t *testing.T) {
	if os.Getenv("COMMANDESWEB_LONG") == "" {
		t.Skip("long test")
	}
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	heap := func() float64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc) / 1e6
	}
	printed := 0
	for i := 0; i < 20000; i++ {
		if i%29 == 0 {
			f.mu.Lock()
			f.orders, f.queries = nil, nil // the fake server must not grow either
			f.mu.Unlock()
			f.addOrder(i+1, "#"+strconv.Itoa(i+1), time.Now(), nil)
			printed++
		}
		a.poll(context.Background())
		if i%4000 == 0 || i == 19999 {
			t.Logf("check %5d: %5.1f MB, %d goroutines", i, heap(), runtime.NumGoroutine())
		}
	}
	if got := len(printedFiles(t, dir)); got != printed {
		t.Fatalf("%d tickets for %d orders", got, printed)
	}
	if h := heap(); h > 60 {
		t.Fatalf("memory grew to %.0f MB", h)
	}
}

func TestReprint(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	ctx := context.Background()
	now := time.Now()
	a.command(ctx, "reprint") // nothing printed yet: explains, prints nothing
	wantPrinted(t, dir, "")

	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(1, "#1051", now.Add(-3*time.Minute), nil)
	f.addOrder(2, "#1052", now.Add(-2*time.Minute), nil)
	f.addOrder(3, "#1053", now.Add(-time.Minute), map[string]any{"cancelledAt": now.Format(time.RFC3339)}) // never came out
	a.poll(ctx)
	wantPrinted(t, dir, "Commande-1051,Commande-1052")
	first, _ := os.ReadFile(filepath.Join(dir, "sortie-test", "Commande-1052.escpos.bin"))

	typed := func(a *App, text, want string) {
		t.Helper()
		clearPrints(dir)
		a.command(ctx, text)
		wantPrinted(t, dir, want)
	}
	typed(a, "reprint", "Commande-1052")
	again, _ := os.ReadFile(filepath.Join(dir, "sortie-test", "Commande-1052.escpos.bin"))
	if len(first) == 0 || string(first) != string(again) {
		t.Fatal("the reprinted ticket must be identical")
	}
	typed(a, "1051", "Commande-1051") // the number still works
	typed(a, "#1052", "Commande-1052")
	typed(a, " Reprint 1051 ", "Commande-1051")
	typed(a, "Réimprimer", "Commande-1051") // = the last one that came out
	typed(a, "reprint 9999", "")
	typed(a, "reprint le ticket", "")
	typed(a, "test", "Commande-1052")    // the sample ticket is also called #1052...
	typed(a, "reprint", "Commande-1051") // ...but it must not count as the last order

	good := a.shop.BaseURL
	a.shop.BaseURL = "http://127.0.0.1:1"
	typed(a, "reprint", "Commande-1051") // no internet: still works
	a.shop.BaseURL = good

	b := reboot(a)
	typed(b, "REPRINT", "Commande-1051") // still known after a restart
	clearPrints(dir)
	b.poll(ctx)
	wantPrinted(t, dir, "") // reprinting must not trigger anything else

	// memory file written by the previous version, without this information
	b.st.Last = ""
	b.saveState()
	c := reboot(b)
	typed(c, "reprint", "")
	typed(c, "1052", "Commande-1052")
	typed(c, "reprint", "Commande-1052")
}

// Protected customer data switched on in Shopify while the program is already running.
func TestAccessGrantedLater(t *testing.T) {
	f := &fakeShop{denyOrders: true}
	a, dir := newTestApp(t, f)
	ctx := context.Background()
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(1, "#1", now.Add(-time.Minute), nil)
	set := func(deny, pii bool) {
		f.mu.Lock()
		f.denyOrders, f.allowPII = deny, pii
		f.mu.Unlock()
	}
	a.poll(ctx)
	wantPrinted(t, dir, "")
	if !strings.Contains(a.lastErr, "Protected customer data") || !strings.Contains(a.lastErr, "read_orders") {
		t.Fatalf("the message must name the setting to check: %q", a.lastErr)
	}

	set(false, true) // enabled: the waiting order prints complete, without a restart
	a.poll(ctx)
	wantPrinted(t, dir, "Commande-1")
	if a.last.CustomerName != "Marie Dupont" || a.last.Phone == "" || a.last.Note == "" || len(a.last.PickupAttrs()) == 0 {
		t.Fatalf("incomplete ticket: %+v", a.last)
	}

	set(false, false) // names refused: prints without them...
	f.addOrder(2, "#2", time.Now(), nil)
	a.poll(ctx)
	if a.last.Name != "#2" || !a.last.NoPII || a.last.Note == "" {
		t.Fatalf("got %+v", a.last)
	}
	set(false, true) // ...then allowed: back to complete tickets within the hour
	a.shop.tierAt = time.Now().Add(-61 * time.Minute)
	f.addOrder(3, "#3", time.Now(), nil)
	a.poll(ctx)
	if a.last.Name != "#3" || a.last.NoPII || a.last.CustomerName == "" {
		t.Fatalf("got %+v", a.last)
	}
}

// The Shopify part is prepared on one PC, then the folder is copied to the shop's PC.
func TestFolderPreparedOnAnotherPC(t *testing.T) {
	f := &fakeShop{allowPII: true}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	t.Setenv("COMMANDESWEB_API_URL", srv.URL)
	f.addOrder(1, "#900", time.Now().Add(-time.Hour), nil)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	run := func(cfg *Config, typed string) (*Config, string) {
		t.Helper()
		dir := t.TempDir()
		os.Chdir(dir)
		if err := cfg.save(dir); err != nil {
			t.Fatal(err)
		}
		loaded, err := loadConfig(dir)
		if err != nil || (loaded.complete() && !loaded.fromOtherPC()) {
			t.Fatalf("this folder must still ask for the printer: %+v %v", loaded, err)
		}
		a := &App{dir: dir, cfg: loaded, in: bufio.NewReader(strings.NewReader(typed))}
		a.setup(false)
		got, err := loadConfig(dir)
		if err != nil || !got.complete() || got.fromOtherPC() {
			t.Fatalf("setup not finished: %+v %v", got, err)
		}
		return got, dir
	}
	prepared := defaultConfig()
	prepared.Shop, prepared.ClientID, prepared.ClientSecret = "boutique-test.myshopify.com", "id", "secret"

	// window closed at the printer question on the first PC: only the printer is asked here
	got, dir := run(prepared, "1\no\nn\nn\n")
	if got.Printer != "Imprimante ticket (test)" || got.ClientSecret != "secret" {
		t.Fatalf("got %+v", got)
	}
	wantPrinted(t, dir, "Commande-1052") // the test ticket

	// setup finished on the first PC by mistake, with one of its printers
	finished := *prepared
	finished.Printer, finished.Mode, finished.PC = "Microsoft Print to PDF", "windows", "AUTRE-PC"
	got, dir = run(&finished, "\no\nn\nn\n") // Enter = this PC's default printer
	if got.Printer != "Imprimante ticket (test)" || got.Mode != "escpos" {
		t.Fatalf("the other PC's printer must be forgotten: %+v", got)
	}
	wantPrinted(t, dir, "Commande-1052")

	// the secret was changed in Shopify meanwhile: asked again
	old := *prepared
	old.ClientSecret = "wrong"
	if got, _ = run(&old, "\n\nsecret\n1\no\nn\nn\n"); got.ClientSecret != "secret" {
		t.Fatalf("got %+v", got)
	}

	// settings from a version that did not note the PC name are left alone
	older := *prepared
	older.Printer = "P"
	if older.fromOtherPC() || !older.complete() {
		t.Fatal("an existing installation must not ask anything")
	}
}

// Shopify marks the customers' address as "Principal": it must not be accepted by mistake.
func TestOnlyMyshopifyAddressIsAccepted(t *testing.T) {
	a := &App{dir: t.TempDir(), cfg: defaultConfig(),
		in: bufio.NewReader(strings.NewReader("ma-boutique.fr\nhttps://www.ma-boutique.fr/\n\nabc123-xy.myshopify.com\nid\nsecret\n"))}
	a.askShopify()
	if a.cfg.Shop != "abc123-xy.myshopify.com" || a.cfg.ClientID != "id" || a.cfg.ClientSecret != "secret" {
		t.Fatalf("got %+v", a.cfg)
	}
}
