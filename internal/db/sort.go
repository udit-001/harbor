package db

// The page-list sort vocabulary. Sort chooses the primary ordering; Dir chooses
// the direction. PageSortOptions is the one definition: the ORDER BY, URL/CLI
// normalization, and the dashboard's menu labels and default direction all
// derive from it, so a sort key means one thing everywhere.
const (
	PageSortUpdated  = "updated"
	PageSortCreated  = "created"
	PageSortTitle    = "title"
	PageSortFeedback = "feedback"

	// PageSortRelevance is the search default: FTS5 bm25 ranking over the
	// filter's query. It is not a dashboard sort option.
	PageSortRelevance = "relevance"

	PageSortAsc  = "asc"
	PageSortDesc = "desc"
)

// PageSortOption pairs a sort key with its display label and natural
// direction: what an omitted direction resolves to. Title reads ascending; the
// date and feedback keys read descending.
type PageSortOption struct {
	Key   string
	Label string
	Dir   string
}

var PageSortOptions = []PageSortOption{
	{PageSortUpdated, "Updated", PageSortDesc},
	{PageSortCreated, "Created", PageSortDesc},
	{PageSortTitle, "Title", PageSortAsc},
	{PageSortFeedback, "Open comments", PageSortDesc},
}

func findPageSort(key string) (PageSortOption, bool) {
	for _, o := range PageSortOptions {
		if o.Key == key {
			return o, true
		}
	}
	return PageSortOption{}, false
}

// NormalizePageSort resolves a sort key and direction from external input (URL
// query, CLI, API). An unknown key falls back to updated, and an unknown or
// missing direction falls back to the key's natural direction. Callers can
// therefore pass raw query values and still render canonical hrefs/ARIA labels.
func NormalizePageSort(sort, dir string) (string, string) {
	o, ok := findPageSort(sort)
	if !ok {
		o, _ = findPageSort(PageSortUpdated)
	}
	if dir != PageSortAsc && dir != PageSortDesc {
		dir = o.Dir
	}
	return o.Key, dir
}

// pageOpenCommentsExpr counts open comments for the correlated page p: the
// same derived number the library displays and sorts by. Literal status is one
// of the package's closed vocabulary, not user input.
const pageOpenCommentsExpr = "(SELECT COUNT(*) FROM comments c WHERE c.page_id = p.id AND c.status = '" + CommentStatusOpen + "')"

// pageOrder renders the ORDER BY body for a page list. The caller's table must
// be aliased as p. Ties fall through to the stable slug so two pages with the
// same key never swap on reload. Open-comments ties fall back to most recently
// updated, matching how the dashboard explains a feedback sort.
func pageOrder(filter PageFilter) (string, []any) {
	if filter.Sort == PageSortRelevance {
		if tokens := searchTokens(filter.Query); len(tokens) > 0 {
			rank := "(SELECT bm25(pages_fts) FROM pages_fts" +
				" WHERE pages_fts MATCH ? AND pages_fts.rowid = p.id)"
			return rank + " ASC NULLS LAST, p.updated_at DESC, p.slug ASC",
				[]any{ftsMatch(tokens)}
		}
	}
	sort, dir := NormalizePageSort(filter.Sort, filter.Dir)
	d := "DESC"
	if dir == PageSortAsc {
		d = "ASC"
	}
	switch sort {
	case PageSortCreated:
		return "p.created_at " + d + ", p.slug ASC", nil
	case PageSortTitle:
		return "p.title COLLATE NOCASE " + d + ", p.slug ASC", nil
	case PageSortFeedback:
		return pageOpenCommentsExpr + " " + d + ", p.updated_at DESC, p.slug ASC", nil
	default:
		return "p.updated_at " + d + ", p.slug ASC", nil
	}
}
