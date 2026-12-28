package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/testenv"
)

// runWithStoreErr is like runWithStore but returns the error instead of
// fatalling, so fail-fast behavior can be asserted.
func runWithStoreErr(t *testing.T, args []string, store *db.Store) (string, error) {
	t.Helper()
	root := newRootForTest()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		cmd.SetContext(context.WithValue(cmd.Context(), ctxStore{}, store))
		return nil
	}
	// The test owns the store's lifetime; leaving the root hook in place would
	// close it mid-test and poison later assertions.
	root.PersistentPostRunE = nil
	ctx := context.WithValue(context.Background(), ctxStore{}, store)

	orig := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	err := root.ExecuteContext(ctx)
	w.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String(), err
}

func TestPageAddFailsFastOnMissingWorkspace(t *testing.T) {
	testenv.Sandbox(t) // the managed store lives inside the sandboxed home
	store, cleanup := newTestStore(t)
	defer cleanup()

	src := writeBodyFile(t, "<html><body><h1>hi</h1></body></html>")
	out, err := runWithStoreErr(t, []string{"page", "add", src, "--workspace", "missing"}, store)
	if err == nil {
		t.Fatalf("expected error for missing workspace:\n%s", out)
	}
	if !strings.Contains(err.Error(), "workspace create") {
		t.Fatalf("error should teach the workspace create command, got: %s", err.Error())
	}
}

func TestPageAddImportRoundTrip(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	_ = runWithStore(t, []string{"tag", "create", "finance", "--description", "money"}, store)
	_ = runWithStore(t, []string{"tag", "create", "chart", "--description", "charts"}, store)

	src := writeBodyFile(t, "<html><body><p>monthly totals chart body</p><script>x</script></body></html>")
	out := runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart", "--description", "totals chart", "--context", "built from /api", "--tag", "finance"}, store)

	if !strings.Contains(out, "Page imported") {
		t.Fatalf("add missing confirmation:\n%s", out)
	}

	// Managed copy landed in the sandboxed store, and body text was extracted
	// from it (script content must NOT leak into the FTS body).
	managed := artifacts.Path(serverid.DataDir(), "ws", "totals-chart", "html")
	if _, err := os.Stat(managed); err != nil {
		t.Fatalf("managed file not written at %s: %v", managed, err)
	}

	// list shows it; search hits the extracted body text; read shows provenance.
	list := runWithStore(t, []string{"page", "list", "--workspace", "ws"}, store)
	if !strings.Contains(list, "totals-chart") {
		t.Fatalf("list missing page:\n%s", list)
	}
	search := runWithStore(t, []string{"page", "list", "--search", "totals chart body"}, store)
	if !strings.Contains(search, "totals-chart") {
		t.Fatalf("search missing page:\n%s", search)
	}
	read := runWithStore(t, []string{"page", "read", "totals-chart"}, store)
	for _, want := range []string{"totals chart", "built from /api", "finance"} {
		if !strings.Contains(read, want) {
			t.Fatalf("read missing %q:\n%s", want, read)
		}
	}

	// update status + full tag replace; slug stable.
	update := runWithStore(t, []string{"page", "update", "totals-chart", "--status", "published", "--tag", "chart"}, store)
	if !strings.Contains(update, "Page updated") {
		t.Fatalf("update missing confirmation:\n%s", update)
	}

	// delete removes the row.
	del := runWithStore(t, []string{"page", "delete", "totals-chart"}, store)
	if !strings.Contains(del, "Page deleted") {
		t.Fatalf("delete missing confirmation:\n%s", del)
	}
}

func TestSearchCommandAndRebuild(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	src := writeBodyFile(t, "<html><body><p>the quarterly revenue hero insights</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "Revenue Deep Dive", "--description", "revenue analysis", "--context", "built for board review"}, store)

	// Search matches body text and title/description.
	for _, q := range []string{"quarterly revenue hero", "deep dive", "revenue analysis"} {
		out := runWithStore(t, []string{"search", q}, store)
		if !strings.Contains(out, "revenue-deep-dive") {
			t.Fatalf("search %q missing page:\n%s", q, out)
		}
	}

	// Rebuild is idempotent-safe to run (page already has body text).
	rebuild := runWithStore(t, []string{"search", "--rebuild-index"}, store)
	if !strings.Contains(rebuild, "Reindexed") {
		t.Fatalf("rebuild missing summary:\n%s", rebuild)
	}
}

// jsonTime parses one top-level timestamp field out of a page --json record.
func jsonTime(t *testing.T, out, field string) time.Time {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("page --json output not parseable: %v\n%s", err, out)
	}
	v, ok := m[field].(string)
	if !ok {
		t.Fatalf("json field %q missing or not a string: %s", field, out)
	}
	ts, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		// Pages get datetime('now') ("2006-01-02 15:04:05") on insert via
		// schema default but RFC3339Nano on update — parse both (both UTC).
		if ts2, err2 := time.Parse("2006-01-02 15:04:05", v); err2 == nil {
			return ts2
		}
		t.Fatalf("json field %q not a timestamp %q: %v", field, v, err)
	}
	return ts
}

func TestPageUpdateFileChangesFormatInPlace(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	runWithStore(t, []string{"tag", "create", "keep", "--description", "kept"}, store)
	src := writeBodyFile(t, "<html><body><p>old body marker</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "report", "--tag", "keep"}, store)

	before, err := store.PageBySlug("report")
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	comment, err := store.CreateComment("report", "", "", "general", "check this")
	if err != nil {
		t.Fatalf("create comment: %v", err)
	}
	if _, err := store.CreateChange("report", "cf-1", comment.ID, "edit", "desc"); err != nil {
		t.Fatalf("create change: %v", err)
	}

	newSrc := filepath.Join(t.TempDir(), "revised.md")
	if err := os.WriteFile(newSrc, []byte("# fresh markdown marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := runWithStore(t, []string{"page", "update", "report", "--file", newSrc, "--status", "published"}, store)
	if !strings.Contains(out, "Page updated") {
		t.Fatalf("update missing confirmation:\n%s", out)
	}

	after, err := store.PageBySlug("report")
	if err != nil {
		t.Fatalf("read updated page: %v", err)
	}
	if after.ID != before.ID || after.Format != "markdown" || after.Status != "published" {
		t.Fatalf("updated page = %+v, want same id, markdown format, published status", after)
	}
	managed := artifacts.Path(serverid.DataDir(), "ws", "report", "markdown")
	data, err := os.ReadFile(managed)
	if err != nil || !strings.Contains(string(data), "fresh markdown marker") {
		t.Fatalf("new format managed file = %q (%v)", data, err)
	}
	if _, err := os.Stat(artifacts.Path(serverid.DataDir(), "ws", "report", "html")); !os.IsNotExist(err) {
		t.Fatalf("old format managed file still exists: %v", err)
	}
	tags, err := store.TagsForPage("report")
	if err != nil || len(tags) != 1 || tags[0].Name != "keep" {
		t.Fatalf("tags = %+v (%v), want [keep]", tags, err)
	}
	comments, err := store.ListComments(db.CommentFilter{PageSlug: "report"})
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments = %+v (%v), want 1", comments, err)
	}
	changes, err := store.ListChanges("report", 0)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes = %+v (%v), want 1", changes, err)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "fresh markdown"}, store); !strings.Contains(got, "report") {
		t.Fatalf("search missed the new format body:\n%s", got)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "old body marker"}, store); strings.Contains(got, "report") {
		t.Fatalf("search still returns old body:\n%s", got)
	}
	read := runWithStore(t, []string{"page", "read", "report", "--json"}, store)
	if !strings.Contains(read, `"format": "markdown"`) || !strings.Contains(read, "report.markdown") {
		t.Fatalf("read does not report new format/path:\n%s", read)
	}
}

func TestPageUpdateFormatOverride(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := writeBodyFile(t, "<html><body><p>old body</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "report"}, store)

	newSrc := filepath.Join(t.TempDir(), "payload.data")
	if err := os.WriteFile(newSrc, []byte("# override marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runWithStoreErr(t, []string{"page", "update", "report", "--file", newSrc}, store); err == nil {
		t.Fatal("update accepted an undetectable file without --format")
	} else if !strings.Contains(err.Error(), "--format") {
		t.Fatalf("inference error should point at --format: %v", err)
	}
	runWithStore(t, []string{"page", "update", "report", "--file", newSrc, "--format", "markdown"}, store)

	page, err := store.PageBySlug("report")
	if err != nil || page.Format != "markdown" || !strings.Contains(page.BodyText, "override marker") {
		t.Fatalf("updated page = %+v (%v), want markdown with override body", page, err)
	}
}

func TestPageUpdateFormatOnlyReclassifies(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := writeBodyFile(t, "<html><body><p>reclass body marker</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "report"}, store)

	runWithStore(t, []string{"page", "update", "report", "--format", "text"}, store)
	page, err := store.PageBySlug("report")
	if err != nil || page.Format != "text" {
		t.Fatalf("page format = %q (%v), want text", page.Format, err)
	}
	if _, err := os.Stat(artifacts.Path(serverid.DataDir(), "ws", "report", "html")); !os.IsNotExist(err) {
		t.Fatalf("old format managed file still exists: %v", err)
	}
	data, err := os.ReadFile(artifacts.Path(serverid.DataDir(), "ws", "report", "text"))
	if err != nil || !strings.Contains(string(data), "reclass body marker") {
		t.Fatalf("reclassified file = %q (%v)", data, err)
	}
}

func TestPageUpdateRejectsInvalidFormat(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := writeBodyFile(t, "<html><body><p>body</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "report"}, store)

	_, err := runWithStoreErr(t, []string{"page", "update", "report", "--format", "zip"}, store)
	if err == nil || !strings.Contains(err.Error(), "html, markdown, pdf, text, svg, image, excalidraw") {
		t.Fatalf("invalid format error = %v, want valid format list", err)
	}
}

func TestPageAddAllowsInferredNoTextAndRefusesOverride(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	shape := filepath.Join(t.TempDir(), "shape.svg")
	if err := os.WriteFile(shape, []byte(`<svg><rect width="10" height="10"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}

	out := runWithStore(t, []string{"page", "add", shape, "--workspace", "ws", "--title", "shape"}, store)
	if !strings.Contains(out, "Page imported") {
		t.Fatalf("inferred shape svg was refused:\n%s", out)
	}

	_, err := runWithStoreErr(t, []string{"page", "add", shape, "--workspace", "ws", "--title", "wrong pdf", "--format", "pdf"}, store)
	if err == nil || !strings.Contains(err.Error(), "no text") {
		t.Fatalf("svg bytes claimed as pdf error = %v, want no-text refusal", err)
	}
}

func TestPageAddRefusesFormatWithNoText(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := writeBodyFile(t, "<html><body><p>not a pdf body</p></body></html>")

	_, err := runWithStoreErr(t, []string{"page", "add", src, "--workspace", "ws", "--title", "wrong format", "--format", "pdf"}, store)
	if err == nil {
		t.Fatal("page add accepted html bytes as pdf")
	}
	for _, want := range []string{"pdf", "no text", "--format", "html, markdown, pdf, text, svg, image, excalidraw"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal error %q missing %q", err.Error(), want)
		}
	}
	if _, err := store.PageBySlug("wrong-format"); err == nil {
		t.Fatal("refused import wrote a page row")
	}
	if _, err := os.Stat(artifacts.Path(serverid.DataDir(), "ws", "wrong-format", "pdf")); !os.IsNotExist(err) {
		t.Fatalf("refused import left a managed file: %v", err)
	}

	_, err = runWithStoreErr(t, []string{"page", "add", src, "--workspace", "ws", "--title", "bad flag", "--format", "zip"}, store)
	if err == nil || !strings.Contains(err.Error(), "html, markdown, pdf, text, svg, image, excalidraw") {
		t.Fatalf("invalid format error = %v, want the valid format list", err)
	}
}

func TestPageUpdateFormatOnlyRefusesNoText(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := writeBodyFile(t, "<html><body><p>stored html body</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "report"}, store)

	_, err := runWithStoreErr(t, []string{"page", "update", "report", "--format", "pdf"}, store)
	if err == nil {
		t.Fatal("page update reclassified html bytes as pdf")
	}
	for _, want := range []string{"pdf", "no text", "--format"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal error %q missing %q", err.Error(), want)
		}
	}
	page, err := store.PageBySlug("report")
	if err != nil || page.Format != "html" || !strings.Contains(page.BodyText, "stored html body") {
		t.Fatalf("refused reclassify changed the page: %+v (%v)", page, err)
	}
	if _, err := os.Stat(artifacts.Path(serverid.DataDir(), "ws", "report", "html")); err != nil {
		t.Fatalf("refused reclassify disturbed the managed file: %v", err)
	}
	if _, err := os.Stat(artifacts.Path(serverid.DataDir(), "ws", "report", "pdf")); !os.IsNotExist(err) {
		t.Fatalf("refused reclassify left a pdf managed file: %v", err)
	}
}

func TestPageAddIndexesExplicitFormat(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARBOR_DATA_DIR", dir)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "", filepath.Join(dir, "wsdir")); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "extensionless")
	if err := os.WriteFile(src, []byte("# Review notes\n\nquartzneedle"), 0o600); err != nil {
		t.Fatal(err)
	}
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "format override", "--format", "markdown"}, store)
	out := runWithStore(t, []string{"search", "quartzneedle", "--json"}, store)
	if !strings.Contains(out, `"slug": "format-override"`) {
		t.Fatalf("search missed the imported Markdown body: %s", out)
	}
}

func TestPageUpdateFileReplacesContent(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	old := writeBodyFile(t, "<html><body><p>old body marker text</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", old, "--workspace", "ws",
		"--title", "totals chart", "--description", "a chart"}, store)

	managed := artifacts.Path(serverid.DataDir(), "ws", "totals-chart", "html")
	data, err := os.ReadFile(managed)
	if err != nil {
		t.Fatalf("managed file missing after add: %v", err)
	}
	if !strings.Contains(string(data), "old body marker text") {
		t.Fatalf("managed file missing original content:\n%s", data)
	}

	before := jsonTime(t, runWithStore(t, []string{"page", "read", "totals-chart", "--json"}, store), "updatedAt")

	newSrc := writeBodyFile(t, "<html><body><p>brand new body marker text</p></body></html>")
	out := runWithStore(t, []string{"page", "update", "totals-chart", "--file", newSrc}, store)
	if !strings.Contains(out, "Page updated") {
		t.Fatalf("update missing confirmation:\n%s", out)
	}

	// The managed file — the content harbor serves — is the new HTML.
	data, err = os.ReadFile(managed)
	if err != nil {
		t.Fatalf("managed file missing after update: %v", err)
	}
	if !strings.Contains(string(data), "brand new body marker text") {
		t.Fatalf("managed file not replaced with new content:\n%s", data)
	}
	if strings.Contains(string(data), "old body marker text") {
		t.Fatalf("managed file still holds stale content:\n%s", data)
	}

	// FTS index refreshed: search finds the new body text and not the old.
	if got := runWithStore(t, []string{"page", "list", "--search", "brand new body"}, store); !strings.Contains(got, "totals-chart") {
		t.Fatalf("search for new content missed the page:\n%s", got)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "old body marker"}, store); strings.Contains(got, "totals-chart") {
		t.Fatalf("search still returns stale body text:\n%s", got)
	}

	// updated_at bumped (millisecond precision makes a same-second flake practically impossible).
	after := jsonTime(t, runWithStore(t, []string{"page", "read", "totals-chart", "--json"}, store), "updatedAt")
	if !after.After(before) {
		t.Fatalf("updated_at not bumped: before=%s after=%s", before, after)
	}
}

func TestPageUpdateFileAloneIsValid(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	src := writeBodyFile(t, "<html><body><p>content</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart"}, store)

	newSrc := writeBodyFile(t, "<html><body><p>fresh content</p></body></html>")
	out := runWithStore(t, []string{"page", "update", "totals-chart", "--file", newSrc}, store)
	if !strings.Contains(out, "Page updated") {
		t.Fatalf("--file alone should be a valid update, got:\n%s", out)
	}
}

func TestPageUpdateFileMissingPathErrors(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	src := writeBodyFile(t, "<html><body><p>content</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart"}, store)

	missing := filepath.Join(home, "does-not-exist.html")
	_, err := runWithStoreErr(t, []string{"page", "update", "totals-chart", "--file", missing}, store)
	if err == nil {
		t.Fatalf("expected error for missing --file path")
	}
	if !strings.Contains(err.Error(), missing) {
		t.Fatalf("error should name the missing path %q, got: %s", missing, err.Error())
	}
}

func TestPageUpdateFileEmptyErrors(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	src := writeBodyFile(t, "<html><body><p>content</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart"}, store)

	empty := writeBodyFile(t, "   \n  ")
	_, err := runWithStoreErr(t, []string{"page", "update", "totals-chart", "--file", empty}, store)
	if err == nil {
		t.Fatalf("expected error for empty --file content")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error should call out empty content, got: %s", err.Error())
	}
}

// A metadata-only update (no --file) must NOT touch body text: without the
// else-branch re-extraction, update only touches metadata, so the search
// index must still find the original content.
func TestPageUpdateMetadataOnlyKeepsBodyText(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	src := writeBodyFile(t, "<html><body><p>metadata only keeps me searchable</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart"}, store)

	// Metadata-only update: status flips, body text must stay indexed.
	out := runWithStore(t, []string{"page", "update", "totals-chart", "--status", "published"}, store)
	if !strings.Contains(out, "Page updated") {
		t.Fatalf("update missing confirmation:\n%s", out)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "metadata only keeps"}, store); !strings.Contains(got, "totals-chart") {
		t.Fatalf("metadata-only update dropped body text from search:\n%s", got)
	}
}

// The documented combo --file + --status must apply both halves: content push
// AND the metadata flip, in one command.
func TestPageUpdateFileWithStatusCombo(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	src := writeBodyFile(t, "<html><body><p>old body marker text</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", src, "--workspace", "ws",
		"--title", "totals chart"}, store)

	newSrc := writeBodyFile(t, "<html><body><p>combo new body marker text</p></body></html>")
	out := runWithStore(t, []string{"page", "update", "totals-chart", "--file", newSrc, "--status", "published"}, store)
	if !strings.Contains(out, "Page updated") {
		t.Fatalf("update missing confirmation:\n%s", out)
	}

	// Managed file replaced with new content.
	managed := artifacts.Path(serverid.DataDir(), "ws", "totals-chart", "html")
	data, err := os.ReadFile(managed)
	if err != nil {
		t.Fatalf("managed file missing after combo update: %v", err)
	}
	if !strings.Contains(string(data), "combo new body marker text") {
		t.Fatalf("managed file not replaced with new content:\n%s", data)
	}

	// Search finds the new body, not the old.
	if got := runWithStore(t, []string{"page", "list", "--search", "combo new body"}, store); !strings.Contains(got, "totals-chart") {
		t.Fatalf("search for new content missed the page:\n%s", got)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "old body marker"}, store); strings.Contains(got, "totals-chart") {
		t.Fatalf("search still returns stale body text:\n%s", got)
	}

	// Status flipped to published.
	read := runWithStore(t, []string{"page", "read", "totals-chart", "--json"}, store)
	if !strings.Contains(read, "\"status\": \"published\"") {
		t.Fatalf("status not flipped to published:\n%s", read)
	}
}

func TestPageAddSlugClashIsReportedAndChangesNothing(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	for _, name := range []string{"ws-a", "ws-b"} {
		if _, err := createTestWorkspace(t, store, name, name, "", filepath.Join(home, name)); err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
	}

	first := writeBodyFile(t, "<html><body><p>alpha original</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", first, "--workspace", "ws-a", "--title", "totals chart"}, store)

	second := writeBodyFile(t, "<html><body><p>omega clobber</p></body></html>")
	out, err := runWithStoreErr(t, []string{"page", "add", second, "--workspace", "ws-b", "--title", "totals chart"}, store)
	if err == nil {
		t.Fatalf("second add of the same title succeeded:\n%s", out)
	}
	msg := err.Error()
	if strings.Contains(msg, "UNIQUE constraint") {
		t.Fatalf("clash surfaced as raw SQL: %s", msg)
	}
	for _, want := range []string{"totals-chart", `workspace "ws-a"`, "harbor page update totals-chart", "--slug"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("clash error should contain %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "different --title") {
		t.Fatalf("clash error should not send the caller to --title: %s", msg)
	}

	managed := artifacts.Path(serverid.DataDir(), "ws-a", "totals-chart", "html")
	data, rerr := os.ReadFile(managed)
	if rerr != nil {
		t.Fatalf("read served file: %v", rerr)
	}
	if !strings.Contains(string(data), "alpha original") {
		t.Fatalf("rejected import replaced the served file:\n%s", data)
	}
	if _, serr := os.Stat(artifacts.Path(serverid.DataDir(), "ws-b", "totals-chart", "html")); !os.IsNotExist(serr) {
		t.Fatalf("rejected import left a file for an unrecorded page: %v", serr)
	}
	if got := runWithStore(t, []string{"page", "list", "--search", "alpha"}, store); !strings.Contains(got, "totals-chart") {
		t.Fatalf("existing page lost its index entry:\n%s", got)
	}

	out = runWithStore(t, []string{"page", "add", second, "--workspace", "ws-b",
		"--title", "totals chart", "--slug", "ws-b-totals-chart"}, store)
	if !strings.Contains(out, "ws-b-totals-chart") {
		t.Fatalf("explicit slug missing from add output:\n%s", out)
	}
	secondManaged := artifacts.Path(serverid.DataDir(), "ws-b", "ws-b-totals-chart", "html")
	data, rerr = os.ReadFile(secondManaged)
	if rerr != nil {
		t.Fatalf("read second served file: %v", rerr)
	}
	if !strings.Contains(string(data), "omega clobber") {
		t.Fatalf("second page did not land under its slug:\n%s", data)
	}
	for slug, want := range map[string]string{
		"totals-chart":      `"title": "totals chart"`,
		"ws-b-totals-chart": `"title": "totals chart"`,
	} {
		read := runWithStore(t, []string{"page", "read", slug, "--json"}, store)
		if !strings.Contains(read, want) {
			t.Fatalf("page %s title not preserved:\n%s", slug, read)
		}
	}
}

func TestSearchCommandRanksByRelevanceAndSortOverrides(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	bestSrc := writeBodyFile(t, "<html><body><p>quarterly revenue hero quarterly revenue hero</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", bestSrc, "--workspace", "ws", "--title", "Quarterly Revenue Hero"}, store)
	time.Sleep(10 * time.Millisecond)
	worseSrc := writeBodyFile(t, "<html><body><p>quarterly revenue hero</p></body></html>")
	_ = runWithStore(t, []string{"page", "add", worseSrc, "--workspace", "ws", "--title", "Old Notes"}, store)

	searchSlugs := func(extra ...string) []string {
		args := append([]string{"search", "quarterly revenue hero", "--json"}, extra...)
		out := runWithStore(t, args, store)
		var rows []map[string]any
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatalf("search --json parse: %v\n%s", err, out)
		}
		return listSlugs(rows)
	}

	if got, want := strings.Join(searchSlugs(), ","), "quarterly-revenue-hero,old-notes"; got != want {
		t.Errorf("default search order = %q, want relevance order %q", got, want)
	}
	if got, want := strings.Join(searchSlugs("--sort", "updated"), ","), "old-notes,quarterly-revenue-hero"; got != want {
		t.Errorf("--sort updated order = %q, want %q", got, want)
	}
	if _, err := runWithStoreErr(t, []string{"search", "hero", "--sort", "bogus"}, store); err == nil {
		t.Error("expected invalid --sort to error")
	}
	if _, err := runWithStoreErr(t, []string{"search", "hero", "--status", "closed"}, store); err == nil {
		t.Error("expected invalid --status to error")
	}
	if _, err := runWithStoreErr(t, []string{"search", "hero", "--dir", "asc"}, store); err == nil {
		t.Error("expected --dir without --sort to error")
	}
}

// A search for nothing is a mistake, not a request for the whole library.
func TestSearchCommandRejectsAQueryWithNoWords(t *testing.T) {
	testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := runWithStoreErr(t, []string{"search", "   "}, store); err == nil {
		t.Fatal("expected an error for a whitespace-only search")
	}
}

// seedPageListFixture creates three pages with distinct formats, titles,
// creation times, and open-comment counts so list filters, sorts, and derived
// output fields have observable differences.
func seedPageListFixture(t *testing.T, store *db.Store) {
	t.Helper()
	home := testenv.Sandbox(t)
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	src := writeBodyFile(t, "<html><body>body</body></html>")
	pdfSrc := filepath.Join("..", "extract", "testdata", "sample.pdf")
	add := func(source, title, format string) {
		t.Helper()
		runWithStore(t, []string{"page", "add", source, "--workspace", "ws", "--title", title, "--format", format}, store)
		time.Sleep(10 * time.Millisecond)
	}
	add(src, "Zebra Notes", "html")
	add(src, "apple Notes", "markdown")
	add(pdfSrc, "Mango Report", "pdf")
	// Bump zebra's updated_at so default order differs from created order.
	runWithStore(t, []string{"page", "update", "zebra-notes", "--description", "fresh"}, store)

	for _, c := range []struct {
		slug string
		body string
	}{
		{"apple-notes", "first"}, {"apple-notes", "second"}, {"zebra-notes", "only"},
	} {
		if _, err := store.CreateComment(c.slug, "", "", "general", c.body); err != nil {
			t.Fatalf("seed comment on %s: %v", c.slug, err)
		}
	}
}

func listPageRowsJSON(t *testing.T, store *db.Store, extra ...string) []map[string]any {
	t.Helper()
	args := append([]string{"page", "list", "--json"}, extra...)
	out := runWithStore(t, args, store)
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("page list --json parse: %v\n%s", err, out)
	}
	return rows
}

func listSlugs(rows []map[string]any) []string {
	slugs := make([]string, len(rows))
	for i, r := range rows {
		slugs[i], _ = r["slug"].(string)
	}
	return slugs
}

func TestPageListFormatSortAndDerivedOutput(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	seedPageListFixture(t, store)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"format filter", []string{"--format", "markdown"}, "apple-notes"},
		{"default updated desc", nil, "zebra-notes,mango-report,apple-notes"},
		{"created desc", []string{"--sort", "created"}, "mango-report,apple-notes,zebra-notes"},
		{"created asc", []string{"--sort", "created", "--dir", "asc"}, "zebra-notes,apple-notes,mango-report"},
		{"title natural asc", []string{"--sort", "title"}, "apple-notes,mango-report,zebra-notes"},
		{"title desc", []string{"--sort", "title", "--dir", "desc"}, "zebra-notes,mango-report,apple-notes"},
		{"feedback desc", []string{"--sort", "feedback"}, "apple-notes,zebra-notes,mango-report"},
		{"feedback asc", []string{"--sort", "feedback", "--dir", "asc"}, "mango-report,zebra-notes,apple-notes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(listSlugs(listPageRowsJSON(t, store, tc.args...)), ",")
			if got != tc.want {
				t.Errorf("page list %v slugs = %q, want %q", tc.args, got, tc.want)
			}
		})
	}

	// JSON carries the ordering keys: full timestamps and open comment counts.
	rows := listPageRowsJSON(t, store, "--sort", "feedback")
	var open []float64
	for _, r := range rows {
		if s, _ := r["createdAt"].(string); s == "" {
			t.Errorf("row %v missing createdAt", r["slug"])
		}
		if s, _ := r["updatedAt"].(string); s == "" {
			t.Errorf("row %v missing updatedAt", r["slug"])
		}
		n, _ := r["openComments"].(float64)
		open = append(open, n)
	}
	if len(open) != 3 || open[0] != 2 || open[1] != 1 || open[2] != 0 {
		t.Errorf("openComments = %v, want [2 1 0] in feedback order", open)
	}
	read := runWithStore(t, []string{"page", "read", "apple-notes", "--json"}, store)
	var single map[string]any
	if err := json.Unmarshal([]byte(read), &single); err != nil {
		t.Fatalf("page read --json parse: %v\n%s", err, read)
	}
	if n, _ := single["openComments"].(float64); n != 2 {
		t.Errorf("page read openComments = %v, want 2", single["openComments"])
	}

	// Table columns follow the ordering key.
	created := runWithStore(t, []string{"page", "list", "--sort", "created"}, store)
	if !strings.Contains(created, "CREATED") || strings.Contains(created, "UPDATED") {
		t.Errorf("created-sort table should show CREATED, not UPDATED:\n%s", created)
	}
	feedback := runWithStore(t, []string{"page", "list", "--sort", "feedback"}, store)
	if !strings.Contains(feedback, "OPEN") {
		t.Errorf("feedback-sort table should show OPEN counts:\n%s", feedback)
	}
	appleIdx := strings.Index(feedback, "apple-notes")
	zebraIdx := strings.Index(feedback, "zebra-notes")
	mangoIdx := strings.Index(feedback, "mango-report")
	if appleIdx < 0 || zebraIdx < 0 || mangoIdx < 0 || !(appleIdx < zebraIdx && zebraIdx < mangoIdx) {
		t.Errorf("feedback table order wrong:\n%s", feedback)
	}
}

func TestPageListRejectsUnknownFilterSortValues(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	src := writeBodyFile(t, "<html><body>body</body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "One"}, store)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"status", []string{"page", "list", "--status", "closed"}, "draft, published, archived"},
		{"format", []string{"page", "list", "--format", "zip"}, "html, markdown, pdf, text, svg, image, excalidraw"},
		{"sort", []string{"page", "list", "--sort", "bogus"}, "updated, created, title, feedback"},
		{"dir", []string{"page", "list", "--dir", "sideways"}, "asc, desc"},
	}
	for _, tc := range cases {
		out, err := runWithStoreErr(t, tc.args, store)
		if err == nil {
			t.Fatalf("%s accepted invalid value, output:\n%s", tc.name, out)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s error %q missing valid values %q", tc.name, err.Error(), tc.want)
		}
		if strings.Contains(out, "SLUG") || strings.Contains(out, "one") {
			t.Errorf("%s printed rows before rejecting the flag:\n%s", tc.name, out)
		}
	}
}
