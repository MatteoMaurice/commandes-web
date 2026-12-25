package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Shopify talks to the Shopify Admin GraphQL API (read-only: it only reads orders).
type Shopify struct {
	Domain       string // xxx.myshopify.com
	APIVersion   string
	StaticToken  string // legacy custom app token (shpat_...), optional
	ClientID     string // Dev Dashboard app (client credentials grant)
	ClientSecret string
	BaseURL      string // tests only; default https://<Domain>

	http *http.Client

	mu       sync.Mutex
	token    string
	tokenExp time.Time
	tier     int           // 0 = everything, higher = fewer customer fields (access refused)
	tierAt   time.Time     // when the tier was last lowered
	skew     time.Duration // Shopify clock - local clock
}

var (
	errAccessDenied = errors.New("accès refusé par Shopify")
	errThrottled    = errors.New("Shopify demande de ralentir")
)

func newShopify(cfg *Config) *Shopify {
	return &Shopify{
		Domain:       cfg.Shop,
		APIVersion:   cfg.APIVersion,
		StaticToken:  cfg.Token,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		http:         &http.Client{Timeout: 40 * time.Second},
		BaseURL:      os.Getenv("COMMANDESWEB_API_URL"), // only for automated tests
	}
}

func (s *Shopify) base() string {
	if s.BaseURL != "" {
		return s.BaseURL
	}
	return "https://" + s.Domain
}

// Now is the current time according to Shopify's clock (in case the shop PC clock is off).
func (s *Shopify) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Add(s.skew)
}

func (s *Shopify) noteServerTime(h http.Header) {
	if d, err := http.ParseTime(h.Get("Date")); err == nil {
		sk := time.Until(d)
		if sk > -5*time.Second && sk < 5*time.Second {
			sk = 0
		}
		s.mu.Lock()
		s.skew = sk
		s.mu.Unlock()
	}
}

// StoreHandle is the store name used in admin.shopify.com URLs.
func (s *Shopify) StoreHandle() string {
	return strings.TrimSuffix(s.Domain, ".myshopify.com")
}

func (s *Shopify) accessToken(ctx context.Context, force bool) (string, error) {
	if s.StaticToken != "" {
		return s.StaticToken, nil
	}
	s.mu.Lock()
	if !force && s.token != "" && time.Until(s.tokenExp) > 15*time.Minute {
		tok := s.token
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()

	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {s.ClientID},
		"client_secret": {s.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.base()+"/admin/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("connexion impossible à %s : %w", s.Domain, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	s.noteServerTime(resp.Header)
	if resp.StatusCode != 200 {
		msg := strings.TrimSpace(string(body))
		switch {
		case strings.Contains(msg, "shop_not_permitted"):
			return "", fmt.Errorf("Shopify refuse : l'application et la boutique doivent appartenir à la même organisation Shopify (créez l'application depuis l'administration de CETTE boutique). Détail : %s", short(msg))
		case strings.Contains(msg, "invalid_client"), resp.StatusCode == 401:
			return "", fmt.Errorf("Client ID ou Client secret incorrect, ou application pas encore installée sur la boutique. Détail : %s", short(msg))
		case resp.StatusCode == 404:
			return "", fmt.Errorf("boutique introuvable : vérifiez l'adresse « %s »", s.Domain)
		}
		return "", fmt.Errorf("Shopify a refusé la connexion (HTTP %d) : %s", resp.StatusCode, short(msg))
	}
	var tr struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tr); err != nil || tr.AccessToken == "" {
		return "", fmt.Errorf("réponse inattendue de Shopify : %s", short(string(body)))
	}
	if tr.ExpiresIn <= 0 {
		tr.ExpiresIn = 86399
	}
	s.mu.Lock()
	s.token = tr.AccessToken
	s.tokenExp = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	s.mu.Unlock()
	return tr.AccessToken, nil
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

type gqlError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// graphql runs one query. It refreshes an expired token once.
func (s *Shopify) graphql(ctx context.Context, query string, vars map[string]any, out any) error {
	payload, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := s.accessToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/admin/api/%s/graphql.json", s.base(), s.APIVersion), bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Shopify-Access-Token", tok)
		resp, err := s.http.Do(req)
		if err != nil {
			return fmt.Errorf("connexion impossible à Shopify : %w", err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		s.noteServerTime(resp.Header)

		switch {
		case resp.StatusCode == 401 && attempt == 0 && s.StaticToken == "":
			continue // token expired: get a new one
		case resp.StatusCode == 401:
			return fmt.Errorf("Shopify refuse l'accès (jeton invalide) : %s", short(string(body)))
		case resp.StatusCode == 403:
			return fmt.Errorf("%w : %s", errAccessDenied, short(string(body)))
		case resp.StatusCode == 429:
			return errThrottled
		case resp.StatusCode >= 500:
			return fmt.Errorf("Shopify ne répond pas correctement (HTTP %d), nouvel essai plus tard", resp.StatusCode)
		case resp.StatusCode != 200:
			return fmt.Errorf("erreur Shopify HTTP %d : %s", resp.StatusCode, short(string(body)))
		}

		var r struct {
			Data   json.RawMessage `json:"data"`
			Errors json.RawMessage `json:"errors"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return fmt.Errorf("réponse illisible de Shopify : %s", short(string(body)))
		}
		if len(r.Errors) > 0 && string(r.Errors) != "null" {
			var errs []gqlError
			if json.Unmarshal(r.Errors, &errs) != nil {
				return fmt.Errorf("erreur Shopify : %s", short(string(r.Errors)))
			}
			var msgs []string
			for _, e := range errs {
				m := strings.ToLower(e.Message)
				switch {
				case e.Extensions.Code == "THROTTLED":
					return errThrottled
				case e.Extensions.Code == "ACCESS_DENIED", strings.Contains(m, "access denied"),
					strings.Contains(m, "not approved"), strings.Contains(m, "protected customer data"),
					strings.Contains(m, "access scope"):
					return fmt.Errorf("%w : %s", errAccessDenied, e.Message)
				case e.Extensions.Code == "undefinedField", strings.Contains(m, "doesn't exist on type"):
					// a field removed in a newer API version: retry with fewer fields
					return fmt.Errorf("%w : %s", errAccessDenied, e.Message)
				}
				msgs = append(msgs, e.Message)
			}
			return fmt.Errorf("erreur Shopify : %s", short(strings.Join(msgs, " / ")))
		}
		if out != nil {
			if err := json.Unmarshal(r.Data, out); err != nil {
				return fmt.Errorf("réponse inattendue de Shopify : %v", err)
			}
		}
		return nil
	}
	return errors.New("connexion à Shopify impossible")
}

// ShopName checks the connection and returns the shop's name.
func (s *Shopify) ShopName(ctx context.Context) (string, error) {
	var out struct {
		Shop struct {
			Name string `json:"name"`
		} `json:"shop"`
	}
	if err := s.graphql(ctx, `{ shop { name } }`, nil, &out); err != nil {
		return "", err
	}
	return out.Shop.Name, nil
}

// ---------- orders ----------

const orderBaseFields = `
id name createdAt cancelledAt test displayFinancialStatus sourceName
subtotalPriceSet { shopMoney { amount currencyCode } }
totalDiscountsSet { shopMoney { amount currencyCode } }
totalShippingPriceSet { shopMoney { amount currencyCode } }
totalPriceSet { shopMoney { amount currencyCode } }
totalOutstandingSet { shopMoney { amount currencyCode } }
discountCodes
lineItems(first: 100) { nodes {
  title variantTitle quantity currentQuantity sku
  customAttributes { key value }
  originalUnitPriceSet { shopMoney { amount currencyCode } }
} }`

// Customer fields are "protected customer data" for Shopify: if the app was not
// granted access, we ask again with fewer fields so the ticket still prints.
var orderTiers = []string{
	orderBaseFields + ` note customAttributes { key value } email phone billingAddress { name phone } customer { displayName }`,
	orderBaseFields + ` note customAttributes { key value } email phone billingAddress { name phone }`,
	orderBaseFields + ` note customAttributes { key value }`,
	orderBaseFields,
}

type gqlMoney struct {
	ShopMoney struct {
		Amount       string `json:"amount"`
		CurrencyCode string `json:"currencyCode"`
	} `json:"shopMoney"`
}

func (m gqlMoney) money() Money { return parseMoney(m.ShopMoney.Amount, m.ShopMoney.CurrencyCode) }

type gqlAttr struct {
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

func attrs(in []gqlAttr) []Attr {
	var out []Attr
	for _, a := range in {
		v := ""
		if a.Value != nil {
			v = *a.Value
		}
		out = append(out, Attr{Key: a.Key, Value: v})
	}
	return out
}

type gqlAddress struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

type gqlOrder struct {
	ID                     string      `json:"id"`
	Name                   string      `json:"name"`
	CreatedAt              time.Time   `json:"createdAt"`
	CancelledAt            *time.Time  `json:"cancelledAt"`
	Test                   bool        `json:"test"`
	DisplayFinancialStatus string      `json:"displayFinancialStatus"`
	SourceName             string      `json:"sourceName"`
	Note                   string      `json:"note"`
	CustomAttributes       []gqlAttr   `json:"customAttributes"`
	Email                  string      `json:"email"`
	Phone                  string      `json:"phone"`
	BillingAddress         *gqlAddress `json:"billingAddress"`
	Customer               *struct {
		DisplayName string `json:"displayName"`
	} `json:"customer"`
	SubtotalPriceSet      gqlMoney `json:"subtotalPriceSet"`
	TotalDiscountsSet     gqlMoney `json:"totalDiscountsSet"`
	TotalShippingPriceSet gqlMoney `json:"totalShippingPriceSet"`
	TotalPriceSet         gqlMoney `json:"totalPriceSet"`
	TotalOutstandingSet   gqlMoney `json:"totalOutstandingSet"`
	DiscountCodes         []string `json:"discountCodes"`
	LineItems             struct {
		Nodes []struct {
			Title                string    `json:"title"`
			VariantTitle         string    `json:"variantTitle"`
			Quantity             int       `json:"quantity"`
			CurrentQuantity      *int      `json:"currentQuantity"`
			SKU                  string    `json:"sku"`
			CustomAttributes     []gqlAttr `json:"customAttributes"`
			OriginalUnitPriceSet gqlMoney  `json:"originalUnitPriceSet"`
		} `json:"nodes"`
	} `json:"lineItems"`
}

func (g *gqlOrder) toOrder(tier int) *Order {
	o := &Order{
		ID:            g.ID,
		Name:          g.Name,
		CreatedAt:     g.CreatedAt,
		Cancelled:     g.CancelledAt != nil,
		Test:          g.Test,
		Financial:     g.DisplayFinancialStatus,
		Source:        g.SourceName,
		Note:          g.Note,
		Attrs:         attrs(g.CustomAttributes),
		Email:         g.Email,
		Phone:         g.Phone,
		Discounts:     g.TotalDiscountsSet.money(),
		DiscountCodes: g.DiscountCodes,
		Shipping:      g.TotalShippingPriceSet.money(),
		Total:         g.TotalPriceSet.money(),
		Outstanding:   g.TotalOutstandingSet.money(),
		NoPII:         tier >= 2,
	}
	switch {
	case g.Customer != nil && strings.TrimSpace(g.Customer.DisplayName) != "":
		o.CustomerName = g.Customer.DisplayName
	case g.BillingAddress != nil:
		o.CustomerName = g.BillingAddress.Name
	}
	if o.Phone == "" && g.BillingAddress != nil {
		o.Phone = g.BillingAddress.Phone
	}
	var sub int64
	cur := o.Total.Currency
	for _, n := range g.LineItems.Nodes {
		qty := n.Quantity
		if n.CurrentQuantity != nil {
			qty = *n.CurrentQuantity // excludes units removed or refunded
		}
		if qty <= 0 {
			continue
		}
		li := LineItem{
			Title:     n.Title,
			Variant:   n.VariantTitle,
			SKU:       n.SKU,
			Qty:       qty,
			UnitPrice: n.OriginalUnitPriceSet.money(),
			Props:     attrs(n.CustomAttributes),
		}
		sub += li.Total().Cents
		o.Items = append(o.Items, li)
	}
	o.Subtotal = Money{Cents: sub, Currency: cur}
	return o
}

// currentTier says which order fields to ask for. After a refusal we ask for less,
// then try everything again every hour: access may have been granted since.
func (s *Shopify) currentTier() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tier > 0 && time.Since(s.tierAt) > time.Hour {
		s.tier = 0
	}
	return s.tier
}

// refused notes that Shopify refused this tier. It returns nil if asking for less
// is worth a try, or the error to show if even the smallest request is refused.
func (s *Shopify) refused(tier int, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tier < len(orderTiers)-1 {
		s.tier, s.tierAt = tier+1, time.Now()
		return nil
	}
	s.tier = 0 // once it is fixed in Shopify, start again with everything
	return fmt.Errorf("Shopify refuse la lecture des commandes. Dans le Dev Dashboard, ouvrez l'application et vérifiez : "+
		"1) Settings > Access requests > Protected customer data access est activé ; "+
		"2) la permission read_orders ; 3) l'application est installée sur la boutique. (%w)", err)
}

// Shopify refuses queries above a certain size ("cost", 1000 points), counted from what
// could come back, not from what does. So orders are first listed without details, then
// read one by one.

type orderRef struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// listOrders finds orders, oldest first, without their details.
func (s *Shopify) listOrders(ctx context.Context, search string, maxPages int) ([]orderRef, error) {
	const q = `query List($q: String!, $after: String) {
  orders(first: 50, after: $after, sortKey: CREATED_AT, query: $q) {
    pageInfo { hasNextPage endCursor }
    nodes { id name createdAt }
  }
}`
	var all []orderRef
	var after any
	for page := 0; page < maxPages; page++ {
		var out struct {
			Orders struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []orderRef `json:"nodes"`
			} `json:"orders"`
		}
		if err := s.graphql(ctx, q, map[string]any{"q": search, "after": after}, &out); err != nil {
			if errors.Is(err, errAccessDenied) {
				err = s.refused(len(orderTiers)-1, err)
			}
			return nil, err
		}
		all = append(all, out.Orders.Nodes...)
		if !out.Orders.PageInfo.HasNextPage {
			break
		}
		after = out.Orders.PageInfo.EndCursor
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt.Before(all[j].CreatedAt) })
	return all, nil
}

// Order reads one order with everything that goes on the ticket (nil if it no longer exists).
func (s *Shopify) Order(ctx context.Context, id string) (*Order, error) {
	for {
		tier := s.currentTier()
		var out struct {
			Order *gqlOrder `json:"order"`
		}
		err := s.graphql(ctx, `query One($id: ID!) { order(id: $id) { `+orderTiers[tier]+` } }`, map[string]any{"id": id}, &out)
		if errors.Is(err, errAccessDenied) {
			if err = s.refused(tier, err); err == nil {
				continue
			}
		}
		if err != nil || out.Order == nil {
			return nil, err
		}
		return out.Order.toOrder(tier), nil
	}
}

// CustomerDataLimited reports whether Shopify refused the customer's name/phone.
func (s *Shopify) CustomerDataLimited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tier >= 2
}

// OrdersSince lists the orders created at or after t, oldest first.
func (s *Shopify) OrdersSince(ctx context.Context, t time.Time) ([]orderRef, error) {
	return s.listOrders(ctx, fmt.Sprintf("created_at:>='%s'", t.UTC().Format(time.RFC3339)), 20)
}

// OrderByName finds an order by its number, e.g. "1052" or "#1052".
func (s *Shopify) OrderByName(ctx context.Context, name string) (*Order, error) {
	num := strings.TrimPrefix(strings.TrimSpace(name), "#")
	for _, q := range []string{"name:#" + num, "name:" + num, num} {
		refs, err := s.listOrders(ctx, q, 1)
		if err != nil {
			return nil, err
		}
		for _, r := range refs {
			if strings.EqualFold(strings.TrimPrefix(r.Name, "#"), num) {
				return s.Order(ctx, r.ID)
			}
		}
	}
	return nil, nil
}

// LatestOrder returns the most recent order (used during the setup).
func (s *Shopify) LatestOrder(ctx context.Context) (*Order, error) {
	var out struct {
		Orders struct {
			Nodes []orderRef `json:"nodes"`
		} `json:"orders"`
	}
	err := s.graphql(ctx, `{ orders(first: 1, sortKey: CREATED_AT, reverse: true) { nodes { id } } }`, nil, &out)
	if errors.Is(err, errAccessDenied) {
		err = s.refused(len(orderTiers)-1, err)
	}
	if err != nil || len(out.Orders.Nodes) == 0 {
		return nil, err
	}
	return s.Order(ctx, out.Orders.Nodes[0].ID)
}

// recentItems reads only the products and pickup day of recent orders, a few orders at a time.
func (s *Shopify) recentItems(ctx context.Context, since time.Time) ([]*Order, error) {
	const q = `query Items($q: String!, $after: String) {
  orders(first: 5, after: $after, sortKey: CREATED_AT, query: $q) {
    pageInfo { hasNextPage endCursor }
    nodes { id name customAttributes { key value }
      lineItems(first: 50) { nodes { title variantTitle quantity currentQuantity
        originalUnitPriceSet { shopMoney { amount currencyCode } } } } }
  }
}`
	var all []*Order
	var after any
	for wait := 0; ; {
		var out struct {
			Orders struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []gqlOrder `json:"nodes"`
			} `json:"orders"`
		}
		search := fmt.Sprintf("created_at:>='%s'", since.UTC().Format(time.RFC3339))
		err := s.graphql(ctx, q, map[string]any{"q": search, "after": after}, &out)
		if errors.Is(err, errThrottled) && wait < 20 {
			wait++
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(3 * time.Second):
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		for i := range out.Orders.Nodes {
			all = append(all, out.Orders.Nodes[i].toOrder(0))
		}
		if !out.Orders.PageInfo.HasNextPage {
			return all, nil
		}
		after = out.Orders.PageInfo.EndCursor
	}
}
