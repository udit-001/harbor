package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/testenv"
)

// A name with no ASCII letters still creates a workspace, at an absolute path
// under the data dir. It must never collapse to the workspaces root.
func TestWorkspaceCreateNonASCIIName(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("HARBOR_DATA_DIR", dataDir)
	testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	out, err := runWithStoreErr(t, []string{"workspace", "create", "日本語"}, store)
	if err != nil {
		t.Fatalf("create failed: %v\n%s", err, out)
	}

	managed := filepath.Join(dataDir, "workspaces")
	if !strings.Contains(out, "Path: "+managed+string(filepath.Separator)) {
		t.Fatalf("create did not report a folder under %s:\n%s", managed, out)
	}

	all, err := store.GetWorkspaces()
	if err != nil || len(all) != 1 {
		t.Fatalf("workspaces = %v, %v", all, err)
	}
	if all[0].Name == "" {
		t.Fatal("non-ASCII name produced an empty slug")
	}
	if !filepath.IsAbs(all[0].Path) {
		t.Fatalf("stored path is not absolute: %q", all[0].Path)
	}
}

// An existing --dir folder is adopted, and create says so, so the user knows
// delete will not take their files.
func TestWorkspaceCreateSaysWhenItAdoptsAFolder(t *testing.T) {
	t.Setenv("HARBOR_DATA_DIR", t.TempDir())
	testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	dir := filepath.Join(t.TempDir(), "userproj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "create", "proj", "--dir", dir}, store)
	if err != nil {
		t.Fatalf("create failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "adopted") {
		t.Fatalf("create did not report the adopted folder:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "test.txt")); err != nil {
		t.Fatalf("create removed a file that was already there: %v", err)
	}
}
