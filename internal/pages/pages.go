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
//
// Every write also stamps extract.IndexRev on the row, and RepairIndex re-derives
// the text of pages stamped with an older one. A page therefore knows how old its
// index text is, which is what lets a change to extraction reach a library that
// already exists.
package pages

import (
	"fmt"
	"os"
	"strings"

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

// Create imports a new page. Title is the display label. Slug is the optional
// library-wide handle: when empty it is derived from Title. Either way the
// resolved slug is unique across all workspaces. Format is a resolved artifact
// format, Data is the file content, and Source is its origin (provenance, and
// where PDF text is read from). Tags must already exist.
type Create struct {
	Workspace   db.Workspace
	Slug        string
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
// Content replaces the served file and re-indexes its body text. Format changes
// the page's format; without Content it reclassifies the stored bytes. The slug
// never changes.
type Update struct {
	Slug        string
	Title       *string
	Description *string
	Context     *string
	Status      *string
	Format      *string
	Tags        *[]string
	Content     *Content
}

// Content is a replacement file: its bytes and their origin. The format comes
// from Update.Format, or the page's current format when Format is nil.
type Content struct {
	Source string
	Data   []byte
}

// Repair is what one repair pass did, page by page.
type Repair struct {
	Pages []RepairPage
}

// RepairPage is one page's outcome: Chars is the length of the index text after
// the pass, and Err is nil when that text was re-derived. A page with an error
// keeps the text it had, because its file could not be re-read.
type RepairPage struct {
	Slug  string
	Chars int
	Err   error
}

// Reindexed counts the pages whose text was re-derived.
func (r Repair) Reindexed() int {
	n := 0
	for _, p := range r.Pages {
		if p.Err == nil {
			n++
		}
	}
	return n
}

// Skipped counts the pages that kept the text they had.
func (r Repair) Skipped() int { return len(r.Pages) - r.Reindexed() }

func resolveSlug(explicit, title string) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("page title is required")
	}
	raw := explicit
	if raw == "" {
		raw = title
	}
	slug := db.Slugify(raw)
	if slug == "" {
		if explicit != "" {
			return "", fmt.Errorf("page slug must contain at least one letter or number (got %q)", explicit)
		}
		return "", fmt.Errorf("page title must produce a slug (got %q); pass an explicit slug", title)
	}
	return slug, nil
}

// Create writes a new page: file and row, or nothing at all.
func (w *Writer) Create(in Create) (db.Page, error) {
	slug, err := resolveSlug(in.Slug, in.Title)
	if err != nil {
		return db.Page{}, err
	}

	// Extraction reads the caller's bytes, so it runs before staging: a file
	// harbor cannot read never reaches the store.
	inferred := extract.ArtifactFormat(in.Source, "")
	bodyText, err := extract.ArtifactBodyText(in.Source, in.Format, inferred, in.Data)
	if err != nil {
		return db.Page{}, err
	}
	staged, err := artifacts.Stage(w.dataDir, in.Workspace.Name, slug, in.Format, in.Data)
	if err != nil {
		return db.Page{}, err
	}

	return w.write(staged, in.Workspace.Name, slug, in.Format,
		func(tx *db.Store) (db.Page, error) {
			return tx.CreatePage(in.Workspace.ID, slug, in.Title, in.Description,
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

	targetFormat := current.Format
	if in.Format != nil {
		if !extract.ValidArtifactFormat(*in.Format) {
			return db.Page{}, fmt.Errorf("invalid artifact format %q (valid: %s)",
				*in.Format, strings.Join(extract.AllArtifactFormats, ", "))
		}
		targetFormat = *in.Format
	}

	var bodyText *string
	staged := ""
	formatChanged := targetFormat != current.Format
	if in.Content != nil || formatChanged {
		var data []byte
		var source string
		baseFormat := current.Format
		if in.Content != nil {
			data = in.Content.Data
			source = in.Content.Source
			baseFormat = extract.ArtifactFormat(source, "")
		} else {
			source = artifacts.Path(w.dataDir, ws.Name, current.Slug, current.Format)
			data, err = os.ReadFile(source)
			if err != nil {
				return db.Page{}, fmt.Errorf("read stored page: %w", err)
			}
		}
		bt, err := extract.ArtifactBodyText(source, targetFormat, baseFormat, data)
		if err != nil {
			return db.Page{}, err
		}
		bodyText = &bt
		if staged, err = artifacts.Stage(w.dataDir, ws.Name, current.Slug, targetFormat, data); err != nil {
			return db.Page{}, err
		}
	}

	undo := func() error {
		names := make([]string, len(previousTags))
		for i, t := range previousTags {
			names[i] = t.Name
		}
		return w.store.Tx(func(tx *db.Store) error {
			if _, err := tx.UpdatePage(in.Slug, &current.Title, &current.Description,
				&current.Context, &current.Status, &current.Format, nil, &current.BodyText, &names); err != nil {
				return err
			}
			// The rolled-back text is no longer known to be current, so the next
			// repair pass re-derives it.
			return tx.SetPageIndexRev(in.Slug, 0)
		})
	}

	var format *string
	if in.Format != nil {
		format = &targetFormat
	}
	page, err := w.write(staged, ws.Name, current.Slug, targetFormat,
		func(tx *db.Store) (db.Page, error) {
			return tx.UpdatePage(in.Slug, in.Title, in.Description, in.Context,
				in.Status, format, nil, bodyText, in.Tags)
		},
		undo,
	)
	if err != nil {
		return db.Page{}, err
	}
	if targetFormat != current.Format {
		_ = os.Remove(artifacts.Path(w.dataDir, ws.Name, current.Slug, current.Format))
	}
	return page, nil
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
	bodyText, err := extract.ArtifactBodyText(path, current.Format, current.Format, data)
	if err != nil {
		return 0, err
	}
	if err := w.store.ReindexPage(slug, bodyText, extract.IndexRev); err != nil {
		return 0, err
	}
	return len(bodyText), nil
}

// RepairIndex re-derives the index text of every page whose text came from an
// older derivation. It is the upgrade path for extraction: a fix to how page
// text is derived reaches the pages that already exist, without a manual
// rebuild and without a serving gap.
//
// A page whose file cannot be re-read keeps the text it had and is reported, so
// a pass can be re-run: each page is one file read and one row update, and a
// second pass over a repaired library does nothing.
func (w *Writer) RepairIndex() (Repair, error) {
	behind, err := w.store.PagesBehindIndex(extract.IndexRev)
	if err != nil {
		return Repair{}, err
	}

	repair := Repair{Pages: make([]RepairPage, 0, len(behind))}
	for _, p := range behind {
		chars, err := w.Reindex(p.Slug)
		if err != nil {
			// Advance the page anyway: its text stays as it is, and a pass that
			// left it behind would retry the same unreadable file forever.
			if stampErr := w.store.SetPageIndexRev(p.Slug, extract.IndexRev); stampErr != nil {
				return repair, stampErr
			}
			repair.Pages = append(repair.Pages, RepairPage{Slug: p.Slug, Err: err})
			continue
		}
		repair.Pages = append(repair.Pages, RepairPage{Slug: p.Slug, Chars: chars})
	}
	return repair, nil
}

// write is the one place the page-write order exists. The caller has staged the
// bytes; apply performs the database half inside one transaction, and the file
// is published last. undo restores the database when publish fails.
//
// Every page write stamps the extraction revision it indexed at, so no caller
// can produce a page whose text is newer than the revision recorded for it.
func (w *Writer) write(staged, workspace, slug, format string, apply func(*db.Store) (db.Page, error), undo func() error) (db.Page, error) {
	defer os.Remove(staged) // no-op once publish has renamed the file away

	var page db.Page
	err := w.store.Tx(func(tx *db.Store) error {
		p, applyErr := apply(tx)
		if applyErr != nil {
			return applyErr
		}
		page = p
		return tx.SetPageIndexRev(p.Slug, extract.IndexRev)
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
