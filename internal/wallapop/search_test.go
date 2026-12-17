package wallapop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// currentPage is the sectioned response shape, with a next_page cursor.
const currentPage = `{
  "data": {"section": {"payload": {"order": "newest", "items": [
    {"id": "abc123", "title": "iPhone 12", "description": "Como nuevo\r\n\r\n\r\nBatería 90%",
     "web_slug": "iphone-12-1052839123", "category_id": 24200,
     "price": {"amount": 150.0, "currency": "EUR"},
     "images": [{"urls": {"small": "https://cdn/s1.jpg", "medium": "https://cdn/m1.jpg", "big": "https://cdn/b1.jpg"}},
                {"urls": {"small": "https://cdn/s2.jpg"}}],
     "location": {"city": "Madrid", "region": "Comunidad de Madrid", "postal_code": "28001", "country_code": "ES"},
     "reserved": {"flag": false}, "created_at": 1765000000000},
    {"id": "def456", "title": "iPhone 11", "web_slug": "iphone-11-99",
     "price": {"amount": 99.99, "currency": "EUR"}, "images": []}
  ]}}},
  "meta": {"next_page": "CURSOR-2"}
}`

// legacyPage is the older flat shape: bare-number price, flat image sizes.
const legacyPage = `{
  "search_objects": [
    {"id": "def456", "title": "dup from page 1", "price": 99.99, "currency": "EUR"},
    {"id": "ghi789", "title": "Galaxy", "web_slug": "galaxy-1", "price": 120, "currency": "EUR",
     "images": [{"original": "https://cdn/o.jpg", "medium": "https://cdn/m.jpg", "original_width": 800, "original_height": 600}],
     "location": {"city": "Valencia", "region2": "Valencia"}}
  ]
}`

func TestSearchPaginatesAndDecodesBothShapes(t *testing.T) {
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		if r.Header.Get("X-DeviceOS") != "0" {
			t.Errorf("missing X-DeviceOS header")
		}
		if r.URL.Query().Get("next_page") == "CURSOR-2" {
			w.Write([]byte(legacyPage))
			return
		}
		w.Write([]byte(currentPage))
	}))
	defer srv.Close()

	c := fastClient()
	c.searchURL = srv.URL
	c.opts.DistanceKM = 50
	min, max, cat := 100, 200, 24200
	items, err := c.Search(context.Background(), SearchParams{Query: "iphone", MinPrice: &min, MaxPrice: &max, CategoryID: &cat}, 5)
	if err != nil {
		t.Fatal(err)
	}

	// Page 1 carries every filter plus the configured location.
	q := queries[0]
	for k, want := range map[string]string{
		"keywords": "iphone", "min_sale_price": "100", "max_sale_price": "200", "category_id": "24200",
		"order_by": "newest", "latitude": "40.4168", "longitude": "-3.7038", "distance": "50000",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("page 1 %s = %q, want %q", k, got, want)
		}
	}
	// Page 2 is the cursor alone.
	if len(queries) != 2 || len(queries[1]) != 1 || queries[1].Get("next_page") != "CURSOR-2" {
		t.Fatalf("page 2 query = %v", queries[1:])
	}

	if len(items) != 3 {
		t.Fatalf("got %d items, want 3 (deduped): %+v", len(items), items)
	}
	a, b, g := items[0], items[1], items[2]

	if a.URL != "https://es.wallapop.com/item/iphone-12-1052839123" {
		t.Errorf("url = %q", a.URL)
	}
	if c, ok := a.PriceCents(); !ok || c != 15000 || a.PriceLabel() != "150 €" {
		t.Errorf("price a = %d %v %q", c, ok, a.PriceLabel())
	}
	if b.PriceLabel() != "99,99 €" {
		t.Errorf("price b = %q", b.PriceLabel())
	}
	if p := a.Photos(); len(p) != 2 || p[0] != "https://cdn/b1.jpg" || p[1] != "https://cdn/s2.jpg" {
		t.Errorf("photos a = %v", p)
	}
	if a.LocationLabel() != "Madrid, Comunidad de Madrid" {
		t.Errorf("location a = %q", a.LocationLabel())
	}
	if a.CleanDescription() != "Como nuevo\n\nBatería 90%" {
		t.Errorf("description = %q", a.CleanDescription())
	}
	if len(b.Photos()) != 0 {
		t.Errorf("b should have no photos")
	}

	// Legacy shape.
	if c, ok := g.PriceCents(); !ok || c != 12000 {
		t.Errorf("legacy price = %d %v", c, ok)
	}
	if p := g.Photos(); len(p) != 1 || p[0] != "https://cdn/o.jpg" {
		t.Errorf("legacy photos = %v", p)
	}
	if g.LocationLabel() != "Valencia" {
		t.Errorf("legacy location = %q", g.LocationLabel())
	}
}

func TestSearchStopsAtMaxPages(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(strings.Replace(currentPage, `"abc123"`, `"p`+r.URL.Query().Get("next_page")+`"`, 1)))
	}))
	defer srv.Close()
	c := fastClient()
	c.searchURL = srv.URL
	if _, err := c.Search(context.Background(), SearchParams{Query: "x"}, 1); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
}

func TestPriceDecoding(t *testing.T) {
	for in, want := range map[string]int{
		`{"price": {"amount": 10.5, "currency": "EUR"}}`: 1050,
		`{"price": 7}`:      700,
		`{"price": "3.20"}`: 320,
	} {
		var it Item
		if err := jsonUnmarshal(in, &it); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if c, ok := it.PriceCents(); !ok || c != want {
			t.Errorf("%s: cents = %d %v, want %d", in, c, ok, want)
		}
	}
	var none Item
	if err := jsonUnmarshal(`{"price": null}`, &none); err != nil {
		t.Fatal(err)
	}
	if _, ok := none.PriceCents(); ok || none.PriceLabel() != "" {
		t.Error("null price should be unset")
	}
}

func TestFormatPrice(t *testing.T) {
	for cents, want := range map[int]string{0: "0 €", 15000: "150 €", 9999: "99,99 €", 1005: "10,05 €"} {
		if got := FormatPrice(cents, "EUR"); got != want {
			t.Errorf("FormatPrice(%d) = %q, want %q", cents, got, want)
		}
	}
	if got := FormatPrice(500, "CHF"); got != "5 CHF" {
		t.Errorf("CHF = %q", got)
	}
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
