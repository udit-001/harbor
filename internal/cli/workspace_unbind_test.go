package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Unbinding the folder returns resolution to the current workspace, so a page
// added afterwards lands there instead.
func TestUnbindRestoresCurrentWorkspace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "boundws", "boundws", "", filepath.Join(home, "b1")); err != nil {
		t.Fatal(err)
	}
	if _, err := createTestWorkspace(t, store, "other", "other", "", filepath.Join(home, "b2")); err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	if err := store.BindWorkspaceDir(cwd, "boundws"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetCurrentWorkspace("other"); err != nil {
		t.Fatal(err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "unbind"}, store)
	if err != nil {
		t.Fatalf("unbind failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Unbound") {
		t.Fatalf("unbind did not confirm the removal:\n%s", out)
	}

	src := writeBodyFile(t, "<html><body><p>after unbind</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--title", "after unbind"}, store)
	page, err := store.PageBySlug("after-unbind")
	if err != nil {
		t.Fatalf("page missing after add: %v", err)
	}
	ws, err := store.GetWorkspace(page.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Name != "other" {
		t.Fatalf("page landed in %q, want other", ws.Name)
	}
}

// Unbind is exact. A folder covered only by a parent's binding is not unbound;
// the error names the folder whose binding to remove.
func TestUnbindRefusesParentBinding(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "alpha", "alpha", "", filepath.Join(home, "a1")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.BindWorkspaceDir(root, "alpha"); err != nil {
		t.Fatal(err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "unbind", "--dir", sub}, store)
	if err == nil {
		t.Fatalf("expected unbind to refuse a parent's binding:\n%s", out)
	}
	if !strings.Contains(err.Error(), root) {
		t.Fatalf("error should name the bound folder %q, got: %s", root, err.Error())
	}
	if got, _ := store.WorkspaceForDir(sub); got != "alpha" {
		t.Fatalf("parent binding was disturbed: %q", got)
	}

	// Unbinding the folder that owns the binding works.
	if _, err := runWithStoreErr(t, []string{"workspace", "unbind", "--dir", root}, store); err != nil {
		t.Fatalf("unbind of the bound folder failed: %v", err)
	}
	if got, _ := store.WorkspaceForDir(sub); got != "" {
		t.Fatalf("binding survived unbind: %q", got)
	}
}

// Unbinding twice succeeds: the second call reports nothing to remove.
func TestUnbindIsIdempotent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "alpha", "alpha", "", filepath.Join(home, "a1")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := store.BindWorkspaceDir(root, "alpha"); err != nil {
		t.Fatal(err)
	}

	if _, err := runWithStoreErr(t, []string{"workspace", "unbind", "--dir", root}, store); err != nil {
		t.Fatal(err)
	}
	out, err := runWithStoreErr(t, []string{"workspace", "unbind", "--dir", root}, store)
	if err != nil {
		t.Fatalf("second unbind should succeed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "nothing to remove") {
		t.Fatalf("second unbind should say there was nothing to remove:\n%s", out)
	}
}

// The list is how an agent confirms which folder maps where.
func TestBindingsListsMappings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "alpha", "alpha", "", filepath.Join(home, "a1")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := store.BindWorkspaceDir(root, "alpha"); err != nil {
		t.Fatal(err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "bindings"}, store)
	if err != nil {
		t.Fatalf("bindings failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, root) || !strings.Contains(out, "alpha") {
		t.Fatalf("list missing the binding:\n%s", out)
	}
	if !strings.Contains(out, "1 folder binding") {
		t.Fatalf("list missing its count:\n%s", out)
	}
}

// A binding created from the folder harbor runs in is reported by create, so
// the agent sees the mapping it just installed.
func TestWorkspaceCreateReportsBinding(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HARBOR_DATA_DIR", filepath.Join(home, "data"))
	store, cleanup := newTestStore(t)
	defer cleanup()

	out, err := runWithStoreErr(t, []string{"workspace", "create", "fresh", "--description", "the work"}, store)
	if err != nil {
		t.Fatalf("create failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Bound:") {
		t.Fatalf("create did not report the folder binding:\n%s", out)
	}
	cwd, _ := os.Getwd()
	if got, _ := store.WorkspaceForDir(cwd); got != "fresh" {
		t.Fatalf("folder not bound after create: %q", got)
	}
}
