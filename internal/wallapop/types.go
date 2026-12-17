// Package wallapop is a small client for Wallapop's public search API.
package wallapop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// SearchParams describes a single Wallapop search: a free-text query plus
// optional price bounds (whole euros) and a category filter. Nil pointers mean
// "no filter". Location is not part of a search: it is daemon-wide config held
// by the Client.
type SearchParams struct {
	Query      string
	MinPrice   *int
	MaxPrice   *int
	CategoryID *int
}

// Item is the subset of a Wallapop listing we care about.
//
// Wallapop has served two shapes of the v3 search payload over time (a flat
// legacy one and the current sectioned one), so the decoding is deliberately
// tolerant: price may be a bare number or an {amount, currency} object, and
// images may carry a "urls" map or flat size fields.
type Item struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	WebSlug     string   `json:"web_slug"`
	CategoryID  int      `json:"category_id"`
	Price       Price    `json:"price"`
	Currency    string   `json:"currency"` // legacy shape only; see Price
	Images      []Image  `json:"images"`
	Location    Location `json:"location"`
	Reserved    struct {
		Flag bool `json:"flag"`
	} `json:"reserved"`
	CreatedAt  int64 `json:"created_at"`  // ms since epoch
	ModifiedAt int64 `json:"modified_at"` // ms since epoch

	// URL is filled in by the Client from its site and WebSlug; it is not part
	// of the API payload.
	URL string `json:"-"`
}

// Location is where the item is offered.
type Location struct {
	City       string `json:"city"`
	Region     string `json:"region"`
	Region2    string `json:"region2"`
	PostalCode string `json:"postal_code"`
	Country    string `json:"country_code"`
}

// Price is the asking price. Amount is nil when the item has no price.
type Price struct {
	Amount   *float64
	Currency string
}

// UnmarshalJSON accepts both {"amount": 150.0, "currency": "EUR"} and a bare
// number (legacy shape, with currency as a sibling field on the item).
func (p *Price) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*p = Price{}
		return nil
	}
	if b[0] == '{' {
		var obj struct {
			Amount   *json.Number `json:"amount"`
			Currency string       `json:"currency"`
		}
		if err := json.Unmarshal(b, &obj); err != nil {
			return err
		}
		*p = Price{Currency: obj.Currency}
		if obj.Amount != nil {
			f, err := obj.Amount.Float64()
			if err != nil {
				return fmt.Errorf("price amount: %w", err)
			}
			p.Amount = &f
		}
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		// Some payloads quote the number.
		var s string
		if err2 := json.Unmarshal(b, &s); err2 != nil {
			return fmt.Errorf("price: %w", err)
		}
		n = json.Number(s)
	}
	f, err := n.Float64()
	if err != nil {
		return fmt.Errorf("price: %w", err)
	}
	*p = Price{Amount: &f}
	return nil
}

// Image is one listing photo. The current API nests sizes under "urls"; the
// legacy one has flat fields. Width/Height are the native size when given.
type Image struct {
	URLs struct {
		Small  string `json:"small"`
		Medium string `json:"medium"`
		Big    string `json:"big"`
	} `json:"urls"`
	Original string `json:"original"`
	XLarge   string `json:"xlarge"`
	Large    string `json:"large"`
	MediumF  string `json:"medium"`
	SmallF   string `json:"small"`
	Width    int    `json:"original_width"`
	Height   int    `json:"original_height"`
}

// BestURL returns the largest image URL available, or "" if none.
func (im Image) BestURL() string {
	for _, u := range []string{im.URLs.Big, im.XLarge, im.Large, im.Original, im.URLs.Medium, im.MediumF, im.URLs.Small, im.SmallF} {
		if u != "" {
			return u
		}
	}
	return ""
}

// Photos returns the URLs of the item's images, best size first per image,
// skipping images with no usable URL.
func (it Item) Photos() []string {
	var out []string
	for _, im := range it.Images {
		if u := im.BestURL(); u != "" {
			out = append(out, u)
		}
	}
	return out
}

// PriceCents returns the price in cents (minor units) and whether one is set.
// Cents rather than whole euros, so a 9.99 → 9.50 drop is still a change.
func (it Item) PriceCents() (int, bool) {
	if it.Price.Amount == nil {
		return 0, false
	}
	return int(math.Round(*it.Price.Amount * 100)), true
}

// CurrencyCode returns the ISO currency, defaulting to EUR.
func (it Item) CurrencyCode() string {
	switch {
	case it.Price.Currency != "":
		return it.Price.Currency
	case it.Currency != "":
		return it.Currency
	default:
		return "EUR"
	}
}

// PriceLabel returns the human-readable price (e.g. "120 €"), or "" if none.
func (it Item) PriceLabel() string {
	c, ok := it.PriceCents()
	if !ok {
		return ""
	}
	return FormatPrice(c, it.CurrencyCode())
}

// FormatPrice renders an amount in cents the way Wallapop shows it: no decimals
// for whole amounts, a decimal comma otherwise, then the currency symbol.
func FormatPrice(cents int, currency string) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	s := sign + strconv.Itoa(cents/100)
	if r := cents % 100; r != 0 {
		s += fmt.Sprintf(",%02d", r)
	}
	switch strings.ToUpper(currency) {
	case "", "EUR":
		return s + " €"
	case "GBP":
		return s + " £"
	case "USD":
		return s + " $"
	default:
		return s + " " + currency
	}
}

// LocationLabel returns "City, Region" omitting any missing part.
func (it Item) LocationLabel() string {
	city := it.Location.City
	region := it.Location.Region
	if region == "" {
		region = it.Location.Region2
	}
	switch {
	case city != "" && region != "" && !strings.EqualFold(city, region):
		return city + ", " + region
	case city != "":
		return city
	default:
		return region
	}
}

var (
	brRe    = regexp.MustCompile(`(?i)<br\s*/?>`)
	tagRe   = regexp.MustCompile(`<[^>]+>`)
	blankRe = regexp.MustCompile(`\n{3,}`)
)

// CleanDescription returns the description as tidy plain text. Wallapop serves
// plain text, but sellers paste all sorts; this strips any HTML that slipped in,
// decodes entities, trims each line and collapses runs of blank lines.
func (it Item) CleanDescription() string {
	s := brRe.ReplaceAllString(it.Description, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")

	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	s = strings.Join(lines, "\n")
	s = blankRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// apiResponse mirrors the search endpoint response, both shapes.
type apiResponse struct {
	// Current shape.
	Data struct {
		Section struct {
			Payload struct {
				Items []Item `json:"items"`
			} `json:"payload"`
		} `json:"section"`
	} `json:"data"`
	Meta struct {
		NextPage string `json:"next_page"`
	} `json:"meta"`

	// Legacy shape.
	SearchObjects []Item `json:"search_objects"`
}

// items returns the listings whichever shape the response used.
func (r *apiResponse) items() []Item {
	if len(r.Data.Section.Payload.Items) > 0 {
		return r.Data.Section.Payload.Items
	}
	return r.SearchObjects
}
