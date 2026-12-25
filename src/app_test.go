package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeShop struct {
	mu           sync.Mutex
	orders       []map[string]any
	allowPII     bool
	tokenCalls   int
	queries      []string
	expireToken  bool
	removedField string
	denyOrders   bool // protected customer data not enabled at all
}

func (f *fakeShop) addOrder(id int, name string, created time.Time, extra map[string]any) {
	o := map[string]any{
		"id": fmt.Sprintf("gid://shopify/Order/%d", id), "name": name, "createdAt": created.UTC().Format(time.RFC3339),
		"cancelledAt": nil, "test": false, "displayFinancialStatus": "PAID", "sourceName": "web",
		"subtotalPriceSet":      money("14.0"),
		"totalDiscountsSet":     money("0.0"),
		"totalShippingPriceSet": money("0.0"),
		"totalPriceSet":         money("14.0"),
		"totalOutstandingSet":   money("0.0"),
		"discountCodes":         []string{},
		"note":                  "Merci !",
		"customAttributes":      []map[string]any{{"key": "Date de retrait", "value": "2026-12-24"}},
		"lineItems": map[string]any{"nodes": []map[string]any{{
			"title": "Tartelette maison", "variantTitle": "Myrtille", "quantity": 4, "sku": "",
			"customAttributes": []any{}, "originalUnitPriceSet": money("3.5"),
		}}},
		"email": "a@b.fr", "phone": "+33611223344",
		"billingAddress":  map[string]any{"name": "Marie Dupont", "phone": nil},
		"shippingAddress": nil,
		"customer":        map[string]any{"displayName": "Marie Dupont"},
	}
	for k, v := range extra {
		o[k] = v
	}
	f.mu.Lock()
	f.orders = append(f.orders, o)
	f.mu.Unlock()
}

func money(a string) map[string]any {
	return map[string]any{"shopMoney": map[string]any{"amount": a, "currencyCode": "EUR"}}
}

var sinceRe = regexp.MustCompile(`created_at:>='([^']+)'`)

func (f *fakeShop) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/admin/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_secret") != "secret" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		f.mu.Lock()
		f.tokenCalls++
		n := f.tokenCalls
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("tok%d", n), "scope": "read_orders", "expires_in": 86399})
	})
	mux.HandleFunc("/admin/api/2026-10/graphql.json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tok := r.Header.Get("X-Shopify-Access-Token")
		if f.expireToken && tok == "tok1" {
			w.WriteHeader(401)
			io.WriteString(w, `{"errors":"[API] Invalid API key or access token (unrecognized login or wrong password)"}`)
			return
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.queries = append(f.queries, body.Query)
		if c := queryCost(body.Query); c > 1000 {
			fmt.Fprintf(w, `{"errors":[{"message":"Query cost is %d, which exceeds the single query max cost limit (1000).","extensions":{"code":"MAX_COST_EXCEEDED"}}]}`, c)
			return
		}
		if strings.Contains(body.Query, "shop { name }") {
			io.WriteString(w, `{"data":{"shop":{"name":"Ma Boutique"}}}`)
			return
		}
		if f.denyOrders && strings.Contains(body.Query, "order") {
			io.WriteString(w, `{"errors":[{"message":"This app is not approved to access the Order object.","extensions":{"code":"ACCESS_DENIED"}}],"data":null}`)
			return
		}
		if f.removedField != "" && strings.Contains(body.Query, f.removedField) {
			io.WriteString(w, `{"errors":[{"message":"Field '`+f.removedField+`' doesn't exist on type 'Order'","extensions":{"code":"undefinedField","typeName":"Order","fieldName":"`+f.removedField+`"}}]}`)
			return
		}
		if !f.allowPII && (strings.Contains(body.Query, "customer {") || strings.Contains(body.Query, "billingAddress")) {
			io.WriteString(w, `{"errors":[{"message":"Access denied for customer field. Required access: protected customer data.","extensions":{"code":"ACCESS_DENIED"}}],"data":null}`)
			return
		}
		q, _ := body.Variables["q"].(string)
		id, one := body.Variables["id"].(string)
		var nodes []map[string]any
		for _, o := range f.orders {
			if one && o["id"] != id {
				continue
			}
			c, _ := time.Parse(time.RFC3339, o["createdAt"].(string))
			if m := sinceRe.FindStringSubmatch(q); m != nil {
				since, err := time.Parse(time.RFC3339, m[1])
				if err != nil {
					t.Errorf("bad since %q", m[1])
				}
				if c.Before(since) {
					continue
				}
			} else if strings.HasPrefix(q, "name:") {
				want := strings.TrimPrefix(strings.TrimPrefix(q, "name:"), "#")
				if strings.TrimPrefix(o["name"].(string), "#") != want {
					continue
				}
			}
			node := map[string]any{}
			for k, v := range o {
				if !f.allowPII && (k == "customer" || k == "billingAddress" || k == "email" || k == "phone") {
					continue
				}
				node[k] = v
			}
			nodes = append(nodes, node)
		}
		if strings.Contains(body.Query, "reverse: true") && len(nodes) > 0 {
			nodes = nodes[len(nodes)-1:]
		}
		if one {
			var o any
			if len(nodes) > 0 {
				o = nodes[0]
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"order": o}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"orders": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": nil}, "nodes": nodes}}})
	})
	return mux
}

func newTestApp(t *testing.T, f *fakeShop) (*App, string) {
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	wd, _ := os.Getwd()
	os.Chdir(dir) // print_other.go writes into ./sortie-test
	t.Cleanup(func() { os.Chdir(wd) })
	cfg := defaultConfig()
	cfg.Shop, cfg.ClientID, cfg.ClientSecret, cfg.Printer = "boutique-test.myshopify.com", "id", "secret", "Imprimante ticket (test)"
	a := &App{dir: dir, cfg: cfg, st: loadState(dir), in: bufio.NewReader(strings.NewReader(""))}
	a.shop = newShopify(cfg)
	a.shop.BaseURL = srv.URL
	return a, dir
}

func printedFiles(t *testing.T, dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "sortie-test", "*.escpos.bin"))
	var out []string
	for _, p := range m {
		out = append(out, strings.TrimSuffix(filepath.Base(p), ".escpos.bin"))
	}
	return out
}

func TestPollPrintsOnlyNewOrdersOnce(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-30*time.Minute), now.Add(-30*time.Minute)

	f.addOrder(1, "#1001", now.Add(-3*time.Hour), nil)    // before installation: never printed
	f.addOrder(2, "#1002", now.Add(-10*time.Minute), nil) // new
	f.addOrder(3, "#1003", now.Add(-9*time.Minute), map[string]any{"cancelledAt": now.Format(time.RFC3339)})
	f.addOrder(4, "#1004", now.Add(-8*time.Minute), map[string]any{"test": true})
	f.addOrder(5, "#1005", now.Add(-7*time.Minute), map[string]any{"sourceName": "pos"})

	a.poll(context.Background())
	got := strings.Join(printedFiles(t, dir), ",")
	if got != "Commande-1002,Commande-1004" {
		t.Fatalf("first poll printed %q", got)
	}
	// second poll: nothing new, nothing reprinted
	os.RemoveAll(filepath.Join(dir, "sortie-test"))
	a.poll(context.Background())
	if p := printedFiles(t, dir); len(p) != 0 {
		t.Fatalf("second poll reprinted %v", p)
	}
	// a new order arrives
	f.addOrder(6, "#1006", time.Now(), nil)
	a.poll(context.Background())
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-1006" {
		t.Fatalf("third poll printed %q", got)
	}
	// state survives a restart
	st := loadState(dir)
	for _, id := range []string{"gid://shopify/Order/2", "gid://shopify/Order/6", "gid://shopify/Order/3"} {
		if _, ok := st.Printed[id]; !ok {
			t.Errorf("%s missing from etat.json", id)
		}
	}
	if f.tokenCalls != 1 {
		t.Errorf("token requested %d times, want 1", f.tokenCalls)
	}
}

func TestCatchUpAfterPCWasOff(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start = now.Add(-60 * 24 * time.Hour)
	a.st.Checked = now.Add(-20 * 24 * time.Hour)           // PC switched off for 20 days
	f.addOrder(1, "#2001", now.Add(-18*24*time.Hour), nil) // older than the 14-day window: not printed, but announced
	f.addOrder(2, "#2002", now.Add(-10*24*time.Hour), nil)
	f.addOrder(3, "#2003", now.Add(-1*time.Hour), nil)
	a.poll(context.Background())
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-2002,Commande-2003" {
		t.Fatalf("catch-up printed %q", got)
	}
	if j := readJournal(dir); !strings.Contains(j, "Programme arrêté longtemps") {
		t.Fatalf("skipped orders must be announced, journal:\n%s", j)
	}
}

func TestFallsBackWithoutCustomerData(t *testing.T) {
	f := &fakeShop{allowPII: false}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(7, "#3001", now.Add(-time.Minute), nil)
	a.poll(context.Background())
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-3001" {
		t.Fatalf("printed %q", got)
	}
	if !a.shop.CustomerDataLimited() {
		t.Fatal("expected limited customer data")
	}
	if a.lastErr != "" {
		t.Fatalf("unexpected error %q", a.lastErr)
	}
}

func TestTokenRefreshAndReprint(t *testing.T) {
	f := &fakeShop{allowPII: true, expireToken: true}
	a, dir := newTestApp(t, f)
	f.addOrder(8, "#4001", time.Now().Add(-48*time.Hour), nil)
	a.command(context.Background(), "4001")
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-4001" {
		t.Fatalf("reprint printed %q", got)
	}
	if f.tokenCalls != 2 {
		t.Errorf("expected a token refresh after 401, got %d token calls", f.tokenCalls)
	}
	a.command(context.Background(), "9999") // unknown: must not crash or print
}

func TestBadSecret(t *testing.T) {
	f := &fakeShop{}
	a, _ := newTestApp(t, f)
	a.shop.ClientSecret = "wrong"
	_, err := a.shop.ShopName(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Client secret incorrect") {
		t.Fatalf("got %v", err)
	}
}

// The ESC/POS bytes must decode back to exactly the ticket image.
func TestEscposRoundTrip(t *testing.T) {
	img := renderTicket(sampleOrder(), ticketOptions{Width: 576, ShopName: "Ma Boutique"})
	data := escposRaster(img, true)
	if string(data[:2]) != "\x1b\x40" || string(data[len(data)-4:]) != "\x1d\x56\x42\x00" {
		t.Fatal("bad header/footer")
	}
	if strings.Contains(string(data), "\x1b\x70") {
		t.Fatal("must never contain the cash drawer command")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewGray(image.Rect(0, 0, w, h))
	p := 2
	y := 0
	for p < len(data)-4 {
		if data[p] != 0x1D || data[p+1] != 0x76 || data[p+2] != 0x30 {
			t.Fatalf("unexpected byte at %d", p)
		}
		bpr := int(data[p+4]) | int(data[p+5])<<8
		rows := int(data[p+6]) | int(data[p+7])<<8
		p += 8
		for r := 0; r < rows; r++ {
			for x := 0; x < w; x++ {
				if data[p+x/8]&(0x80>>(x%8)) != 0 {
					out.Pix[y*out.Stride+x] = 0
				} else {
					out.Pix[y*out.Stride+x] = 255
				}
			}
			p += bpr
			y++
		}
	}
	if y != h {
		t.Fatalf("decoded %d rows, want %d", y, h)
	}
	for i := range img.Pix {
		if img.Pix[i] != out.Pix[i] {
			t.Fatalf("pixel %d differs", i)
		}
	}
}

func TestFormatting(t *testing.T) {
	cases := map[string]string{
		formatPhone("+33612345678"):                                                 "06 12 34 56 78",
		formatPhone("06.12.34.56.78"):                                               "06 12 34 56 78",
		formatPhone("+41 79 123 45 67"):                                             "+41 79 123 45 67",
		parseMoney("62.7", "EUR").String():                                          "62,70 €",
		parseMoney("1234.5", "EUR").String():                                        "1 234,50 €",
		Money{Cents: -330, Currency: "EUR"}.String():                                "−3,30 €",
		normalizeShop("https://admin.shopify.com/store/boutique-mtg/orders"):        "boutique-mtg.myshopify.com",
		normalizeShop("https://admin.shopify.com/store/boutique-mtg?ui_locales=fr"): "boutique-mtg.myshopify.com",
		normalizeShop("Boutique-MTG"):                                               "boutique-mtg.myshopify.com",
		normalizeShop("https://boutique.myshopify.com/admin"):                       "boutique.myshopify.com",
		prettyValue("2026-12-24"):                                                   "Jeudi 24 décembre",
		prettyValue("24/12/2026"):                                                   "Jeudi 24 décembre",
		prettyValue("pickup"):                                                       "Retrait en magasin",
		prettyKey("Pickup-Date"):                                                    "Date de retrait",
		clean("Merci 😊🎄 !"):                                                         "Merci !",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

// Narrow 58 mm printers and odd data must not crash the layout.
func TestRenderEdgeCases(t *testing.T) {
	for _, w := range []int{384, 512, 576, 640} {
		for _, o := range sampleOrders() {
			img := renderTicket(o, ticketOptions{Width: w, ShopName: "Ma Boutique"})
			if img.Bounds().Dx() != w || img.Bounds().Dy() < 500 {
				t.Fatalf("bad size %v", img.Bounds())
			}
		}
	}
	empty := &Order{Name: "#1", CreatedAt: time.Now(), ID: "gid://shopify/Order/1"}
	renderTicket(empty, ticketOptions{Width: 576})
	long := sampleOrder()
	long.Note = strings.Repeat("Très long message sans espaces_", 40)
	long.Name = "#CM-2026-000123456"
	for i := 0; i < 30; i++ {
		long.Items = append(long.Items, long.Items[0])
	}
	renderTicket(long, ticketOptions{Width: 576, ShopName: strings.Repeat("Boutique ", 8)})
}

func TestSurvivesRemovedOptionalField(t *testing.T) {
	f := &fakeShop{allowPII: true, removedField: "customer {"}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(9, "#5001", now.Add(-time.Minute), map[string]any{"lineItems": map[string]any{"nodes": []map[string]any{
		{"title": "Tartelette maison", "variantTitle": "Myrtille", "quantity": 4, "currentQuantity": 3, "sku": "", "customAttributes": []any{}, "originalUnitPriceSet": money("3.5")},
		{"title": "Retiré", "variantTitle": nil, "quantity": 1, "currentQuantity": 0, "sku": "", "customAttributes": []any{}, "originalUnitPriceSet": money("1.0")},
	}}})
	a.poll(context.Background())
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-5001" {
		t.Fatalf("printed %q (lastErr %q)", got, a.lastErr)
	}
	if a.shop.CustomerDataLimited() {
		t.Fatal("dropping only the customer object must keep name/phone from the addresses")
	}
	o, err := a.shop.OrderByName(context.Background(), "5001")
	if err != nil || len(o.Items) != 1 || o.Items[0].Qty != 3 || o.CustomerName != "Marie Dupont" {
		t.Fatalf("unexpected order %+v %v", o, err)
	}
}

func TestSetupWizard(t *testing.T) {
	f := &fakeShop{allowPII: true}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	t.Setenv("COMMANDESWEB_API_URL", srv.URL)
	dir := t.TempDir()
	wd, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(wd)
	f.addOrder(1, "#900", time.Now().Add(-time.Hour), nil)

	// shop, wrong secret (must ask again), then right answers, printer 1, test OK, no shortcuts, print last order
	input := "boutique-test\nid\nwrong\n\n\nsecret\n1\no\nn\no\n"
	a := &App{dir: dir, cfg: defaultConfig(), in: bufio.NewReader(strings.NewReader(input))}
	a.setup(false)
	cfg, err := loadConfig(dir)
	if err != nil || !cfg.complete() || cfg.Shop != "boutique-test.myshopify.com" || cfg.ClientSecret != "secret" ||
		cfg.Printer != "Imprimante ticket (test)" || cfg.Mode != "escpos" {
		t.Fatalf("bad config %+v (%v)", cfg, err)
	}
	if a.st.Start.IsZero() || loadState(dir).Start.IsZero() {
		t.Fatal("start time not saved")
	}
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-1052,Commande-900" {
		t.Fatalf("setup printed %q", got)
	}
	// "reprint" knows the order printed during the setup, and it does not print by itself again
	clearPrints(dir)
	a.command(context.Background(), "reprint")
	wantPrinted(t, dir, "Commande-900")
	clearPrints(dir)
	a.st.Start = a.st.Start.Add(-2 * time.Hour)
	a.poll(context.Background())
	wantPrinted(t, dir, "")
}

func TestRunLoopAndCommands(t *testing.T) {
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	a.cfg.Interval = 10
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(1, "#900", now.Add(-2*time.Hour), nil) // before start
	f.addOrder(2, "#901", now.Add(-time.Minute), nil)
	a.in = bufio.NewReader(strings.NewReader("test\n#900\nn'importe quoi\naide\n"))
	go a.run()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(printedFiles(t, dir)) >= 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	got := strings.Join(printedFiles(t, dir), ",")
	if got != "Commande-1052,Commande-900,Commande-901" {
		t.Fatalf("run loop printed %q", got)
	}
	journal, _ := os.ReadFile(filepath.Join(dir, "journal.txt"))
	for _, want := range []string{"Commande #901 imprimée", "Ticket d'essai imprimé", "Commande #900 réimprimée"} {
		if !strings.Contains(string(journal), want) {
			t.Errorf("journal misses %q:\n%s", want, journal)
		}
	}
}

// queryCost follows Shopify's documented rule: 1 point per object, and a list costs 2 points
// plus its content times the number of elements asked for.
func queryCost(q string) int {
	tokens := regexp.MustCompile(`\$?\w+|[{}()]`).FindAllString(q, -1)
	pos := 0
	var set func() int
	set = func() int { // after "{"
		total := 0
		for pos < len(tokens) && tokens[pos] != "}" {
			pos++ // field name
			first := 0
			if pos < len(tokens) && tokens[pos] == "(" {
				for ; tokens[pos] != ")"; pos++ {
					if tokens[pos] == "first" {
						fmt.Sscan(tokens[pos+1], &first)
					}
				}
				pos++
			}
			if pos < len(tokens) && tokens[pos] == "{" {
				pos++
				if inside := set(); first > 0 {
					total += 2 + first*inside
				} else {
					total += 1 + inside
				}
			}
		}
		pos++
		return total
	}
	for tokens[pos] != "{" { // skip "query Name($q: String!)"
		pos++
	}
	pos++
	return set()
}

func TestQueriesFitShopifyLimit(t *testing.T) {
	old := "query Orders($q: String!, $after: String) { orders(first: 25, after: $after) { pageInfo { hasNextPage } nodes { " + orderTiers[0] + " } } }"
	if c := queryCost(old); c < 1000 {
		t.Fatalf("the first version's query should be over the limit, got %d", c)
	} else {
		t.Logf("first version: %d points", c)
	}
	f := &fakeShop{allowPII: true}
	a, dir := newTestApp(t, f)
	now := time.Now()
	a.st.Start, a.st.Checked = now.Add(-time.Hour), now.Add(-time.Hour)
	f.addOrder(1, "#1", now.Add(-time.Minute), nil)
	a.poll(context.Background())
	a.command(context.Background(), "1")
	a.shop.LatestOrder(context.Background())
	if got := strings.Join(printedFiles(t, dir), ","); got != "Commande-1" || a.lastErr != "" {
		t.Fatalf("printed %q, error %q", got, a.lastErr)
	}
	for _, q := range f.queries {
		c := queryCost(q)
		t.Logf("%4d points: %.50s", c, strings.Join(strings.Fields(q), " "))
		if c > 600 {
			t.Errorf("too close to the limit: %d", c)
		}
	}
}
