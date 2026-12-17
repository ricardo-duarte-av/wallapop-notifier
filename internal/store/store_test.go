package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/ricardo-duarte-av/wallapop-notifier/internal/wallapop"
)

// item builds a test item; id n becomes "item<n>" and price is whole euros.
func item(n int, euros int) wallapop.Item {
	amount := float64(euros)
	return wallapop.Item{
		ID:    fmt.Sprintf("item%d", n),
		Title: "Ad",
		URL:   "https://es.wallapop.com/item/x",
		Price: wallapop.Price{Amount: &amount, Currency: "EUR"},
	}
}

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// reload fetches the search fresh so callers see the updated seeded flag.
func reload(t *testing.T, s *Store, id int64) Search {
	t.Helper()
	list, err := s.ListSearches()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, se := range list {
		if se.ID == id {
			return se
		}
	}
	t.Fatalf("search %d not found", id)
	return Search{}
}

func TestReconcileSeedThenDiff(t *testing.T) {
	s := openTemp(t)
	min := 100
	id, err := s.AddSearch(wallapop.SearchParams{Query: "iphone", MinPrice: &min}, "@u:s")
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	// First reconcile seeds silently: no events even with two ads.
	ev, err := s.Reconcile(reload(t, s, id), []wallapop.Item{item(1, 100), item(2, 200)})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if len(ev) != 0 {
		t.Fatalf("seeding should emit no events, got %d", len(ev))
	}

	// Unchanged ad 1, new ad 3, price change on ad 2.
	ev, err = s.Reconcile(reload(t, s, id),
		[]wallapop.Item{item(1, 100), item(2, 150), item(3, 300)})
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	if len(ev) != 2 {
		t.Fatalf("expected 2 events, got %d: %+v", len(ev), ev)
	}

	var gotNew, gotChange bool
	for _, e := range ev {
		switch e.Type {
		case EventNew:
			gotNew = true
			if e.Item.ID != "item3" {
				t.Errorf("new event for wrong ad %s", e.Item.ID)
			}
		case EventPriceChange:
			gotChange = true
			if e.Item.ID != "item2" {
				t.Errorf("price change for wrong ad %s", e.Item.ID)
			}
			if e.OldPrice == nil || *e.OldPrice != 20000 {
				t.Errorf("expected old price 20000 cents, got %v", e.OldPrice)
			}
			if p, _ := e.Item.PriceCents(); p != 15000 {
				t.Errorf("expected new price 15000 cents, got %d", p)
			}
		}
	}
	if !gotNew || !gotChange {
		t.Errorf("missing event: new=%v change=%v", gotNew, gotChange)
	}

	// A third reconcile with no changes emits nothing.
	ev, err = s.Reconcile(reload(t, s, id),
		[]wallapop.Item{item(1, 100), item(2, 150), item(3, 300)})
	if err != nil {
		t.Fatalf("noop: %v", err)
	}
	if len(ev) != 0 {
		t.Fatalf("expected no events, got %d", len(ev))
	}

	n, err := s.AdCount(id)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 3 {
		t.Errorf("expected 3 stored ads, got %d", n)
	}
}

func TestSetEnabledResetsSeededOnEnable(t *testing.T) {
	s := openTemp(t)
	id, _ := s.AddSearch(wallapop.SearchParams{Query: "x"}, "@u:s")

	// Seed it so seeded=1, enabled=1.
	if _, err := s.Reconcile(reload(t, s, id), []wallapop.Item{item(1, 10)}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if se := reload(t, s, id); !se.Seeded || !se.Enabled {
		t.Fatalf("after seed: seeded=%v enabled=%v", se.Seeded, se.Enabled)
	}

	// Disable: enabled=0, seeded unchanged.
	if changed, err := s.SetEnabled(id, false); err != nil || !changed {
		t.Fatalf("disable: changed=%v err=%v", changed, err)
	}
	if se := reload(t, s, id); se.Enabled || !se.Seeded {
		t.Fatalf("after disable: enabled=%v seeded=%v", se.Enabled, se.Seeded)
	}

	// Enable: enabled=1 and seeded reset to 0 (silent re-baseline).
	if changed, err := s.SetEnabled(id, true); err != nil || !changed {
		t.Fatalf("enable: changed=%v err=%v", changed, err)
	}
	se := reload(t, s, id)
	if !se.Enabled || se.Seeded {
		t.Fatalf("after enable: enabled=%v seeded=%v (want enabled, not seeded)", se.Enabled, se.Seeded)
	}

	// Re-enabling means the next reconcile seeds silently (no events) even
	// though ad 2 is new.
	ev, err := s.Reconcile(se, []wallapop.Item{item(1, 10), item(2, 20)})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(ev) != 0 {
		t.Fatalf("expected silent re-baseline, got %d events", len(ev))
	}

	// Unknown id reports no change.
	if changed, _ := s.SetEnabled(9999, false); changed {
		t.Error("SetEnabled on missing id reported a change")
	}
}

func TestOwnershipQueries(t *testing.T) {
	s := openTemp(t)
	a1, _ := s.AddSearch(wallapop.SearchParams{Query: "alice1"}, "@alice:s")
	s.AddSearch(wallapop.SearchParams{Query: "bob1"}, "@bob:s")
	s.AddSearch(wallapop.SearchParams{Query: "alice2"}, "@alice:s")

	alice, err := s.ListSearchesByOwner("@alice:s")
	if err != nil {
		t.Fatalf("list by owner: %v", err)
	}
	if len(alice) != 2 {
		t.Fatalf("expected 2 searches for alice, got %d", len(alice))
	}
	for _, se := range alice {
		if se.Owner != "@alice:s" {
			t.Errorf("got search owned by %q in alice's list", se.Owner)
		}
	}

	all, _ := s.ListSearches()
	if len(all) != 3 {
		t.Errorf("expected 3 total searches, got %d", len(all))
	}

	got, found, err := s.GetSearch(a1)
	if err != nil || !found {
		t.Fatalf("GetSearch: found=%v err=%v", found, err)
	}
	if got.Owner != "@alice:s" || got.Query != "alice1" {
		t.Errorf("GetSearch returned %+v", got)
	}

	if _, found, _ := s.GetSearch(9999); found {
		t.Error("GetSearch on missing id reported found")
	}
}

func TestRemoveSearchCascades(t *testing.T) {
	s := openTemp(t)
	id, _ := s.AddSearch(wallapop.SearchParams{Query: "x"}, "@u:s")
	if _, err := s.Reconcile(reload(t, s, id), []wallapop.Item{item(1, 10)}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	removed, err := s.RemoveSearch(id)
	if err != nil || !removed {
		t.Fatalf("remove: removed=%v err=%v", removed, err)
	}
	// seen_ads for that search must be gone (FK cascade).
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM seen_ads WHERE search_id = ?`, id).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Errorf("expected cascade delete, %d rows remain", n)
	}
}

// A sub-euro change is still a price change, since prices are kept in cents.
func TestReconcileCentsChange(t *testing.T) {
	s := openTemp(t)
	id, _ := s.AddSearch(wallapop.SearchParams{Query: "x"}, "@u:s")
	a := item(1, 0)
	p1 := 9.99
	a.Price.Amount = &p1
	if _, err := s.Reconcile(reload(t, s, id), []wallapop.Item{a}); err != nil {
		t.Fatal(err)
	}
	p2 := 9.50
	a.Price.Amount = &p2
	ev, err := s.Reconcile(reload(t, s, id), []wallapop.Item{a})
	if err != nil {
		t.Fatal(err)
	}
	if len(ev) != 1 || ev[0].Type != EventPriceChange || *ev[0].OldPrice != 999 {
		t.Fatalf("events = %+v", ev)
	}
}
