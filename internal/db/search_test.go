package db

import (
	"reflect"
	"testing"
)

// seedSearchPage creates one page in the workspace with the given body text.
func seedSearchPage(t *testing.T, s *Store, wsID int64, title, body string) Page {
	t.Helper()
	p, err := createPage(s, wsID, title, "", "", "", "html", "", body, nil)
	if err != nil {
		t.Fatalf("seed page %q: %v", title, err)
	}
	return p
}

// TestSearchAcceptsPunctuation is the regression test for searches that could
// not be typed: a query was pasted into FTS5 syntax verbatim, so "+", ":", "-",
// "%", "'" and quotes either raised "fts5: syntax error" (the dashboard then
// showed 0 pages and /api/search returned 500) or silently changed meaning
// ("guru-picture" became "guru NOT picture").
//
// A search box takes punctuation, so the index does. Every other character in a
// query either separates words or is ignored.
func TestSearchAcceptsPunctuation(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "punctuation")
	wsID := ws.Workspace().ID

	seedSearchPage(t, s, wsID, "Cpp Notes", "templates and RAII in modern c++")
	seedSearchPage(t, s, wsID, "Ratio Notes", "a:b ratio, 100% coverage, don't stop")
	seedSearchPage(t, s, wsID, "Guru Picture Board", "guru picture collage of mentors")
	seedSearchPage(t, s, wsID, "Cafe Notes", "cafe creme with a café con leche")

	cases := []struct {
		query string
		want  string // slug of the page the user is looking for
	}{
		{"c++", "cpp-notes"},
		{"C++", "cpp-notes"},
		{"a:b", "ratio-notes"},
		{"100%", "ratio-notes"},
		{"don't", "ratio-notes"},
		{"guru-picture", "guru-picture-board"},
		{"guru - picture", "guru-picture-board"},
		{"café", "cafe-notes"},
		{`"guru"`, "guru-picture-board"},
		{"(guru)", "guru-picture-board"},
		{"guru*", "guru-picture-board"},
	}

	// FTS5 keywords are words too: an operator a user types is searched for as
	// text, never obeyed. It must not error, whatever it matches.
	for _, q := range []string{"guru OR", "NEAR(guru, picture)", "NOT", "a AND b"} {
		if _, err := s.ListPages(PageFilter{Query: q}); err != nil {
			t.Errorf("search %q errored: %v", q, err)
		}
	}

	for _, tc := range cases {
		pages, err := s.ListPages(PageFilter{Query: tc.query})
		if err != nil {
			t.Errorf("search %q: %v", tc.query, err)
			continue
		}
		if !hasSlug(pages, tc.want) {
			t.Errorf("search %q missed %q", tc.query, tc.want)
		}
	}
}

// TestListPagesWithoutQueryListsEverything pins the two cases apart: no query is
// not a filter, and a query that contains no words is a search for nothing.
func TestListPagesWithoutQueryListsEverything(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "plain")
	seedSearchPage(t, s, ws.Workspace().ID, "Real Page", "actual words here")

	for _, q := range []string{"", "   "} {
		pages, err := s.ListPages(PageFilter{Query: q})
		if err != nil {
			t.Fatalf("list pages (query %q): %v", q, err)
		}
		if len(pages) != 1 {
			t.Fatalf("query %q returned %d pages, want the whole list", q, len(pages))
		}
	}
}

// TestSearchWithoutSearchableTermsReturnsNothing pins the empty case: input that
// carries no letters or digits is a search for nothing, not an error and not a
// search for everything.
func TestSearchWithoutSearchableTermsReturnsNothing(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "empties")
	seedSearchPage(t, s, ws.Workspace().ID, "Real Page", "actual words here")

	for _, q := range []string{"***", "++", ":", `"`} {
		pages, err := s.ListPages(PageFilter{Query: q})
		if err != nil {
			t.Errorf("search %q errored instead of returning no results: %v", q, err)
			continue
		}
		if len(pages) != 0 {
			t.Errorf("search %q returned %d pages, want 0", q, len(pages))
		}
	}
}

// TestSearchTreatsLikeWildcardsLiterally is the regression test for the tag
// half of the index: query terms were pasted into a SQL LIKE pattern, so "%"
// and "_" matched anything. "100%" reached the tag table as "%100%%", which
// matches sqlite_master and every other tag row.
func TestSearchTreatsLikeWildcardsLiterally(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "wildcards")
	if _, err := s.CreateTag("finance", "money and budgets"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	if _, err := createPage(s, ws.Workspace().ID, "Unrelated Page", "", "", "", "html", "", "plain body with no match", []string{"finance"}); err != nil {
		t.Fatalf("seed tagged page: %v", err)
	}

	for _, q := range []string{"100%", "%", "_", "nothing%"} {
		pages, err := s.ListPages(PageFilter{Query: q})
		if err != nil {
			t.Errorf("search %q: %v", q, err)
			continue
		}
		if len(pages) != 0 {
			t.Errorf("search %q matched %d page(s) through a LIKE wildcard; want 0", q, len(pages))
		}
	}

	// A literal tag term still matches, so the escaping did not disable the
	// tag half of the index.
	pages, err := s.ListPages(PageFilter{Query: "budgets"})
	if err != nil {
		t.Fatalf("search tag text: %v", err)
	}
	if !hasSlug(pages, "unrelated-page") {
		t.Errorf("search on tag description missed the tagged page")
	}
}

func TestSearchRelevanceRanksBestMatchFirst(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "ranking")
	wsID := ws.Workspace().ID

	best := seedSearchPage(t, s, wsID, "Budget Chart", "budget chart details")
	worse := seedSearchPage(t, s, wsID, "Old Notes", "budget chart archive")
	setPageTimes(t, s, best.Slug, "2026-01-01 10:00:00.000", "2026-01-01 10:00:00.000")
	setPageTimes(t, s, worse.Slug, "2026-02-01 10:00:00.000", "2026-02-01 10:00:00.000")

	relevance := PageFilter{Query: "budget chart", Sort: PageSortRelevance}
	pages, err := s.ListPages(relevance)
	if err != nil {
		t.Fatalf("ListPages relevance: %v", err)
	}
	if got, want := pageSlugs(pages), []string{best.Slug, worse.Slug}; !reflect.DeepEqual(got, want) {
		t.Errorf("ListPages relevance order = %v, want %v", got, want)
	}
	rows, err := s.ListPageRows(relevance)
	if err != nil {
		t.Fatalf("ListPageRows relevance: %v", err)
	}
	if got, want := rowSlugs(rows), []string{best.Slug, worse.Slug}; !reflect.DeepEqual(got, want) {
		t.Errorf("ListPageRows relevance order = %v, want %v", got, want)
	}

	pages, err = s.ListPages(PageFilter{Query: "budget chart", Sort: PageSortUpdated})
	if err != nil {
		t.Fatalf("ListPages updated: %v", err)
	}
	if got, want := pageSlugs(pages), []string{worse.Slug, best.Slug}; !reflect.DeepEqual(got, want) {
		t.Errorf("ListPages updated override order = %v, want %v", got, want)
	}
}

func hasSlug(pages []Page, slug string) bool {
	for _, p := range pages {
		if p.Slug == slug {
			return true
		}
	}
	return false
}

// TestSearchDoesNotPrefixSingleLetters is the regression test for a search box
// that found too much: "c++" tokenizes to the one-word query "c", and a prefix
// star on a single letter also matched "chart". A one-letter word now matches
// that word, not every word that begins with it.
func TestSearchDoesNotPrefixSingleLetters(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "short-tokens")
	wsID := ws.Workspace().ID

	seedSearchPage(t, s, wsID, "Cpp Notes", "templates and RAII in modern c++")
	seedSearchPage(t, s, wsID, "Chart Board", "quarterly totals across regions")

	pages, err := s.ListPages(PageFilter{Query: "c++"})
	if err != nil {
		t.Fatalf("search c++: %v", err)
	}
	if len(pages) != 1 || pages[0].Slug != "cpp-notes" {
		t.Fatalf("search c++ returned %+v, want only the page that says c++", pages)
	}

	// A longer word still matches by prefix, so compound words stay findable.
	pages, err = s.ListPages(PageFilter{Query: "quarter"})
	if err != nil {
		t.Fatalf("search quarter: %v", err)
	}
	if len(pages) != 1 || pages[0].Slug != "chart-board" {
		t.Fatalf("search quarter returned %+v, want the quarterly page", pages)
	}
}
