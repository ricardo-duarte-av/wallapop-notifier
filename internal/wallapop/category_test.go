package wallapop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const fakeCategories = `{"categories":[
  {"id":24200,"name":"Tecnología y electrónica","subcategories":[
    {"id":10153,"name":"Móviles y telefonía","subcategories":[
      {"id":9447,"name":"Smartphones","subcategories":[]}
    ]}
  ]},
  {"id":100,"name":"Coches","subcategories":[]}
]}`

func TestParseCategories(t *testing.T) {
	cats, err := parseCategories([]byte(fakeCategories))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(cats) != 4 {
		t.Fatalf("expected 4 categories, got %d: %+v", len(cats), cats)
	}
	// sorted by id
	if cats[0].ID != 100 || cats[3].ID != 24200 {
		t.Errorf("unexpected order: %+v", cats)
	}
	sp, ok := CategoryByID(cats, 9447)
	if !ok {
		t.Fatal("9447 missing")
	}
	if sp.ParentID != 10153 || sp.Level != 3 {
		t.Errorf("bad parent/level: %+v", sp)
	}
	if sp.Path != "Tecnología y electrónica / Móviles y telefonía / Smartphones" {
		t.Errorf("bad path: %q", sp.Path)
	}
	if top := TopLevelCategories(cats); len(top) != 2 || top[0].Name != "Coches" {
		t.Errorf("top-level wrong: %+v", top)
	}
	if _, err := parseCategories([]byte(`{"categories":[]}`)); err == nil {
		t.Error("empty tree should error")
	}
}

func TestSearchCategories(t *testing.T) {
	cats := []Category{
		{ID: 9447, Name: "Smartphones", Path: "Tecnología / Móviles / Smartphones", Level: 3},
		{ID: 10153, Name: "Móviles y telefonía", Path: "Tecnología / Móviles y telefonía", Level: 2},
		{ID: 111, Name: "Fundas para smartphones", Path: "Tecnología / Fundas para smartphones", Level: 2},
	}
	got := SearchCategories(cats, "smartphones", 10)
	if len(got) != 2 {
		t.Fatalf("expected 2 matches, got %d: %+v", len(got), got)
	}
	// exact name match ranks before a substring match
	if got[0].ID != 9447 {
		t.Errorf("expected Smartphones (9447) first, got %d", got[0].ID)
	}
	if n := len(SearchCategories(cats, "nomatch", 10)); n != 0 {
		t.Errorf("expected no matches, got %d", n)
	}
	if n := len(SearchCategories(cats, "", 10)); n != 0 {
		t.Errorf("empty term should return nothing, got %d", n)
	}
}

func TestTopLevelAndChildren(t *testing.T) {
	cats := []Category{
		{ID: 24200, Name: "Tecnología", Level: 1},
		{ID: 100, Name: "Coches", Level: 1},
		{ID: 10153, Name: "Móviles", ParentID: 24200, Level: 2},
		{ID: 9447, Name: "Smartphones", ParentID: 10153, Level: 3},
	}
	top := TopLevelCategories(cats)
	if len(top) != 2 || top[0].Name != "Coches" {
		t.Fatalf("top-level wrong: %+v", top)
	}
	if ch := ChildCategories(cats, 10153); len(ch) != 1 || ch[0].ID != 9447 {
		t.Errorf("children of 10153 = %+v", ch)
	}
	if n := len(ChildCategories(cats, 9447)); n != 0 {
		t.Errorf("leaf has %d children", n)
	}
	if _, ok := CategoryByID(cats, 99999); ok {
		t.Error("CategoryByID on missing id reported ok")
	}
}

func TestFetchCategoriesSendsLanguage(t *testing.T) {
	var lang, deviceOS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang, deviceOS = r.Header.Get("Accept-Language"), r.Header.Get("X-DeviceOS")
		w.Write([]byte(fakeCategories))
	}))
	defer srv.Close()

	c := fastClient()
	c.opts.Language = "it-IT"
	c.categoriesURL = srv.URL
	cats, err := c.FetchCategories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 4 {
		t.Errorf("got %d categories", len(cats))
	}
	if lang != "it-IT,it;q=0.9,en;q=0.8" || deviceOS != "0" {
		t.Errorf("headers: Accept-Language=%q X-DeviceOS=%q", lang, deviceOS)
	}
}

func TestFetchCategoriesLive(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live network test in -short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cats, err := NewClient(DefaultOptions()).FetchCategories(ctx)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(cats) < 20 {
		t.Fatalf("expected a sizeable category tree, got %d", len(cats))
	}
	t.Logf("fetched %d categories, %d top-level", len(cats), len(TopLevelCategories(cats)))
}
