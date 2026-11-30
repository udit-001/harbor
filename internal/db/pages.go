package db

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/udit-001/harbor/internal/extract"
)

// isUniqueViolation reports whether err is a UNIQUE-constraint failure on the
// named column set. The modernc.org/sqlite driver reports it as a message, so
// the message is the contract here.
func isUniqueViolation(err error, columns string) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: "+columns)
}

// Pages domain. Pages are the atomic artifact in harbor — workspace-scoped
// standalone HTML pages. The page store lives on the
// Store seam directly; workspace-scoped helpers are not required because a
// page already carries workspace_id.

const pageColumns = `id, slug, workspace_id, title, description, context, status, COALESCE(format, 'html'), origin_path, COALESCE(body_text, ''), created_at, updated_at`

func scanPage(row interface{ Scan(...any) error }) (Page, error) {
	var p Page
	err := row.Scan(
		&p.ID, &p.Slug, &p.WorkspaceID, &p.Title, &p.Description, &p.Context,
		&p.Status, &p.Format, &p.OriginPath, &p.BodyText, &p.CreatedAt, &p.UpdatedAt,
	)
	return p, err
}

func scanPages(rows RowScanner) ([]Page, error) {
	return scanRows(rows, "page", scanPage)
}

// normalizePageStatus coerces an optional status to a valid value: empty
// becomes draft; anything else must be a real status or it errors. Mirrors the
// exactly N states" invariant.
func normalizePageStatus(status string) (string, error) {
	switch status {
	case "":
		return PageStatusDraft, nil
	case PageStatusDraft, PageStatusPublished, PageStatusArchived:
		return status, nil
	default:
		return "", fmt.Errorf("page status must be one of: draft, published, archived (got %q)", status)
	}
}

// normalizePageFormat coerces an optional format to a valid value: empty
// becomes html (the original page kind); anything else must be a known format
// or it errors — same closed-enum discipline as status.
func normalizePageFormat(format string) (string, error) {
	switch format {
	case "":
		return extract.ArtifactHTML, nil
	default:
		if !extract.ValidArtifactFormat(format) {
			return "", fmt.Errorf("page format must be one of: html, markdown, pdf, text, svg, image, excalidraw (got %q)", format)
		}
		return format, nil
	}
}

// PageFilter narrows a page list. All fields are optional: zero values mean
// "no filter". Query is the search box's text, matched against page text and
// tag text; see search.go for what a query means. Every page list takes this
// filter, so a search narrows by status/workspace/tag the same way a plain list
// does, and there is one place a text match can enter a query.
type PageFilter struct {
	Status        string // "" = all
	WorkspaceSlug string // "" = all
	TagName       string // "" = all
	Query         string // "" = no text match
}

// SlugTakenError reports that a page's slug is already in use. Slugs are
// globally unique across workspaces (the slug is the find-then-update handle,
// and there is no --slug flag to disambiguate), so a title that slugifies onto
// an existing page is a conflict, not a second page. It carries the page that
// owns the slug so the caller can name it in the fix.
type SlugTakenError struct {
	Slug string
	Page Page
}

func (e *SlugTakenError) Error() string {
	return fmt.Sprintf("page %q already exists (workspace_id %d)", e.Slug, e.Page.WorkspaceID)
}

// CreatePage creates a new page. The workspace and status are validated; title
// is required and drives the stable slug (derived once via Slugify). The listed
// tag names are attached; each must already exist as a Tag (create-first rule).
// Returns the created page by slug. Call it inside Store.Tx to make the row,
// the tags, and the returned read one atomic write.
func (s *Store) CreatePage(workspaceID int64, title, description, context, status, format, originPath, bodyText string, tagNames []string) (Page, error) {
	slug := Slugify(title)
	if slug == "" {
		return Page{}, fmt.Errorf("page title must produce a slug")
	}
	status, err := normalizePageStatus(status)
	if err != nil {
		return Page{}, err
	}
	format, ferr := normalizePageFormat(format)
	if ferr != nil {
		return Page{}, ferr
	}

	// Slugs are unique across all workspaces. Check before inserting so the
	// caller gets a conflict it can explain; the INSERT's own UNIQUE constraint
	// stays the authority when two processes race past this check.
	existing, gerr := s.PageBySlug(slug)
	switch {
	case gerr == nil:
		return Page{}, &SlugTakenError{Slug: slug, Page: existing}
	case !errors.Is(gerr, sql.ErrNoRows):
		return Page{}, gerr
	}

	now := nowTimestamp()
	res, err := s.db.Exec(
		`INSERT INTO pages (slug, workspace_id, title, description, context, status, format, origin_path, body_text, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		slug, workspaceID, title, description, context, status, format, originPath, bodyText, now, now,
	)
	if err != nil {
		if isUniqueViolation(err, "pages.slug") {
			if existing, gerr := s.PageBySlug(slug); gerr == nil {
				return Page{}, &SlugTakenError{Slug: slug, Page: existing}
			}
		}
		return Page{}, fmt.Errorf("insert page: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Page{}, err
	}

	if len(tagNames) > 0 {
		if err := s.setPageTags(id, tagNames); err != nil {
			return Page{}, err
		}
	}

	return s.PageBySlug(slug)
}

// PageBySlug returns a single page by its stable slug.
func (s *Store) PageBySlug(slug string) (Page, error) {
	row := s.db.QueryRow("SELECT "+pageColumns+" FROM pages WHERE slug = ?", slug)
	p, err := scanPage(row)
	if err != nil {
		return Page{}, fmt.Errorf("page %q not found: %w", slug, err)
	}
	return p, nil
}

// ListPages lists pages, optionally narrowed by filter — including by search
// text, which is what a search returns. Results are ordered newest-updated
// first.
func (s *Store) ListPages(filter PageFilter) ([]Page, error) {
	where, args := pageWhere(filter)
	rows, err := s.db.Query("SELECT "+pageColumns+" FROM pages p WHERE "+where+" ORDER BY p.updated_at DESC, p.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPages(rows)
}

// ListPageRows returns the library list in ONE query: display columns only
// (no body_text), workspace name via LEFT JOIN, tag names via a correlated
// GROUP_CONCAT, and the derived open-feedback count via a correlated COUNT.
// This replaces the old per-page GetWorkspace + TagsForPage follow-ups
// (N+1) that made every library render and page-view navigation cost ~2N
// queries — visibly slow on Windows once the library grows past a few
// hundred pages.
//
// filter.Query, when set, narrows by the same index match SearchPages uses —
// one predicate, two projections. Results are ordered newest-updated first.
func (s *Store) ListPageRows(filter PageFilter) ([]PageListRow, error) {
	where, filterArgs := pageWhere(filter)

	query := `SELECT p.slug, p.title, p.description, p.status, COALESCE(p.format, 'html'), p.updated_at,
		COALESCE(w.name, ''),
		COALESCE((SELECT GROUP_CONCAT(t.name, ',') FROM page_tags pt JOIN tags t ON t.id = pt.tag_id WHERE pt.page_id = p.id), ''),
		(SELECT COUNT(*) FROM comments c WHERE c.page_id = p.id AND c.status = ?)
	FROM pages p
	LEFT JOIN workspaces w ON w.id = p.workspace_id
	WHERE ` + where + `
	ORDER BY p.updated_at DESC, p.id DESC`

	args := append([]any{CommentStatusOpen}, filterArgs...)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PageListRow{}
	for rows.Next() {
		var r PageListRow
		if err := rows.Scan(&r.Slug, &r.Title, &r.Description, &r.Status, &r.Format, &r.UpdatedAt,
			&r.Workspace, &r.Tags, &r.FeedbackOpen); err != nil {
			return nil, fmt.Errorf("scan page list row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PageListRow is one row of the library list: a page's display fields plus
// the derived data the list shows (workspace name, tag names, open feedback
// count) — and crucially NOT body_text, which can be hundreds of KB per page.
// Fetching these as one query is what keeps library navigation O(1) queries
// instead of O(pages).
type PageListRow struct {
	Slug         string
	Title        string
	Description  string
	Status       string
	Format       string // artifact format: html, markdown, pdf, text, svg, image, excalidraw
	UpdatedAt    string
	Workspace    string // workspace name; "" only for a dangling workspace_id
	Tags         string // comma-joined tag names
	FeedbackOpen int    // derived: open comments on the page
}

// TagList splits the joined tag names into a name-sorted slice (same order
// TagsForPage returns), never nil.
func (r PageListRow) TagList() []string {
	if r.Tags == "" {
		return []string{}
	}
	tags := strings.Split(r.Tags, ",")
	sort.Strings(tags)
	return tags
}

// UpdatePage mutates a page in place. Pointers are optional: nil means
// "unchanged"; status (when non-nil) must be a valid status; tags (when non-nil)
// replaces the full tag set. The slug never changes (stable find-then-update
// handle); a changed title does not regenerate it.
func (s *Store) UpdatePage(slug string, title, description, context, status, format, originPath, bodyText *string, tags *[]string) (Page, error) {
	current, err := s.PageBySlug(slug)
	if err != nil {
		return Page{}, err
	}

	newTitle := current.Title
	if title != nil {
		newTitle = *title
	}
	newDesc := current.Description
	if description != nil {
		newDesc = *description
	}
	newCtx := current.Context
	if context != nil {
		newCtx = *context
	}
	newStatus := current.Status
	if status != nil {
		newStatus, err = normalizePageStatus(*status)
		if err != nil {
			return Page{}, err
		}
	}
	newFormat := current.Format
	if format != nil {
		newFormat, err = normalizePageFormat(*format)
		if err != nil {
			return Page{}, err
		}
	}
	newOrigin := current.OriginPath
	if originPath != nil {
		newOrigin = *originPath
	}
	newBody := current.BodyText
	if bodyText != nil {
		newBody = *bodyText
	}

	_, err = s.db.Exec(
		`UPDATE pages SET title = ?, description = ?, context = ?, status = ?, format = ?, origin_path = ?, body_text = ?, updated_at = ?
		 WHERE id = ?`,
		newTitle, newDesc, newCtx, newStatus, newFormat, newOrigin, newBody, nowTimestamp(), current.ID,
	)
	if err != nil {
		return Page{}, fmt.Errorf("update page %q: %w", slug, err)
	}

	if tags != nil {
		if err := s.setPageTags(current.ID, *tags); err != nil {
			return Page{}, err
		}
	}

	return s.PageBySlug(slug)
}

// DeletePage permanently removes a page (join rows + FTS cascade).
func (s *Store) DeletePage(slug string) error {
	res, err := s.db.Exec("DELETE FROM pages WHERE slug = ?", slug)
	if err != nil {
		return fmt.Errorf("delete page %q: %w", slug, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("page %q not found", slug)
	}
	return nil
}

// PageCountForWorkspace returns how many pages belong to a workspace by name.
// Used for workspace stats; an unknown workspace yields zero with no error.
func (s *Store) PageCountForWorkspace(workspaceSlug string) (int, error) {
	var count int
	err := s.db.Get(&count,
		"SELECT COUNT(*) FROM pages WHERE workspace_id IN (SELECT id FROM workspaces WHERE name = ?)",
		workspaceSlug,
	)
	return count, err
}

// PagesBehindIndex returns pages whose index text was produced by a derivation
// older than rev, or that were never indexed at all. The repair pass re-derives
// exactly these, so a change to extraction reaches pages that already exist.
func (s *Store) PagesBehindIndex(rev int) ([]Page, error) {
	rows, err := s.db.Query("SELECT "+pageColumns+" FROM pages WHERE index_rev <> ? ORDER BY id", rev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPages(rows)
}

// ReindexPage replaces a page's index text and records the derivation that
// produced it, leaving metadata and updated_at alone: re-deriving text is a
// repair, not an edit, so it must not reorder the library.
func (s *Store) ReindexPage(slug, bodyText string, rev int) error {
	res, err := s.db.Exec("UPDATE pages SET body_text = ?, index_rev = ? WHERE slug = ?", bodyText, rev, slug)
	if err != nil {
		return fmt.Errorf("reindex page %q: %w", slug, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("page %q not found", slug)
	}
	return nil
}

// SetPageIndexRev records which derivation produced a page's index text. It
// marks the page done, not the text correct: a page whose file could not be
// re-read keeps its previous text and still advances, so a repair pass cannot
// loop on it.
func (s *Store) SetPageIndexRev(slug string, rev int) error {
	_, err := s.db.Exec("UPDATE pages SET index_rev = ? WHERE slug = ?", rev, slug)
	if err != nil {
		return fmt.Errorf("record index revision for %q: %w", slug, err)
	}
	return nil
}

// MarkAllPagesBehindIndex moves every page behind rev without touching its
// text, so the next repair pass re-derives the whole library. The text is only
// replaced by a successful re-derivation.
func (s *Store) MarkAllPagesBehindIndex() error {
	_, err := s.db.Exec("UPDATE pages SET index_rev = 0")
	if err != nil {
		return fmt.Errorf("mark every page for reindex: %w", err)
	}
	return nil
}

// PagesCountByWorkspace returns workspace name → page count, for sidebar counts.
func (s *Store) PagesCountByWorkspace() (map[string]int, error) {
	rows, err := s.db.Query(
		"SELECT w.name, COUNT(p.id) FROM workspaces w LEFT JOIN pages p ON p.workspace_id = w.id GROUP BY w.id",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, rows.Err()
}

// PagesCountByTag returns tag name → page count, for sidebar counts.
func (s *Store) PagesCountByTag() (map[string]int, error) {
	rows, err := s.db.Query(
		"SELECT t.name, COUNT(pt.page_id) FROM tags t LEFT JOIN page_tags pt ON pt.tag_id = t.id GROUP BY t.id",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, rows.Err()
}

// setPageTags replaces the tag association set for a page. Each name must
// already exist as a Tag — the agent creates tags deliberately with a
// description (create-first rule). Detaching a tag does NOT delete the Tag; it
// only severs the association.
func (s *Store) setPageTags(pageID int64, tagNames []string) error {
	if _, err := s.db.Exec("DELETE FROM page_tags WHERE page_id = ?", pageID); err != nil {
		return fmt.Errorf("clear page tags: %w", err)
	}
	for _, name := range tagNames {
		if strings.TrimSpace(name) == "" {
			continue
		}
		tag, err := s.TagByName(name)
		if err != nil {
			return fmt.Errorf("tag %q does not exist — create it first with 'harbor tag create %q --description ...'",
				name, name)
		}
		if _, err := s.db.Exec(
			"INSERT OR IGNORE INTO page_tags (page_id, tag_id) VALUES (?, ?)",
			pageID, tag.ID,
		); err != nil {
			return fmt.Errorf("attach tag %q: %w", name, err)
		}
	}
	return nil
}

// TagsForPage returns the tags attached to a page by slug, ordered by name.
func (s *Store) TagsForPage(slug string) ([]Tag, error) {
	rows, err := s.db.Query(
		"SELECT t.id, t.name, t.description, t.created_at, t.updated_at FROM tags t "+
			"JOIN page_tags pt ON pt.tag_id = t.id "+
			"JOIN pages p ON p.id = pt.page_id "+
			"WHERE p.slug = ? ORDER BY t.name ASC",
		slug,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTags(rows)
}
