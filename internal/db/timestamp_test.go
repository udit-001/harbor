package db

import (
	"strings"
	"testing"
)

// TestListPagesNewestFirstAcrossWritePaths is the regression test for the two
// timestamp formats. created_at came from the schema default datetime('now')
// ("2006-01-02 15:04:05") while updated_at was rewritten by Go as RFC3339Nano
// ("2006-01-02T15:04:05.999Z"). Ordered as text, every "T" sorts after every
// space, so a page that was ever updated outranked every page that was newer
// but never updated.
func TestListPagesNewestFirstAcrossWritePaths(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "ordering")
	wsID := ws.Workspace().ID

	seedSearchPage(t, s, wsID, "Touched Page", "first")
	if _, err := s.UpdatePage("touched-page", nil, ptr("revised"), nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("update page: %v", err)
	}
	newest := seedSearchPage(t, s, wsID, "Newest Page", "second")

	pages, err := s.ListPages(PageFilter{})
	if err != nil {
		t.Fatalf("list pages: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}
	if pages[0].Slug != newest.Slug {
		t.Errorf("newest page is %q but %q sorted first", newest.Slug, pages[0].Slug)
	}
}

// TestPageTimestampsShareOneFormat pins the invariant behind the ordering: one
// column, one format. Both write paths must produce the same shape, because
// ORDER BY is a text comparison.
func TestPageTimestampsShareOneFormat(t *testing.T) {
	s := newTestStore(t)
	ws := seedWorkspace(t, s, "formats")
	created := seedSearchPage(t, s, ws.Workspace().ID, "Created Page", "body")
	updated, err := s.UpdatePage("created-page", nil, ptr("revised"), nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("update page: %v", err)
	}

	if len(created.CreatedAt) != len(updated.UpdatedAt) ||
		strings.ContainsRune(created.CreatedAt, 'T') != strings.ContainsRune(updated.UpdatedAt, 'T') {
		t.Errorf("timestamps disagree in shape: created_at=%q updated_at=%q",
			created.CreatedAt, updated.UpdatedAt)
	}
}

func ptr(s string) *string { return &s }
