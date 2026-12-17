// Live tests need the same TLS fingerprint workaround as the daemon; see the
// //go:debug note in main.go.
//
//go:debug tlssha1=1
package wallapop

import (
	"context"
	"testing"
	"time"
)

// TestLiveSearch hits the real Wallapop API. Run explicitly with:
//
//	go test ./internal/wallapop -run TestLiveSearch -v
//
// Skipped in -short mode so normal test runs stay offline.
func TestLiveSearch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live network test in -short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	min, max := 100, 200
	items, err := NewClient(DefaultOptions()).Search(ctx, SearchParams{
		Query:    "iphone",
		MinPrice: &min,
		MaxPrice: &max,
	}, 3)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected some items, got none")
	}

	seen := map[string]bool{}
	priced := 0
	for _, it := range items {
		if seen[it.ID] {
			t.Errorf("duplicate item id %s not deduped", it.ID)
		}
		seen[it.ID] = true
		if c, ok := it.PriceCents(); ok {
			priced++
			if c < min*100 || c > max*100 {
				t.Errorf("item %s price %s outside filter [%d,%d]", it.ID, it.PriceLabel(), min, max)
			}
		}
	}
	if priced == 0 {
		t.Error("no items had a parseable price")
	}
	t.Logf("fetched %d items, %d with price; first: %s %s %s", len(items), priced,
		items[0].Title, items[0].PriceLabel(), items[0].URL)
}
