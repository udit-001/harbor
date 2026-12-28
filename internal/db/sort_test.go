package db

import (
	"reflect"
	"testing"
)

func setPageTimes(t *testing.T, s *Store, slug, created, updated string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE pages SET created_at = ?, updated_at = ? WHERE slug = ?", created, updated, slug); err != nil {
		t.Fatalf("set page times for %s: %v", slug, err)
	}
}

func pageSlugs(pages []Page) []string {
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = p.Slug
	}
	return out
}

func rowSlugs(rows []PageListRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Slug
	}
	return out
}

// TestPageSortVocabularyAndOrdering pins the shared ORDER BY behind the API,
// CLI and dashboard: every key, both directions, stable slug ties, and the
// open-comments tie falling back to most recently updated. ListPages and
// ListPageRows must agree because first paint and the JSON list both use them.
func TestPageSortVocabularyAndOrdering(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "ordering")
	wsID := ws.Workspace().ID

	seedSearchPage(t, s, wsID, "Zeta Page", "body zeta")
	seedSearchPage(t, s, wsID, "alpha page", "body alpha")
	seedSearchPage(t, s, wsID, "Beta Page", "body beta")

	setPageTimes(t, s, "zeta-page", "2026-01-03 10:00:00.000", "2026-02-01 10:00:00.000")
	setPageTimes(t, s, "alpha-page", "2026-01-01 10:00:00.000", "2026-03-01 10:00:00.000")
	setPageTimes(t, s, "beta-page", "2026-01-02 10:00:00.000", "2026-02-01 10:00:00.000")

	// zeta: 2 open, alpha: 1 open, beta: 1 open. alpha/beta tie on feedback
	// (updated DESC breaks it); beta/zeta tie on updated (slug ASC breaks it).
	for _, c := range []struct {
		slug string
		body string
	}{
		{"zeta-page", "one"}, {"zeta-page", "two"},
		{"alpha-page", "one"}, {"beta-page", "one"},
	} {
		if _, err := s.CreateComment(c.slug, "", "", "general", c.body); err != nil {
			t.Fatalf("comment on %s: %v", c.slug, err)
		}
	}

	cases := []struct {
		name string
		sort string
		dir  string
		want []string
	}{
		{"default updated desc", "", "", []string{"alpha-page", "beta-page", "zeta-page"}},
		{"updated desc", PageSortUpdated, PageSortDesc, []string{"alpha-page", "beta-page", "zeta-page"}},
		{"updated asc", PageSortUpdated, PageSortAsc, []string{"beta-page", "zeta-page", "alpha-page"}},
		{"created desc", PageSortCreated, PageSortDesc, []string{"zeta-page", "beta-page", "alpha-page"}},
		{"created asc", PageSortCreated, PageSortAsc, []string{"alpha-page", "beta-page", "zeta-page"}},
		{"title natural asc", PageSortTitle, "", []string{"alpha-page", "beta-page", "zeta-page"}},
		{"title desc", PageSortTitle, PageSortDesc, []string{"zeta-page", "beta-page", "alpha-page"}},
		{"feedback desc", PageSortFeedback, PageSortDesc, []string{"zeta-page", "alpha-page", "beta-page"}},
		{"feedback asc", PageSortFeedback, PageSortAsc, []string{"alpha-page", "beta-page", "zeta-page"}},
		{"unknown key falls back to updated desc", "bogus", "", []string{"alpha-page", "beta-page", "zeta-page"}},
		{"unknown dir uses natural", PageSortTitle, "sideways", []string{"alpha-page", "beta-page", "zeta-page"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pages, err := s.ListPages(PageFilter{Sort: tc.sort, Dir: tc.dir})
			if err != nil {
				t.Fatalf("ListPages: %v", err)
			}
			if got := pageSlugs(pages); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ListPages order = %v, want %v", got, tc.want)
			}
			rows, err := s.ListPageRows(PageFilter{Sort: tc.sort, Dir: tc.dir})
			if err != nil {
				t.Fatalf("ListPageRows: %v", err)
			}
			if got := rowSlugs(rows); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ListPageRows order = %v, want %v", got, tc.want)
			}
			if rows[0].CreatedAt == "" || rows[0].UpdatedAt == "" {
				t.Errorf("ListPageRows dropped timestamps: %+v", rows[0])
			}
		})
	}
}

// TestPageFilterByFormat pins the file-type dimension on the one predicate
// every page list shares. An empty format is "all"; a real format matches only
// pages of that family.
func TestPageFilterByFormat(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "formats")
	wsID := ws.Workspace().ID

	for _, f := range []string{"html", "markdown", "pdf", "image"} {
		if _, err := createPage(s, wsID, "Page "+f, "", "", "", f, "", "body", nil); err != nil {
			t.Fatalf("seed %s page: %v", f, err)
		}
	}

	for _, f := range []string{"html", "markdown", "pdf", "image"} {
		want := []string{"page-" + f}
		pages, err := s.ListPages(PageFilter{Format: f})
		if err != nil {
			t.Fatalf("ListPages format %s: %v", f, err)
		}
		if got := pageSlugs(pages); !reflect.DeepEqual(got, want) {
			t.Errorf("ListPages format %s = %v, want %v", f, got, want)
		}
		rows, err := s.ListPageRows(PageFilter{Format: f})
		if err != nil {
			t.Fatalf("ListPageRows format %s: %v", f, err)
		}
		if got := rowSlugs(rows); !reflect.DeepEqual(got, want) {
			t.Errorf("ListPageRows format %s = %v, want %v", f, got, want)
		}
		wantFormat := f
		if len(rows) == 1 && rows[0].Format != wantFormat {
			t.Errorf("row format = %q, want %q", rows[0].Format, wantFormat)
		}
	}

	rows, err := s.ListPageRows(PageFilter{})
	if err != nil {
		t.Fatalf("ListPageRows all: %v", err)
	}
	if len(rows) != 4 {
		t.Errorf("all formats returned %d rows, want 4", len(rows))
	}
}

// TestCountPageFacetsIsScoped pins the rule every facet control depends on:
// a dimension ignores its own active value and respects every other active
// filter, so each displayed count is what choosing that option would yield.
func TestCountPageFacetsIsScoped(t *testing.T) {
	s := newTestStore(t)
	ws1 := seedPageWorkspace(t, s, "ws1")
	ws2 := seedPageWorkspace(t, s, "ws2")
	for _, name := range []string{"t1", "t2"} {
		if _, err := s.CreateTag(name, "tag "+name); err != nil {
			t.Fatalf("create tag %s: %v", name, err)
		}
	}
	mk := func(ws int64, title, status, format, body string, tags []string) {
		if _, err := createPage(s, ws, title, "", "", status, format, "", body, tags); err != nil {
			t.Fatalf("create page %s: %v", title, err)
		}
	}
	mk(ws1, "Draft markdown", PageStatusDraft, "markdown", "hay", []string{"t1"})
	mk(ws1, "Published markdown two", PageStatusPublished, "markdown", "hay", []string{"t2"})
	mk(ws2, "Published markdown three", PageStatusPublished, "markdown", "hay", []string{"t1"})
	mk(ws2, "Published pdf", PageStatusPublished, "pdf", "hay", []string{"t2"})
	mk(ws1, "Published markdown target", PageStatusPublished, "markdown", "needle", []string{"t1"})

	all, err := s.CountPageFacets(PageFilter{})
	if err != nil {
		t.Fatalf("CountPageFacets all: %v", err)
	}
	if all.All != 5 || all.Status[""] != 5 || all.Status[PageStatusDraft] != 1 ||
		all.Status[PageStatusPublished] != 4 || all.Status[PageStatusArchived] != 0 {
		t.Errorf("all status facets = %+v, want All=5 draft=1 published=4 archived=0", all.Status)
	}
	if all.Format[""] != 5 || all.Format["markdown"] != 4 || all.Format["pdf"] != 1 || all.Format["html"] != 0 {
		t.Errorf("all format facets = %+v", all.Format)
	}
	if all.Workspace["ws1"] != 3 || all.Workspace["ws2"] != 2 {
		t.Errorf("all workspace facets = %+v", all.Workspace)
	}
	if all.Tag["t1"] != 3 || all.Tag["t2"] != 2 {
		t.Errorf("all tag facets = %+v", all.Tag)
	}

	filter := PageFilter{Status: PageStatusPublished, WorkspaceSlug: "ws1", TagName: "t1", Format: "markdown"}
	f, err := s.CountPageFacets(filter)
	if err != nil {
		t.Fatalf("CountPageFacets scoped: %v", err)
	}
	// Status ignores status: ws1+t1+markdown leaves p1 (draft) and p5 (published).
	if f.Status[""] != 2 || f.Status[PageStatusDraft] != 1 || f.Status[PageStatusPublished] != 1 || f.Status[PageStatusArchived] != 0 {
		t.Errorf("status facet = %+v, want total=2 draft=1 published=1 archived=0", f.Status)
	}
	// Format ignores format: published+ws1+t1 leaves p5 (markdown).
	if f.Format[""] != 1 || f.Format["markdown"] != 1 || f.Format["pdf"] != 0 {
		t.Errorf("format facet = %+v, want total=1 markdown=1 pdf=0", f.Format)
	}
	// Workspace ignores workspace: published+t1+markdown leaves p3 (ws2) and p5 (ws1).
	if f.Workspace["ws1"] != 1 || f.Workspace["ws2"] != 1 {
		t.Errorf("workspace facet = %+v, want ws1=1 ws2=1", f.Workspace)
	}
	// Tag ignores tag: published+ws1+markdown leaves p2 (t2) and p5 (t1).
	if f.Tag["t1"] != 1 || f.Tag["t2"] != 1 {
		t.Errorf("tag facet = %+v, want t1=1 t2=1", f.Tag)
	}
	// All clears workspace+tag and respects status+format: p2, p3, p5.
	if f.All != 3 {
		t.Errorf("All facet = %d, want 3", f.All)
	}

	// Search text is respected by every dimension, including ones that skip
	// their own filter dimension.
	q, err := s.CountPageFacets(PageFilter{Query: "needle"})
	if err != nil {
		t.Fatalf("CountPageFacets search: %v", err)
	}
	if q.All != 1 || q.Status[PageStatusPublished] != 1 || q.Format["markdown"] != 1 ||
		q.Workspace["ws1"] != 1 || q.Tag["t1"] != 1 {
		t.Errorf("search-scoped facets = %+v", q)
	}
}

func TestNormalizePageSort(t *testing.T) {
	cases := []struct {
		sort, dir         string
		wantSort, wantDir string
	}{
		{"", "", PageSortUpdated, PageSortDesc},
		{"title", "", PageSortTitle, PageSortAsc},
		{"created", "", PageSortCreated, PageSortDesc},
		{"feedback", "", PageSortFeedback, PageSortDesc},
		{"title", "desc", PageSortTitle, PageSortDesc},
		{"updated", "asc", PageSortUpdated, PageSortAsc},
		{"bogus", "asc", PageSortUpdated, PageSortAsc},
		{"bogus", "bogus", PageSortUpdated, PageSortDesc},
	}
	for _, tc := range cases {
		gotSort, gotDir := NormalizePageSort(tc.sort, tc.dir)
		if gotSort != tc.wantSort || gotDir != tc.wantDir {
			t.Errorf("NormalizePageSort(%q,%q) = (%q,%q), want (%q,%q)",
				tc.sort, tc.dir, gotSort, gotDir, tc.wantSort, tc.wantDir)
		}
	}
}
