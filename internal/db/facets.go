package db

import "github.com/udit-001/harbor/internal/extract"

// PageFacetCounts are the scoped counts the library's filter controls display.
// Each dimension ignores its own active value and respects every other active
// filter, so a count is the number of pages choosing that option would yield.
// The "" key in Status/Format is the "all" option for that dimension; All is
// the count after clearing workspace and tag (the sidebar's "All pages").
type PageFacetCounts struct {
	All       int
	Status    map[string]int
	Format    map[string]int
	Workspace map[string]int
	Tag       map[string]int
}

// CountPageFacets computes every library control's counts from one consistent
// definition of the active filter. It is the server-side counterpart of the
// client's instant facet counts: same skip-own-dimension rule, same search
// rows, so first paint and the browser do not disagree after hydration.
func (s *Store) CountPageFacets(filter PageFilter) (PageFacetCounts, error) {
	out := PageFacetCounts{
		Status: map[string]int{
			"":                  0,
			PageStatusDraft:     0,
			PageStatusPublished: 0,
			PageStatusArchived:  0,
		},
		Format:    map[string]int{"": 0},
		Workspace: map[string]int{},
		Tag:       map[string]int{},
	}
	for _, f := range extract.AllArtifactFormats {
		out.Format[f] = 0
	}

	// Status facet: ignore status, respect workspace/tag/format/search.
	st := filter
	st.Status = ""
	where, args := pageWhere(st)
	statusGroups, err := s.facetGroups(
		"SELECT p.status, COUNT(*) FROM pages p WHERE "+where+" GROUP BY p.status", args)
	if err != nil {
		return out, err
	}
	for k, n := range statusGroups {
		out.Status[k] = n
		out.Status[""] += n
	}

	// Format facet: ignore format, respect status/workspace/tag/search.
	ff := filter
	ff.Format = ""
	where, args = pageWhere(ff)
	formatGroups, err := s.facetGroups(
		"SELECT COALESCE(p.format, 'html'), COUNT(*) FROM pages p WHERE "+where+" GROUP BY COALESCE(p.format, 'html')", args)
	if err != nil {
		return out, err
	}
	for k, n := range formatGroups {
		out.Format[k] = n
		out.Format[""] += n
	}

	// Workspace facet: ignore workspace, respect status/tag/format/search.
	wf := filter
	wf.WorkspaceSlug = ""
	where, args = pageWhere(wf)
	wsGroups, err := s.facetGroups(
		"SELECT COALESCE(w.name, ''), COUNT(*) FROM pages p LEFT JOIN workspaces w ON w.id = p.workspace_id WHERE "+where+" GROUP BY w.id", args)
	if err != nil {
		return out, err
	}
	out.Workspace = wsGroups

	// Tag facet: ignore tag, respect status/workspace/format/search.
	tf := filter
	tf.TagName = ""
	where, args = pageWhere(tf)
	tagGroups, err := s.facetGroups(
		"SELECT t.name, COUNT(*) FROM pages p JOIN page_tags pt ON pt.page_id = p.id JOIN tags t ON t.id = pt.tag_id WHERE "+where+" GROUP BY t.id", args)
	if err != nil {
		return out, err
	}
	out.Tag = tagGroups

	// All pages: clears both sidebar dimensions at once.
	af := filter
	af.WorkspaceSlug = ""
	af.TagName = ""
	where, args = pageWhere(af)
	if err := s.db.QueryRow("SELECT COUNT(*) FROM pages p WHERE "+where, args...).Scan(&out.All); err != nil {
		return out, err
	}
	return out, nil
}

// facetGroups runs a key/count query and folds the rows into a name→count map.
// It exists so each facet only states its SQL and its filter copy.
func (s *Store) facetGroups(query string, args []any) (map[string]int, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		out[key] = n
	}
	return out, rows.Err()
}
