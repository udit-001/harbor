package pages

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/workspaces"
)

// newWriter opens a temp store and a temp data dir, the two things a Writer
// writes to. Real SQLite and a real directory: the faults under test are about
// the order those two take.
func newWriter(t *testing.T) (*Writer, *db.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "harbor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	dataDir := filepath.Join(dir, "data")
	return NewWriter(store, dataDir), store, dataDir
}

func seedWorkspace(t *testing.T, store *db.Store, name string) db.Workspace {
	t.Helper()
	ws, err := workspaces.New(store, t.TempDir()).Create(workspaces.Create{
		DisplayName: name,
		Dir:         filepath.Join(t.TempDir(), name),
	})
	if err != nil {
		t.Fatalf("create workspace %q: %v", name, err)
	}
	return ws
}

func html(body string) []byte {
	return []byte("<html><body><p>" + body + "</p></body></html>")
}

func servedFile(t *testing.T, dataDir, workspace, slug, format string) string {
	t.Helper()
	data, err := os.ReadFile(artifacts.Path(dataDir, workspace, slug, format))
	if err != nil {
		t.Fatalf("read served file: %v", err)
	}
	return string(data)
}

func TestCreateWritesFileRowAndTags(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := store.CreateTag("chart", "visualisations"); err != nil {
		t.Fatalf("create tag: %v", err)
	}

	page, err := w.Create(Create{
		Workspace: ws, Title: "totals chart", Description: "monthly totals",
		Source: "/src/totals.html", Format: "html", Data: html("total body"),
		Tags: []string{"chart"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if got := servedFile(t, dataDir, "ws", page.Slug, "html"); !strings.Contains(got, "total body") {
		t.Fatalf("served file missing content: %q", got)
	}
	stored, err := store.PageBySlug(page.Slug)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if stored.Description != "monthly totals" || !strings.Contains(stored.BodyText, "total body") {
		t.Fatalf("row = %+v, want description and indexed body", stored)
	}
	tags, err := store.TagsForPage(page.Slug)
	if err != nil || len(tags) != 1 || tags[0].Name != "chart" {
		t.Fatalf("tags = %+v (%v), want [chart]", tags, err)
	}
}

// A title's slug is unique across workspaces, so importing a second page with
// the same title must not touch the page that already owns the slug.
func TestCreateSlugClashLeavesTheExistingPageAlone(t *testing.T) {
	w, store, dataDir := newWriter(t)
	first := seedWorkspace(t, store, "first")
	second := seedWorkspace(t, store, "second")

	if _, err := w.Create(Create{
		Workspace: first, Title: "totals chart", Source: "/src/a.html", Format: "html", Data: html("alpha original"),
	}); err != nil {
		t.Fatalf("first create: %v", err)
	}

	_, err := w.Create(Create{
		Workspace: second, Title: "totals chart", Source: "/src/b.html", Format: "html", Data: html("omega clobber"),
	})
	var taken *db.SlugTakenError
	if !errors.As(err, &taken) {
		t.Fatalf("second create error = %v, want a SlugTakenError", err)
	}
	if taken.Slug != "totals-chart" {
		t.Fatalf("SlugTakenError.Slug = %q, want totals-chart", taken.Slug)
	}

	if got := servedFile(t, dataDir, "first", "totals-chart", "html"); !strings.Contains(got, "alpha original") {
		t.Fatalf("served file was replaced by the rejected import: %q", got)
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "second", "totals-chart", "html")); !os.IsNotExist(err) {
		t.Fatalf("rejected import left a file in the second workspace: %v", err)
	}
	page, err := store.PageBySlug("totals-chart")
	if err != nil || page.WorkspaceID != first.ID {
		t.Fatalf("row = %+v (%v), want the first workspace's page", page, err)
	}
	found, err := store.ListPages(db.PageFilter{Query: "alpha"})
	if err != nil || len(found) != 1 {
		t.Fatalf("search for the original body = %d hits (%v), want 1", len(found), err)
	}
}

func TestCreateUnknownTagWritesNothing(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	_, err := w.Create(Create{
		Workspace: ws, Title: "tagged page", Source: "/src/a.html", Format: "html",
		Data: html("body"), Tags: []string{"nope"},
	})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("create with unknown tag error = %v, want a tag error", err)
	}

	if _, err := store.PageBySlug("tagged-page"); err == nil {
		t.Fatal("rejected import left a row behind")
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", "tagged-page", "html")); !os.IsNotExist(err) {
		t.Fatalf("rejected import left a served file behind: %v", err)
	}
}

func TestUpdateUnknownTagLeavesPageIntact(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := store.CreateTag("keepme", "kept"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	if _, err := w.Create(Create{
		Workspace: ws, Title: "tagged page", Source: "/src/a.html", Format: "html",
		Data: html("old body"), Tags: []string{"keepme"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	bad := []string{"nope"}
	_, err := w.Update(Update{
		Slug:    "tagged-page",
		Tags:    &bad,
		Content: &Content{Source: "/src/new.html", Format: "html", Data: html("new body")},
	})
	if err == nil {
		t.Fatal("update with an unknown tag succeeded")
	}

	if got := servedFile(t, dataDir, "ws", "tagged-page", "html"); !strings.Contains(got, "old body") {
		t.Fatalf("failed update published new content: %q", got)
	}
	page, err := store.PageBySlug("tagged-page")
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if strings.Contains(page.BodyText, "new body") {
		t.Fatalf("failed update saved the new index text: %q", page.BodyText)
	}
	tags, err := store.TagsForPage("tagged-page")
	if err != nil || len(tags) != 1 || tags[0].Name != "keepme" {
		t.Fatalf("failed update changed tags to %+v (%v), want [keepme]", tags, err)
	}
}

// The served file is published last, so a publish failure rolls the row back
// rather than leaving the index ahead of the file.
func TestUpdatePublishFailureRollsTheRowBack(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := w.Create(Create{
		Workspace: ws, Title: "chart", Description: "before", Source: "/src/a.html",
		Format: "html", Data: html("old body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Block the rename: a directory cannot be replaced by os.Rename.
	target := artifacts.Path(dataDir, "ws", "chart", "html")
	if err := os.Remove(target); err != nil {
		t.Fatalf("remove served file: %v", err)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("block served path: %v", err)
	}

	desc := "after"
	_, err := w.Update(Update{
		Slug: "chart", Description: &desc,
		Content: &Content{Source: "/src/b.html", Format: "html", Data: html("new body")},
	})
	if err == nil {
		t.Fatal("update succeeded despite an unwritable served path")
	}

	page, rerr := store.PageBySlug("chart")
	if rerr != nil {
		t.Fatalf("read row: %v", rerr)
	}
	if page.Description != "before" || strings.Contains(page.BodyText, "new body") {
		t.Fatalf("publish failure left the row ahead of the file: %+v", page)
	}
}

func TestUpdateRejectsFormatChange(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := w.Create(Create{
		Workspace: ws, Title: "doc", Source: "/src/doc.html", Format: "html", Data: html("body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	_, err := w.Update(Update{
		Slug:    "doc",
		Content: &Content{Source: "/src/doc.md", Format: "markdown", Data: []byte("# body")},
	})
	if err == nil || !strings.Contains(err.Error(), "markdown") {
		t.Fatalf("format-changing update error = %v, want a format error", err)
	}
	if got := servedFile(t, dataDir, "ws", "doc", "html"); !strings.Contains(got, "body") {
		t.Fatalf("rejected update changed the served file: %q", got)
	}
}

func TestUpdateReplacesContentAndTags(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	for _, name := range []string{"before", "after"} {
		if _, err := store.CreateTag(name, name); err != nil {
			t.Fatalf("create tag %q: %v", name, err)
		}
	}
	if _, err := w.Create(Create{
		Workspace: ws, Title: "chart", Source: "/src/a.html", Format: "html",
		Data: html("old body"), Tags: []string{"before"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	after := []string{"after"}
	page, err := w.Update(Update{
		Slug:    "chart",
		Tags:    &after,
		Content: &Content{Source: "/src/b.html", Format: "html", Data: html("new body")},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	if got := servedFile(t, dataDir, "ws", "chart", "html"); !strings.Contains(got, "new body") {
		t.Fatalf("served file not replaced: %q", got)
	}
	if !strings.Contains(page.BodyText, "new body") {
		t.Fatalf("index not replaced: %q", page.BodyText)
	}
	tags, err := store.TagsForPage("chart")
	if err != nil || len(tags) != 1 || tags[0].Name != "after" {
		t.Fatalf("tags = %+v (%v), want [after]", tags, err)
	}
}

func TestReindexRewritesBodyTextFromTheServedFile(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := w.Create(Create{
		Workspace: ws, Title: "chart", Source: "/src/a.html", Format: "html", Data: html("old body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Simulate drift: the served file changed, the row did not.
	if err := os.WriteFile(artifacts.Path(dataDir, "ws", "chart", "html"), []byte("<html><body><p>edited body</p></body></html>"), 0o644); err != nil {
		t.Fatalf("edit served file: %v", err)
	}
	chars, err := w.Reindex("chart")
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if chars == 0 {
		t.Fatal("reindex reported no indexed characters")
	}
	page, err := store.PageBySlug("chart")
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if !strings.Contains(page.BodyText, "edited body") || bytes.Contains([]byte(page.BodyText), []byte("old body")) {
		t.Fatalf("body text = %q, want the served file's text", page.BodyText)
	}
}

// TestCreateIndexesExcalidrawText is the regression test for drawings that
// could not be found. Every other format contributes body text to the index;
// excalidraw had no extraction case, so the page stored an empty body and its
// labels were unsearchable.
func TestCreateIndexesExcalidrawText(t *testing.T) {
	w, store, _ := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	drawing := []byte(`{"type":"excalidraw","version":2,"elements":[{"id":"a","type":"text","text":"quarterly funnel sketch"}]}`)
	if _, err := w.Create(Create{
		Workspace: ws, Title: "whiteboard review", Source: "/src/funnel.excalidraw",
		Format: "excalidraw", Data: drawing,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	found, err := store.ListPages(db.PageFilter{Query: "sketch"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(found) != 1 || found[0].Slug != "whiteboard-review" {
		t.Fatalf("search for drawing text returned %+v, want the drawing's page", found)
	}
}

// TestRepairIndexRedrivesTextFromTheFile is the upgrade path: a page whose index
// text came from an older derivation is re-derived from the file harbor serves,
// not from the text already stored, and the repair leaves updated_at alone so a
// library is not reordered by an upgrade.
func TestRepairIndexRedrivesTextFromTheFile(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	page, err := w.Create(Create{
		Workspace: ws, Title: "totals chart", Source: "/src/totals.html",
		Format: "html", Data: html("quarterly totals"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// A derivation that produced the wrong text, then a library that predates
	// the current one.
	stale := "stale text from an older shaper"
	if _, err := store.UpdatePage(page.Slug, nil, nil, nil, nil, nil, nil, &stale, nil); err != nil {
		t.Fatalf("store stale text: %v", err)
	}
	before, _ := store.PageBySlug(page.Slug)
	if err := store.MarkAllPagesBehindIndex(); err != nil {
		t.Fatalf("mark behind: %v", err)
	}

	repair, err := w.RepairIndex()
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if repair.Reindexed() != 1 || repair.Skipped() != 0 {
		t.Fatalf("repair = %+v, want 1 reindexed", repair)
	}

	after, _ := store.PageBySlug(page.Slug)
	if !strings.Contains(after.BodyText, "quarterly totals") {
		t.Fatalf("body text = %q, want it re-derived from the served file", after.BodyText)
	}
	if after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("repair changed updated_at: %q -> %q", before.UpdatedAt, after.UpdatedAt)
	}

	// Idempotent: a repaired library has nothing behind.
	again, err := w.RepairIndex()
	if err != nil {
		t.Fatalf("second repair: %v", err)
	}
	if again.Reindexed() != 0 || len(again.Pages) != 0 {
		t.Fatalf("second repair = %+v, want no work", again)
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", page.Slug, "html")); err != nil {
		t.Fatalf("repair disturbed the served file: %v", err)
	}
}

// TestRepairIndexKeepsTextWhenTheFileIsGone pins the failure side: a page whose
// managed file cannot be read keeps the text it had, is reported once, and is
// not retried forever.
func TestRepairIndexKeepsTextWhenTheFileIsGone(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	page, err := w.Create(Create{
		Workspace: ws, Title: "totals chart", Source: "/src/totals.html",
		Format: "html", Data: html("quarterly totals"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := os.Remove(artifacts.Path(dataDir, "ws", page.Slug, "html")); err != nil {
		t.Fatalf("remove served file: %v", err)
	}
	if err := store.MarkAllPagesBehindIndex(); err != nil {
		t.Fatalf("mark behind: %v", err)
	}

	repair, err := w.RepairIndex()
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if repair.Reindexed() != 0 || repair.Skipped() != 1 || !errors.Is(repair.Pages[0].Err, fs.ErrNotExist) {
		t.Fatalf("repair = %+v, want one skip naming a missing file", repair)
	}
	kept, _ := store.PageBySlug(page.Slug)
	if !strings.Contains(kept.BodyText, "quarterly totals") {
		t.Fatalf("repair dropped the only copy of the text: %q", kept.BodyText)
	}

	again, _ := w.RepairIndex()
	if len(again.Pages) != 0 {
		t.Fatalf("unreadable page was retried: %+v", again)
	}
}
