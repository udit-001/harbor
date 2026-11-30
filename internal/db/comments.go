package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Comments domain. Comments are anchored human feedback on a page — the human
// side of the feedback loop. They live in the DB and never mutate the page
// file. The store sits on the Store seam directly (like pages); page scoping is
// resolved by slug and carried as page_id. The list surface returns
// CommentView (comment + page slug) so the CLI and the derived open-feedback
// state never resolve a raw page_id.

const commentColumns = `c.id, c.page_id, c.anchor, c.quote, c.type, c.body, c.status, c.created_at, COALESCE(c.resolved_at, ''), c.anchors, COALESCE(c.reply_to, 0), c.updated_at`

const commentViewColumns = commentColumns + `, p.slug`

func scanComment(row interface{ Scan(...any) error }) (Comment, error) {
	var c Comment
	var resolved, anchorsJSON string
	var replyTo int64
	err := row.Scan(
		&c.ID, &c.PageID, &c.Anchor, &c.Quote, &c.Type, &c.Body, &c.Status,
		&c.CreatedAt, &resolved, &anchorsJSON, &replyTo, &c.UpdatedAt,
	)
	if resolved != "" {
		c.ResolvedAt = &resolved
	}
	if replyTo != 0 {
		c.ReplyTo = &replyTo
	}
	if anchorsJSON != "" {
		_ = json.Unmarshal([]byte(anchorsJSON), &c.Anchors)
	}
	return c, err
}

func scanCommentView(row interface{ Scan(...any) error }) (CommentView, error) {
	var v CommentView
	var resolved, anchorsJSON string
	var replyTo int64
	err := row.Scan(
		&v.ID, &v.PageID, &v.Anchor, &v.Quote, &v.Type, &v.Body, &v.Status,
		&v.CreatedAt, &resolved, &anchorsJSON, &replyTo, &v.UpdatedAt, &v.PageSlug,
	)
	if resolved != "" {
		v.ResolvedAt = &resolved
	}
	if replyTo != 0 {
		v.ReplyTo = &replyTo
	}
	if anchorsJSON != "" {
		_ = json.Unmarshal([]byte(anchorsJSON), &v.Anchors)
	}
	return v, err
}

func scanCommentViews(rows RowScanner) ([]CommentView, error) {
	return scanRows(rows, "comment", scanCommentView)
}

const changeColumns = `id, page_id, COALESCE(comment_id, 0), change_id, title, description, created_at`

func scanChange(row interface{ Scan(...any) error }) (Change, error) {
	var ch Change
	var commentID int64
	err := row.Scan(&ch.ID, &ch.PageID, &commentID, &ch.ChangeID, &ch.Title, &ch.Description, &ch.CreatedAt)
	if commentID != 0 {
		ch.CommentID = &commentID
	}
	return ch, err
}

func scanChanges(rows RowScanner) ([]Change, error) {
	return scanRows(rows, "change", scanChange)
}

// normalizeCommentStatus coerces an optional status to a valid value: empty
// becomes open; anything else must be a real status or it errors.
func normalizeCommentStatus(status string) (string, error) {
	switch status {
	case "":
		return CommentStatusOpen, nil
	case CommentStatusOpen, CommentStatusInProgress, CommentStatusDone:
		return status, nil
	default:
		return "", fmt.Errorf("comment status must be one of: open, in-progress, done (got %q)", status)
	}
}

// CommentFilter narrows ListComments. All fields are optional: zero values mean
// "no filter". PageSlug filters to comments on that page by slug.
type CommentFilter struct {
	PageSlug string // "" = all pages
	Status   string // "" = all statuses
}

// normalizeAnchors validates a comment's anchor list, defaulting an empty list
// to a whole-document anchor. It also derives the legacy single-anchor display
// columns (type/anchor/quote) from the first anchor so old readers keep working.
func normalizeAnchors(anchors []Anchor) (out []Anchor, typ, anchor, quote string, err error) {
	if len(anchors) == 0 {
		anchors = []Anchor{{Kind: AnchorKindDocument}}
	}
	for i := range anchors {
		// Canonicalize an empty or legacy kind onto the canonical vocabulary
		// (general→document, selection→text, element→element).
		k := anchors[i].Kind
		switch k {
		case "", CommentTypeGeneral:
			k = AnchorKindDocument
		case CommentTypeSelection:
			k = AnchorKindText
		case CommentTypeElement:
			k = AnchorKindElement
		}
		if k != AnchorKindText && k != AnchorKindElement && k != AnchorKindDocument {
			return nil, "", "", "", fmt.Errorf("anchor kind must be one of: text, element, document (got %q)", anchors[i].Kind)
		}
		anchors[i].Kind = k
	}
	a := anchors[0]
	switch a.Kind {
	case AnchorKindText:
		typ, anchor, quote = CommentTypeSelection, a.Path, a.Quote
	case AnchorKindElement:
		typ, anchor, quote = CommentTypeElement, a.Path, a.Quote
	default:
		typ, anchor, quote = CommentTypeGeneral, a.Path, a.Quote
	}
	return anchors, typ, anchor, quote, nil
}

// CreateCommentAnchors creates a comment on a page by slug with a multi-anchor
// list and an optional reply-to link (HARB-29). body is the actual feedback;
// the legacy anchor/quote/type columns are derived from the first anchor.
func (s *Store) CreateCommentAnchors(pageSlug, body string, anchors []Anchor, replyTo int64) (CommentView, error) {
	page, err := s.PageBySlug(pageSlug)
	if err != nil {
		return CommentView{}, fmt.Errorf("comment: %w", err)
	}
	if strings.TrimSpace(body) == "" {
		return CommentView{}, fmt.Errorf("comment body must not be empty")
	}
	anchors, typ, anchor, quote, err := normalizeAnchors(anchors)
	if err != nil {
		return CommentView{}, err
	}
	anchorsJSON, err := json.Marshal(anchors)
	if err != nil {
		return CommentView{}, fmt.Errorf("encode anchors: %w", err)
	}

	var replyRef any
	if replyTo != 0 {
		parent, err := s.CommentByID(replyTo)
		if err != nil {
			return CommentView{}, err
		}
		if parent.PageID != page.ID {
			return CommentView{}, fmt.Errorf("comment %d does not belong to page %q", replyTo, pageSlug)
		}
		replyRef = replyTo
	}

	now := nowTimestamp()
	res, err := s.db.Exec(
		`INSERT INTO comments (page_id, anchor, quote, type, body, status, anchors, reply_to, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		page.ID, anchor, quote, typ, body, CommentStatusOpen, string(anchorsJSON), replyRef, now, now,
	)
	if err != nil {
		return CommentView{}, fmt.Errorf("insert comment: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return CommentView{}, err
	}
	return s.CommentByID(id)
}

// CreateComment is the legacy single-anchor convenience that builds one Anchor
// from the old (type, anchor, quote) params. Kept as a shim so CLI + existing
// tests stay green; the multi-anchor path is CreateCommentAnchors.
func (s *Store) CreateComment(pageSlug, anchor, quote, typ, body string) (CommentView, error) {
	return s.CreateCommentAnchors(pageSlug, body, []Anchor{{Kind: typ, Path: anchor, Quote: quote}}, 0)
}

// CommentPatch is a partial edit: a nil field is left exactly as stored. It
// exists so "change the body, keep the anchors" is expressible — a body+anchors
// pair cannot say that, and a caller passing nil anchors silently resets them
// to a whole-page anchor.
type CommentPatch struct {
	Body    *string
	Anchors []Anchor // nil keeps the stored list; an empty list means whole page
	Status  *string
}

// PatchComment applies a partial edit as one statement. Everything is
// validated before anything is written, so a patch with one bad field leaves
// the comment untouched. Editing the body or the anchors of a comment that is
// no longer open is refused (HARB-20); a status transition is allowed from any
// state.
func (s *Store) PatchComment(id int64, patch CommentPatch) (CommentView, error) {
	if patch.Body == nil && patch.Anchors == nil && patch.Status == nil {
		return CommentView{}, fmt.Errorf("nothing to update")
	}
	current, err := s.CommentByID(id)
	if err != nil {
		return CommentView{}, err
	}
	if (patch.Body != nil || patch.Anchors != nil) && current.Status != CommentStatusOpen {
		return CommentView{}, fmt.Errorf("comment %d is %q; only open comments can be edited", id, current.Status)
	}

	sets := make([]string, 0, 6)
	args := make([]any, 0, 8)

	if patch.Body != nil {
		if strings.TrimSpace(*patch.Body) == "" {
			return CommentView{}, fmt.Errorf("comment body must not be empty")
		}
		sets = append(sets, "body = ?")
		args = append(args, *patch.Body)
	}

	if patch.Anchors != nil {
		anchors, typ, anchor, quote, aerr := normalizeAnchors(patch.Anchors)
		if aerr != nil {
			return CommentView{}, aerr
		}
		anchorsJSON, jerr := json.Marshal(anchors)
		if jerr != nil {
			return CommentView{}, fmt.Errorf("encode anchors: %w", jerr)
		}
		sets = append(sets, "anchors = ?", "anchor = ?", "quote = ?", "type = ?")
		args = append(args, string(anchorsJSON), anchor, quote, typ)
	}

	if patch.Status != nil {
		status, serr := normalizeCommentStatus(*patch.Status)
		if serr != nil {
			return CommentView{}, serr
		}
		// resolved_at is set exactly when the comment is done: reopening clears
		// it, so a row never claims to be open and resolved at once.
		var resolved any
		if status == CommentStatusDone {
			resolved = nowTimestamp()
		}
		sets = append(sets, "status = ?", "resolved_at = ?")
		args = append(args, status, resolved)
	}

	sets = append(sets, "updated_at = ?")
	args = append(args, nowTimestamp())

	// The open check above is a read; this makes it hold at write time too, so a
	// comment closed by a concurrent request is not rewritten behind HARB-20.
	where, whereArgs := "id = ?", []any{id}
	if patch.Body != nil || patch.Anchors != nil {
		where, whereArgs = "id = ? AND status = ?", []any{id, CommentStatusOpen}
	}
	res, err := s.db.Exec("UPDATE comments SET "+strings.Join(sets, ", ")+" WHERE "+where, append(args, whereArgs...)...)
	if err != nil {
		return CommentView{}, fmt.Errorf("update comment %d: %w", id, err)
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		return CommentView{}, fmt.Errorf("comment %d was closed by another request; only open comments can be edited", id)
	}
	return s.CommentByID(id)
}

// CommentByID returns a single comment view by id.
func (s *Store) CommentByID(id int64) (CommentView, error) {
	row := s.db.QueryRow(
		"SELECT "+commentViewColumns+" FROM comments c JOIN pages p ON p.id = c.page_id WHERE c.id = ?",
		id,
	)
	v, err := scanCommentView(row)
	if err != nil {
		return CommentView{}, fmt.Errorf("comment %d not found: %w", id, err)
	}
	return v, nil
}

// ListComments lists comment views, optionally filtered by page slug and
// status. Results are ordered oldest-first (stable thread order).
func (s *Store) ListComments(filter CommentFilter) ([]CommentView, error) {
	q := "SELECT " + commentViewColumns + " FROM comments c JOIN pages p ON p.id = c.page_id"
	var args []any
	var where []string

	if filter.PageSlug != "" {
		where = append(where, "p.slug = ?")
		args = append(args, filter.PageSlug)
	}
	if filter.Status != "" {
		where = append(where, "c.status = ?")
		args = append(args, filter.Status)
	}

	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY c.created_at DESC, c.id DESC"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCommentViews(rows)
}

// OpenCommentCounts returns page slug → number of open comments, the input to
// the derived open-feedback state (Library rows + page chrome). Derived at read
// time from the comments queue — no persisted "has feedback" flag exists.
func (s *Store) OpenCommentCounts() (map[string]int, error) {
	rows, err := s.db.Query(
		`SELECT p.slug, COUNT(c.id) FROM pages p
		 JOIN comments c ON c.page_id = p.id
		 WHERE c.status = ? GROUP BY p.id`,
		CommentStatusOpen,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var slug string
		var n int
		if err := rows.Scan(&slug, &n); err != nil {
			return nil, err
		}
		out[slug] = n
	}
	return out, rows.Err()
}

// UpdateCommentStatus transitions a comment's lifecycle state
// (open → in-progress → done). Setting done records resolved_at. Returns the
// updated view. It is the status-only form of PatchComment, so both go through
// one write path.
func (s *Store) UpdateCommentStatus(id int64, status string) (CommentView, error) {
	return s.PatchComment(id, CommentPatch{Status: &status})
}

// CloseComment resolves a comment (status → done).
func (s *Store) CloseComment(id int64) (CommentView, error) {
	return s.UpdateCommentStatus(id, CommentStatusDone)
}

// CreateChange records an agent edit tied to a page and, optionally, a comment.
// ChangeID matches a data-cf-change marker embedded in the page HTML.
func (s *Store) CreateChange(pageSlug, changeID string, commentID int64, title, description string) (Change, error) {
	page, err := s.PageBySlug(pageSlug)
	if err != nil {
		return Change{}, fmt.Errorf("change: %w", err)
	}
	if strings.TrimSpace(changeID) == "" {
		return Change{}, fmt.Errorf("change_id must not be empty")
	}

	var commentRef any
	if commentID != 0 {
		c, err := s.CommentByID(commentID)
		if err != nil {
			return Change{}, err
		}
		if c.PageID != page.ID {
			return Change{}, fmt.Errorf("comment %d does not belong to page %q", commentID, pageSlug)
		}
		commentRef = commentID
	}

	res, err := s.db.Exec(
		`INSERT INTO changes (page_id, comment_id, change_id, title, description, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		page.ID, commentRef, changeID, title, description, nowTimestamp(),
	)
	if err != nil {
		return Change{}, fmt.Errorf("insert change: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Change{}, err
	}
	return s.ChangeByID(id)
}

// ChangeByID returns a single change by id.
func (s *Store) ChangeByID(id int64) (Change, error) {
	row := s.db.QueryRow("SELECT "+changeColumns+" FROM changes WHERE id = ?", id)
	ch, err := scanChange(row)
	if err != nil {
		return Change{}, fmt.Errorf("change %d not found: %w", id, err)
	}
	return ch, nil
}

// ListChanges lists change records for a page by slug (all), or for a single
// comment when commentID is non-zero.
func (s *Store) ListChanges(pageSlug string, commentID int64) ([]Change, error) {
	q := "SELECT " + changeColumns + " FROM changes WHERE page_id IN (SELECT id FROM pages WHERE slug = ?)"
	var args []any = []any{pageSlug}
	if commentID != 0 {
		q += " AND comment_id = ?"
		args = append(args, commentID)
	}
	q += " ORDER BY created_at ASC, id ASC"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanChanges(rows)
}
