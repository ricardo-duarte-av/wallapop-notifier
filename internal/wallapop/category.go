package wallapop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Category is a node in the Wallapop category tree, flattened.
type Category struct {
	ID       int
	Name     string // display name in the client's language, e.g. "Móviles y telefonía"
	ParentID int    // 0 for top-level sections
	Path     string // names from the root, e.g. "Tecnología y electrónica / Móviles"
	Level    int    // 1 for top-level sections
}

// categoriesURL serves the full category tree as nested JSON.
const categoriesURL = apiBase + "/categories"

// FetchCategories downloads the category tree and flattens it.
func (c *Client) FetchCategories(ctx context.Context) ([]Category, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.categoriesURL, nil)
	if err != nil {
		return nil, err
	}
	c.setBrowserHeaders(req)

	if err := c.pace(ctx); err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch categories: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("categories HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return parseCategories(body)
}

// rawCategory is one node as the API returns it.
type rawCategory struct {
	ID            int           `json:"id"`
	Name          string        `json:"name"`
	Subcategories []rawCategory `json:"subcategories"`
}

func parseCategories(body []byte) ([]Category, error) {
	var doc struct {
		Categories []rawCategory `json:"categories"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("decode categories: %w", err)
	}
	if len(doc.Categories) == 0 {
		return nil, fmt.Errorf("category list empty")
	}

	var out []Category
	var walk func(nodes []rawCategory, parent int, path string, level int)
	walk = func(nodes []rawCategory, parent int, path string, level int) {
		for _, n := range nodes {
			p := n.Name
			if path != "" {
				p = path + " / " + n.Name
			}
			out = append(out, Category{ID: n.ID, Name: n.Name, ParentID: parent, Path: p, Level: level})
			walk(n.Subcategories, n.ID, p, level+1)
		}
	}
	walk(doc.Categories, 0, "", 1)

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// topLevel is the tree depth of the root sections (single-segment paths).
const topLevel = 1

// TopLevelCategories returns the root sections, sorted by name.
func TopLevelCategories(cats []Category) []Category {
	var out []Category
	for _, c := range cats {
		if c.Level == topLevel {
			out = append(out, c)
		}
	}
	sortByName(out)
	return out
}

// ChildCategories returns the direct children of parentID, sorted by name.
func ChildCategories(cats []Category, parentID int) []Category {
	var out []Category
	for _, c := range cats {
		if c.ParentID == parentID {
			out = append(out, c)
		}
	}
	sortByName(out)
	return out
}

// CategoryByID returns the category with the given id, if present.
func CategoryByID(cats []Category, id int) (Category, bool) {
	for _, c := range cats {
		if c.ID == id {
			return c, true
		}
	}
	return Category{}, false
}

func sortByName(cats []Category) {
	sort.SliceStable(cats, func(i, j int) bool { return cats[i].Name < cats[j].Name })
}

// SearchCategories returns categories matching term (case-insensitive), ranked
// by how closely the name matches, then path, capped at limit results.
func SearchCategories(cats []Category, term string, limit int) []Category {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return nil
	}

	type scored struct {
		cat   Category
		score int
	}
	var matches []scored
	for _, c := range cats {
		name := strings.ToLower(c.Name)
		path := strings.ToLower(c.Path)
		switch {
		case name == term:
			matches = append(matches, scored{c, 0})
		case strings.HasPrefix(name, term):
			matches = append(matches, scored{c, 1})
		case strings.Contains(name, term):
			matches = append(matches, scored{c, 2})
		case strings.Contains(path, term):
			matches = append(matches, scored{c, 3})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		if matches[i].cat.Level != matches[j].cat.Level {
			return matches[i].cat.Level < matches[j].cat.Level
		}
		return matches[i].cat.Name < matches[j].cat.Name
	})

	out := make([]Category, 0, limit)
	for _, m := range matches {
		if len(out) >= limit {
			break
		}
		out = append(out, m.cat)
	}
	return out
}
