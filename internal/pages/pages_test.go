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
	"github.com/udit-001/harbor/internal/extract"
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
	if taken.Slug != "totals-chart" || taken.Workspace != "first" {
		t.Fatalf("SlugTakenError = %+v, want slug totals-chart in first", taken)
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

func TestCreateExplicitSlugAllowsSameTitleInAnotherWorkspace(t *testing.T) {
	w, store, dataDir := newWriter(t)
	first := seedWorkspace(t, store, "first")
	second := seedWorkspace(t, store, "second")

	firstPage, err := w.Create(Create{
		Workspace: first, Title: "overview", Source: "/src/a.html", Format: "html", Data: html("first body"),
	})
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	secondPage, err := w.Create(Create{
		Workspace: second, Slug: "Second Overview", Title: "overview",
		Source: "/src/b.html", Format: "html", Data: html("second body"),
	})
	if err != nil {
		t.Fatalf("second create with explicit slug: %v", err)
	}

	if firstPage.Slug != "overview" || secondPage.Slug != "second-overview" {
		t.Fatalf("slugs = %q, %q; want overview, second-overview", firstPage.Slug, secondPage.Slug)
	}
	if firstPage.Title != "overview" || secondPage.Title != "overview" {
		t.Fatalf("titles = %q, %q; want overview, overview", firstPage.Title, secondPage.Title)
	}
	if got := servedFile(t, dataDir, "first", "overview", "html"); !strings.Contains(got, "first body") {
		t.Fatalf("first served file = %q", got)
	}
	if got := servedFile(t, dataDir, "second", "second-overview", "html"); !strings.Contains(got, "second body") {
		t.Fatalf("second served file = %q", got)
	}
}

func TestCreateRejectsExplicitSlugWithNoHandle(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	_, err := w.Create(Create{
		Workspace: ws, Slug: "---", Title: "overview",
		Source: "/src/a.html", Format: "html", Data: html("body"),
	})
	if err == nil || !strings.Contains(err.Error(), "page slug") {
		t.Fatalf("create error = %v, want an invalid page slug error", err)
	}
	if _, statErr := os.Stat(artifacts.WorkspaceDir(dataDir, "ws")); !os.IsNotExist(statErr) {
		t.Fatalf("invalid slug left a workspace dir behind: %v", statErr)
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
		Content: &Content{Source: "/src/new.html", Data: html("new body")},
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
		Content: &Content{Source: "/src/b.html", Data: html("new body")},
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

func TestUpdateChangesFormatInPlace(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := store.CreateTag("keep", "kept"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	created, err := w.Create(Create{
		Workspace: ws, Title: "doc", Source: "/src/doc.html", Format: "html",
		Data: html("old body"), Tags: []string{"keep"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	comment, err := store.CreateComment(created.Slug, "", "", "general", "check this")
	if err != nil {
		t.Fatalf("create comment: %v", err)
	}
	if _, err := store.CreateChange(created.Slug, "cf-1", comment.ID, "edit", "desc"); err != nil {
		t.Fatalf("create change: %v", err)
	}

	markdown := "markdown"
	page, err := w.Update(Update{
		Slug:    created.Slug,
		Format:  &markdown,
		Content: &Content{Source: "/src/doc.md", Data: []byte("# new body marker")},
	})
	if err != nil {
		t.Fatalf("format-changing update: %v", err)
	}

	if page.ID != created.ID || page.Slug != created.Slug {
		t.Fatalf("format change replaced the page row: %+v, want id=%d slug=%q", page, created.ID, created.Slug)
	}
	if page.Format != markdown || !strings.Contains(page.BodyText, "new body marker") {
		t.Fatalf("updated page = %+v, want markdown with new body text", page)
	}
	if got := servedFile(t, dataDir, "ws", "doc", "markdown"); !strings.Contains(got, "new body marker") {
		t.Fatalf("new format served file = %q", got)
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", "doc", "html")); !os.IsNotExist(err) {
		t.Fatalf("old format served file still exists: %v", err)
	}
	tags, err := store.TagsForPage(created.Slug)
	if err != nil || len(tags) != 1 || tags[0].Name != "keep" {
		t.Fatalf("tags = %+v (%v), want [keep]", tags, err)
	}
	comments, err := store.ListComments(db.CommentFilter{PageSlug: created.Slug})
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments = %+v (%v), want 1", comments, err)
	}
	changes, err := store.ListChanges(created.Slug, 0)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes = %+v (%v), want 1", changes, err)
	}
}

func TestUpdateFormatPublishFailureRollsBack(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	if _, err := store.CreateTag("keep", "kept"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	created, err := w.Create(Create{
		Workspace: ws, Title: "doc", Source: "/src/doc.html", Format: "html",
		Data: html("old body"), Tags: []string{"keep"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// A directory at the new path blocks os.Rename.
	if err := os.Mkdir(artifacts.Path(dataDir, "ws", created.Slug, "markdown"), 0o755); err != nil {
		t.Fatalf("block new format path: %v", err)
	}

	markdown := "markdown"
	_, err = w.Update(Update{
		Slug:    created.Slug,
		Format:  &markdown,
		Content: &Content{Source: "/src/doc.md", Data: []byte("# new body")},
	})
	if err == nil {
		t.Fatal("update succeeded despite an unwritable new format path")
	}

	page, rerr := store.PageBySlug(created.Slug)
	if rerr != nil {
		t.Fatalf("read row: %v", rerr)
	}
	if page.Format != "html" || !strings.Contains(page.BodyText, "old body") {
		t.Fatalf("rollback left new format or body in row: %+v", page)
	}
	if got := servedFile(t, dataDir, "ws", created.Slug, "html"); !strings.Contains(got, "old body") {
		t.Fatalf("rollback changed the old served file: %q", got)
	}
	tags, err := store.TagsForPage(created.Slug)
	if err != nil || len(tags) != 1 || tags[0].Name != "keep" {
		t.Fatalf("rollback changed tags to %+v (%v), want [keep]", tags, err)
	}
}

func TestUpdateFormatOnlyReclassifiesStoredBytes(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")
	body := []byte("# heading words")
	if _, err := w.Create(Create{
		Workspace: ws, Title: "notes", Source: "/src/notes.md", Format: "markdown", Data: body,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	text := "text"
	page, err := w.Update(Update{Slug: "notes", Format: &text})
	if err != nil {
		t.Fatalf("format-only update: %v", err)
	}
	if page.Format != text || !strings.Contains(page.BodyText, "heading words") {
		t.Fatalf("updated page = %+v, want text with stored body text", page)
	}
	if got := servedFile(t, dataDir, "ws", "notes", text); got != string(body) {
		t.Fatalf("reclassified file = %q, want %q", got, body)
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", "notes", "markdown")); !os.IsNotExist(err) {
		t.Fatalf("old format served file still exists: %v", err)
	}
}

func TestCreateRefusesFormatWithNoText(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	_, err := w.Create(Create{
		Workspace: ws, Title: "wrong format", Source: "/src/page.html",
		Format: "pdf", Data: html("html body"),
	})
	var noText *extract.NoTextError
	if !errors.As(err, &noText) {
		t.Fatalf("create error = %v, want *extract.NoTextError", err)
	}
	if noText.Format != "pdf" {
		t.Errorf("NoTextError.Format = %q, want pdf", noText.Format)
	}
	if _, err := store.PageBySlug("wrong-format"); err == nil {
		t.Fatal("refused import still wrote a page row")
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", "wrong-format", "pdf")); !os.IsNotExist(err) {
		t.Fatalf("refused import left a managed file: %v", err)
	}
}

func TestUpdateRefusesReclassifyIntoNoText(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	if _, err := w.Create(Create{
		Workspace: ws, Title: "notes", Source: "/src/notes.html",
		Format: "html", Data: html("stored body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	pdf := "pdf"
	_, err := w.Update(Update{Slug: "notes", Format: &pdf})
	var noText *extract.NoTextError
	if !errors.As(err, &noText) {
		t.Fatalf("reclassify error = %v, want *extract.NoTextError", err)
	}
	page, rerr := store.PageBySlug("notes")
	if rerr != nil {
		t.Fatalf("read row: %v", rerr)
	}
	if page.Format != "html" || !strings.Contains(page.BodyText, "stored body") {
		t.Fatalf("refused reclassify changed the page: %+v", page)
	}
	if got := servedFile(t, dataDir, "ws", "notes", "html"); !strings.Contains(got, "stored body") {
		t.Fatalf("refused reclassify changed the served file: %q", got)
	}
	if _, err := os.Stat(artifacts.Path(dataDir, "ws", "notes", "pdf")); !os.IsNotExist(err) {
		t.Fatalf("refused reclassify left a pdf managed file: %v", err)
	}
}

func TestUpdateRefusesContentWithNoText(t *testing.T) {
	w, store, dataDir := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	if _, err := w.Create(Create{
		Workspace: ws, Title: "notes", Source: "/src/notes.html",
		Format: "html", Data: html("old body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	pdf := "pdf"
	_, err := w.Update(Update{
		Slug: "notes", Format: &pdf,
		Content: &Content{Source: "/src/new.html", Data: html("new body")},
	})
	var noText *extract.NoTextError
	if !errors.As(err, &noText) {
		t.Fatalf("update error = %v, want *extract.NoTextError", err)
	}
	page, rerr := store.PageBySlug("notes")
	if rerr != nil {
		t.Fatalf("read row: %v", rerr)
	}
	if page.Format != "html" || !strings.Contains(page.BodyText, "old body") {
		t.Fatalf("refused content update changed the page: %+v", page)
	}
	if got := servedFile(t, dataDir, "ws", "notes", "html"); !strings.Contains(got, "old body") {
		t.Fatalf("refused content update replaced the served file: %q", got)
	}
}

func TestCreateWordlessImageStillImports(t *testing.T) {
	w, store, _ := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	page, err := w.Create(Create{
		Workspace: ws, Title: "diagram", Source: "/src/diagram.png",
		Format: "image", Data: []byte("\x89PNG\r\n\x1a\nbytes"),
	})
	if err != nil {
		t.Fatalf("image create: %v", err)
	}
	if page.BodyText != "" {
		t.Fatalf("image body text = %q, want empty", page.BodyText)
	}
}

func TestCreateAndUpdateAllowInferredFormatWithNoText(t *testing.T) {
	w, store, _ := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	htmlNoText := []byte(`<html><body><canvas></canvas><script>draw()</script></body></html>`)
	page, err := w.Create(Create{
		Workspace: ws, Title: "canvas", Source: "/src/canvas.html",
		Format: "html", Data: htmlNoText,
	})
	if err != nil {
		t.Fatalf("inferred html create: %v", err)
	}
	if page.BodyText != "" {
		t.Fatalf("canvas body text = %q, want empty", page.BodyText)
	}

	svg := "svg"
	updated, err := w.Update(Update{
		Slug: page.Slug, Format: &svg,
		Content: &Content{Source: "/src/shape.svg", Data: []byte(`<svg><rect width="10" height="10"/></svg>`)},
	})
	if err != nil {
		t.Fatalf("inferred svg update: %v", err)
	}
	if updated.Format != svg || updated.BodyText != "" {
		t.Fatalf("updated page = %+v, want svg with empty body", updated)
	}
}

func TestUpdateReclassifiesToImageWithEmptyBody(t *testing.T) {
	w, store, _ := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	if _, err := w.Create(Create{
		Workspace: ws, Title: "shot", Source: "/src/shot.html",
		Format: "html", Data: html("old body"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	image := "image"
	page, err := w.Update(Update{Slug: "shot", Format: &image})
	if err != nil {
		t.Fatalf("reclassify to image: %v", err)
	}
	if page.Format != image || page.BodyText != "" {
		t.Fatalf("updated page = %+v, want image with empty body", page)
	}
}

func TestUpdateRefusesReclassifyImageIntoPdf(t *testing.T) {
	w, store, _ := newWriter(t)
	ws := seedWorkspace(t, store, "ws")

	if _, err := w.Create(Create{
		Workspace: ws, Title: "diagram", Source: "/src/diagram.png",
		Format: "image", Data: []byte("\x89PNG\r\n\x1a\nbytes"),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	pdf := "pdf"
	_, err := w.Update(Update{Slug: "diagram", Format: &pdf})
	var noText *extract.NoTextError
	if !errors.As(err, &noText) {
		t.Fatalf("reclassify error = %v, want *extract.NoTextError", err)
	}
	page, rerr := store.PageBySlug("diagram")
	if rerr != nil || page.Format != "image" {
		t.Fatalf("refused reclassify changed the page: %+v (%v)", page, rerr)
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
		Content: &Content{Source: "/src/b.html", Data: html("new body")},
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
