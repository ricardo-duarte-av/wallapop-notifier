package matrix

import (
	"strings"
	"testing"

	"github.com/ricardo-duarte-av/wallapop-notifier/internal/store"
	"github.com/ricardo-duarte-av/wallapop-notifier/internal/wallapop"
)

func TestTokenize(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		err  bool
	}{
		{`!wallapop add "iphone 13 pro" 100 200 24200`, []string{"!wallapop", "add", "iphone 13 pro", "100", "200", "24200"}, false},
		{`!wallapop add "bike" - - -`, []string{"!wallapop", "add", "bike", "-", "-", "-"}, false},
		{`!wallapop list`, []string{"!wallapop", "list"}, false},
		{`!wallapop add "empty" ""`, []string{"!wallapop", "add", "empty", ""}, false},
		{`!wallapop add "oops`, nil, true},
	}
	for _, c := range cases {
		got, err := tokenize(c.in)
		if c.err {
			if err == nil {
				t.Errorf("%q: expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected error %v", c.in, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%q: got %v want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: token %d got %q want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestOptInt(t *testing.T) {
	if p, err := optInt("-"); err != nil || p != nil {
		t.Errorf(`optInt("-") = %v, %v`, p, err)
	}
	if p, err := optInt(""); err != nil || p != nil {
		t.Errorf(`optInt("") = %v, %v`, p, err)
	}
	if p, err := optInt("150"); err != nil || p == nil || *p != 150 {
		t.Errorf(`optInt("150") = %v, %v`, p, err)
	}
	if _, err := optInt("abc"); err == nil {
		t.Error(`optInt("abc") expected error`)
	}
}

func TestIsCommand(t *testing.T) {
	for body, want := range map[string]bool{
		"!wallapop":            true,
		"!wallapop list":       true,
		"!wp":                  true,
		"!wp add \"x\"":        true,
		"!wallapopx":           false,
		"!wpx list":            false,
		"!olx list":            false,
		"hello !wallapop list": false,
	} {
		if got := isCommand(body); got != want {
			t.Errorf("isCommand(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestFormatEventPriceDrop(t *testing.T) {
	newPrice := 89.5
	old := 9999
	it := wallapop.Item{
		ID: "abc", Title: "iPhone <12>", URL: "https://es.wallapop.com/item/iphone-12-1",
		Price:       wallapop.Price{Amount: &newPrice, Currency: "EUR"},
		Description: "Como nuevo",
		Location:    wallapop.Location{City: "Madrid", Region: "Comunidad de Madrid"},
	}
	it.Reserved.Flag = true
	s := store.Search{ID: 7, Owner: "@alice:example.org"}
	plain, htmlBody := formatEvent(s, store.Event{Type: store.EventPriceChange, Item: it, OldPrice: &old})

	for _, want := range []string{"📉 [#7] iPhone <12> — 99,99 € → 89,50 € · Madrid, Comunidad de Madrid · 🔒 reserved",
		"https://es.wallapop.com/item/iphone-12-1", "Como nuevo", "🔔 @alice:example.org"} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain missing %q:\n%s", want, plain)
		}
	}
	for _, want := range []string{"iPhone &lt;12&gt;", "<s>99,99 €</s>", "<b>89,50 €</b>", "https://matrix.to/#/@alice:example.org"} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("html missing %q:\n%s", want, htmlBody)
		}
	}
}
