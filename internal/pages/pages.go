// Package pages owns the page write.
//
// A page is two things that have to agree: the file harbor serves, and the row
// plus tags that name and index it. This package is the only code that writes
// both, and it writes them in one order:
//
//	extract  body text is derived from the incoming bytes, before any write
//	stage    the bytes land in a temp file beside the served path
//	commit   the row and its tags commit together in one transaction
//	publish  the temp file is renamed onto the served path, last
//
// A failure before publish leaves the previous page untouched. A failure at
// publish rolls the committed row back, so the served file and the index
// cannot disagree. internal/artifacts owns the path layout and the two file
// primitives; this package owns their order against the database.
package pages

import (
	"fmt"
	"os"

	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/extract"
)

// Writer performs page writes against one store and one managed data dir.
type Writer struct {
	store   *db.Store
	dataDir string
}

// NewWriter binds a writer to the store that holds the rows and the data dir
// that holds the managed files.
func NewWriter(store *db.Store, dataDir string) *Writer {
	return &Writer{store: store, dataDir: dataDir}
}

// Create imports a new page. Title drives the slug, which is unique across all
// workspaces. Format is a resolved artifact format, Data is the file content,
// and Source is its origin (provenance, and where PDF text is read from).
// Tags must already exist.
type Create struct {
	Workspace   db.Workspace
	Title       string
	Description string
	Context     string
	Status      string
	Source      string
	Format      string
	Data        []byte
	Tags        []string
}

// Update changes one page by its stable slug. A nil field is left unchanged.
// Content, when set, replaces the served file and re-indexes its body text;
// the slug and the format never change.
type Update struct {
	Slug        string
	Title       *string
	Description *string
	Context     *string
	Status      *string
	Tags        *[]string
	Content     *Content
}

// Content is a replacement file: its bytes, their origin, and the resolved
// artifact format, which must match the page's format.
type Content struct {
	Source string
	Format string
	Data   []byte
}

// Create writes a new page: file and row, or nothing at all.
func (w *Writer) Create(in Create) (db.Page, error) {
	slug := db.Slugify(in.Title)
	if slug == "" {
		return db.Page{}, fmt.Errorf("page title must produce a slug (got %q)", in.Title)
	}

	// Extraction reads the caller's bytes, so it runs before staging: a file
	// harbor cannot read never reaches the store.
	bodyText := extract.ArtifactBodyText(in.Source, in.Format, in.Data)
	staged, err := artifacts.Stage(w.dataDir, in.Workspace.Name, slug, in.Format, in.Data)
	if err != nil {
		return db.Page{}, err
	}

	return w.write(staged, in.Workspace.Name, slug, in.Format,
		func(tx *db.Store) (db.Page, error) {
			return tx.CreatePage(in.Workspace.ID, in.Title, in.Description,
				in.Context, in.Status, in.Format, in.Source, bodyText, in.Tags)
		},
		func() error { return w.store.DeletePage(slug) },
	)
}

// Update writes an existing page, leaving it untouched on any failure.
func (w *Writer) Update(in Update) (db.Page, error) {
	current, err := w.store.PageBySlug(in.Slug)
	if err != nil {
		return db.Page{}, err
	}
	ws, err := w.store.GetWorkspace(current.WorkspaceID)
	if err != nil {
		return db.Page{}, fmt.Errorf("resolve page workspace: %w", err)
	}
	previousTags, err := w.store.TagsForPage(in.Slug)
	if err != nil {
		return db.Page{}, err
	}

	var bodyText *string
	staged := ""
	if in.Content != nil {
		if in.Content.Format != current.Format {
			return db.Page{}, fmt.Errorf("replacement file %q is %q but page %q is %q — provide a file in the page's format",
				in.Content.Source, in.Content.Format, in.Slug, current.Format)
		}
		bt := extract.ArtifactBodyText(in.Content.Source, current.Format, in.Content.Data)
		bodyText = &bt
		if staged, err = artifacts.Stage(w.dataDir, ws.Name, current.Slug, current.Format, in.Content.Data); err != nil {
			return db.Page{}, err
		}
	}

	undo := func() error {
		names := make([]string, len(previousTags))
		for i, t := range previousTags {
			names[i] = t.Name
		}
		return w.store.Tx(func(tx *db.Store) error {
			_, err := tx.UpdatePage(in.Slug, &current.Title, &current.Description,
				&current.Context, &current.Status, nil, nil, &current.BodyText, &names)
			return err
		})
	}

	return w.write(staged, ws.Name, current.Slug, current.Format,
		func(tx *db.Store) (db.Page, error) {
			return tx.UpdatePage(in.Slug, in.Title, in.Description, in.Context,
				in.Status, nil, nil, bodyText, in.Tags)
		},
		undo,
	)
}

// Reindex re-derives a page's body text from the file harbor serves and stores
// it. It repairs a page whose index drifted from its content, such as an import
// that could not extract text.
func (w *Writer) Reindex(slug string) (int, error) {
	current, err := w.store.PageBySlug(slug)
	if err != nil {
		return 0, err
	}
	ws, err := w.store.GetWorkspace(current.WorkspaceID)
	if err != nil {
		return 0, fmt.Errorf("resolve page workspace: %w", err)
	}
	path := artifacts.Path(w.dataDir, ws.Name, current.Slug, current.Format)
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read managed file: %w", err)
	}
	bodyText := extract.ArtifactBodyText(path, current.Format, data)
	if _, err := w.store.UpdatePage(slug, nil, nil, nil, nil, nil, nil, &bodyText, nil); err != nil {
		return 0, err
	}
	return len(bodyText), nil
}

// write is the one place the page-write order exists. The caller has staged the
// bytes; apply performs the database half inside one transaction, and the file
// is published last. undo restores the database when publish fails.
func (w *Writer) write(staged, workspace, slug, format string, apply func(*db.Store) (db.Page, error), undo func() error) (db.Page, error) {
	defer os.Remove(staged) // no-op once publish has renamed the file away

	var page db.Page
	err := w.store.Tx(func(tx *db.Store) error {
		p, applyErr := apply(tx)
		page = p
		return applyErr
	})
	if err != nil {
		return db.Page{}, err
	}
	if staged == "" {
		return page, nil
	}

	if publishErr := artifacts.Commit(w.dataDir, workspace, slug, format, staged); publishErr != nil {
		if undoErr := undo(); undoErr != nil {
			return db.Page{}, fmt.Errorf("%w, and the row rollback failed too: %v", publishErr, undoErr)
		}
		return db.Page{}, fmt.Errorf("%w — the page is unchanged", publishErr)
	}
	return page, nil
}
