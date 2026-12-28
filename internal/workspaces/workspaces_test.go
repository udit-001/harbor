package workspaces

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/folders"
)

func newTestLifecycle(t *testing.T) (*Lifecycle, *db.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "harbor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	dataDir := filepath.Join(dir, "data")
	return New(store, dataDir), store, dataDir
}

func mustCreate(t *testing.T, lc *Lifecycle, in Create) db.Workspace {
	t.Helper()
	ws, err := lc.Create(in)
	if err != nil {
		t.Fatalf("create %q: %v", in.DisplayName, err)
	}
	return ws
}

func mustWriteFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func withCaseInsensitiveFolders(t *testing.T) {
	t.Helper()
	orig := folders.CaseInsensitive
	folders.CaseInsensitive = true
	t.Cleanup(func() { folders.CaseInsensitive = orig })
}

// A workspace with no --dir lands in the managed tree, and harbor records that
// it created the folder.
func TestCreateUsesTheManagedTreeByDefault(t *testing.T) {
	lc, _, dataDir := newTestLifecycle(t)

	created := mustCreate(t, lc, Create{DisplayName: "Payroll App"})

	want := filepath.Join(dataDir, "workspaces", "payroll-app")
	if created.Path != want {
		t.Fatalf("path = %q, want %q", created.Path, want)
	}
	if !created.CreatedByHarbor {
		t.Fatal("harbor did not record that it created the folder")
	}
	if !exists(filepath.Join(want, "assets")) {
		t.Fatalf("workspace assets missing under %s", want)
	}
	entries, err := os.ReadDir(filepath.Join(want, "assets"))
	if err != nil {
		t.Fatalf("read assets dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("new workspace assets dir is not empty: %v", entries)
	}
}

// --dir pointing at a folder that already exists uses it as-is: nothing is
// overwritten, and delete will leave it alone.
func TestCreateAdoptsAnExistingFolder(t *testing.T) {
	lc, _, _ := newTestLifecycle(t)
	dir := filepath.Join(t.TempDir(), "userproj")
	mustWriteFile(t, filepath.Join(dir, "test.txt"))

	created := mustCreate(t, lc, Create{DisplayName: "proj", Dir: dir})

	if created.CreatedByHarbor {
		t.Fatal("harbor claimed a folder it did not create")
	}
	if !exists(filepath.Join(dir, "test.txt")) {
		t.Fatal("create removed a file that was already there")
	}

	deleted, err := lc.Delete("proj")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted.FolderRemoved {
		t.Fatal("delete removed a folder harbor did not create")
	}
	if !exists(filepath.Join(dir, "test.txt")) {
		t.Fatal("delete wiped the user's project files")
	}
}

// A create that fails after the folder work must leave a folder that was
// already there untouched, and clean up only the folder it made itself.
func TestFailedCreateLeavesExistingFolderAlone(t *testing.T) {
	lc, store, _ := newTestLifecycle(t)
	dir := filepath.Join(t.TempDir(), "userproj")
	mustWriteFile(t, filepath.Join(dir, "test.txt"))

	// A closed store fails the row insert after the folder work has run.
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if _, err := lc.Create(Create{DisplayName: "proj", Dir: dir}); err == nil {
		t.Fatal("create succeeded against a closed store")
	}
	if !exists(filepath.Join(dir, "test.txt")) {
		t.Fatal("failed create removed a folder that was already there")
	}

	fresh := filepath.Join(t.TempDir(), "fresh")
	if _, err := lc.Create(Create{DisplayName: "fresh", Dir: fresh}); err == nil {
		t.Fatal("create succeeded against a closed store")
	}
	if exists(fresh) {
		t.Fatalf("failed create left its own folder behind: %s", fresh)
	}
}

// A name with no ASCII letters still needs a stable key: it must not collapse
// to an empty slug, and two of them must not share (or delete) the root.
func TestCreateGivesNonASCIINamesTheirOwnFolder(t *testing.T) {
	lc, _, dataDir := newTestLifecycle(t)
	root := filepath.Join(dataDir, "workspaces")

	first := mustCreate(t, lc, Create{DisplayName: "日本語"})
	second := mustCreate(t, lc, Create{DisplayName: "中文"})

	if first.Name == "" || second.Name == "" {
		t.Fatal("non-ASCII name produced an empty slug")
	}
	if first.Path == root || second.Path == root {
		t.Fatalf("workspace folder collapsed to the workspaces root: %q", first.Path)
	}
	if first.Path == second.Path {
		t.Fatalf("two names share one folder: %s", first.Path)
	}
	if !exists(first.Path) || !exists(second.Path) {
		t.Fatal("workspace folder missing after create")
	}

	// The same name twice is a duplicate workspace, not a duplicate folder.
	if _, err := lc.Create(Create{DisplayName: "日本語"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate non-ASCII name error = %v, want an exists error", err)
	}

	for _, name := range []string{first.Name, second.Name} {
		if _, err := lc.Delete(name); err != nil {
			t.Fatalf("delete %s: %v", name, err)
		}
	}
	if !exists(root) {
		t.Fatal("deleting non-ASCII workspaces removed the workspaces root")
	}
}

// A relative --dir is stored absolute, so a later delete resolves the same
// folder no matter which directory it runs from.
func TestRelativeDirIsStoredAbsoluteAndDeletedFromAnywhere(t *testing.T) {
	lc, _, _ := newTestLifecycle(t)

	project := t.TempDir()
	t.Chdir(project)
	created := mustCreate(t, lc, Create{DisplayName: "rel", Dir: "./proj"})

	want := filepath.Join(project, "proj")
	if created.Path != want {
		t.Fatalf("stored path = %q, want %q", created.Path, want)
	}
	if !filepath.IsAbs(created.Path) {
		t.Fatalf("stored path is not absolute: %q", created.Path)
	}

	// A different directory with a same-named folder must survive the delete.
	other := t.TempDir()
	decoy := filepath.Join(other, "proj", "test.txt")
	mustWriteFile(t, decoy)
	t.Chdir(other)

	if _, err := lc.Delete("rel"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if exists(want) {
		t.Fatalf("delete left the workspace folder behind: %s", want)
	}
	if !exists(decoy) {
		t.Fatal("delete removed a folder in the directory it ran from")
	}
}

// Delete takes the managed store with it, so a later workspace of the same name
// starts empty instead of inheriting the old artifacts.
func TestDeleteRemovesTheManagedStoreAndFolder(t *testing.T) {
	lc, store, dataDir := newTestLifecycle(t)

	created := mustCreate(t, lc, Create{DisplayName: "reuse"})
	name := created.Name
	storeDir := filepath.Join(dataDir, "store", name)
	mustWriteFile(t, filepath.Join(storeDir, "old-page.html"))
	mustWriteFile(t, filepath.Join(created.Path, "assets", "leftover.js"))
	if err := store.SetCurrentWorkspace(name); err != nil {
		t.Fatalf("set current: %v", err)
	}

	deleted, err := lc.Delete(name)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !deleted.FolderRemoved {
		t.Fatal("delete did not report removing the folder it created")
	}
	if !deleted.StoreRemoved {
		t.Fatal("delete left the managed artifact directory behind")
	}
	if exists(storeDir) {
		t.Fatalf("managed store left behind: %s", storeDir)
	}
	if current, _ := store.CurrentWorkspace(); current != "" {
		t.Fatalf("current workspace still %q after delete", current)
	}

	again := mustCreate(t, lc, Create{DisplayName: "reuse"})
	if again.Name != name {
		t.Fatalf("recreated name = %q, want %q", again.Name, name)
	}
	if exists(filepath.Join(storeDir, "old-page.html")) {
		t.Fatal("new workspace inherited the old artifacts")
	}
	if exists(filepath.Join(again.Path, "assets", "leftover.js")) {
		t.Fatal("new workspace inherited the old folder contents")
	}
}

// A corrupt row claiming ownership of harbor's own tree must not aim teardown
// at it, whether it names the tree or one of its ancestors.
func TestDeleteLeavesHarborOwnDataAlone(t *testing.T) {
	lc, store, dataDir := newTestLifecycle(t)
	wsRoot := filepath.Join(dataDir, "workspaces")

	for _, tc := range []struct {
		name string
		path string
	}{
		{"workspaces root", wsRoot},
		{"data dir", dataDir},
		{"data dir parent", filepath.Dir(dataDir)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sentinel := filepath.Join(wsRoot, "other-ws", "keep.txt")
			mustWriteFile(t, sentinel)

			ws, err := store.AddWorkspace(db.Workspace{Name: "corrupt", Path: tc.path, CreatedByHarbor: true})
			if err != nil {
				t.Fatalf("add workspace: %v", err)
			}

			deleted, err := lc.Delete(ws.Name)
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			if deleted.FolderRemoved {
				t.Fatalf("delete removed harbor's own folder %s", tc.path)
			}
			if !exists(sentinel) {
				t.Fatal("harbor's data dir lost files")
			}
			if !exists(dataDir) {
				t.Fatal("harbor's data dir is gone")
			}
		})
	}
}

// Two workspaces may point at one folder. Deleting one must not take the folder
// the other still uses.
func TestDeleteLeavesAFolderAnotherWorkspaceUses(t *testing.T) {
	lc, _, _ := newTestLifecycle(t)
	dir := filepath.Join(t.TempDir(), "shared")

	first := mustCreate(t, lc, Create{DisplayName: "first", Dir: dir})
	mustCreate(t, lc, Create{DisplayName: "second", Dir: dir})
	if !first.CreatedByHarbor {
		t.Fatal("the first workspace did not record creating the folder")
	}
	keep := filepath.Join(dir, "keep.txt")
	mustWriteFile(t, keep)

	deleted, err := lc.Delete("first")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted.FolderRemoved {
		t.Fatal("delete removed a folder a second workspace still points at")
	}
	if !exists(keep) {
		t.Fatal("delete removed files another workspace still uses")
	}
}

func TestDeleteLeavesACaseVariantSharedFolder(t *testing.T) {
	lc, store, _ := newTestLifecycle(t)
	withCaseInsensitiveFolders(t)

	dir := filepath.Join(t.TempDir(), "Shared")
	keep := filepath.Join(dir, "keep.txt")
	mustWriteFile(t, keep)
	variant := filepath.Join(filepath.Dir(dir), "shared")

	first, err := store.AddWorkspace(db.Workspace{Name: "first", Topic: "f", Path: dir, CreatedByHarbor: true})
	if err != nil {
		t.Fatalf("add first workspace: %v", err)
	}
	if _, err := store.AddWorkspace(db.Workspace{Name: "second", Topic: "s", Path: variant}); err != nil {
		t.Fatalf("add second workspace: %v", err)
	}

	deleted, err := lc.Delete(first.Name)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted.FolderRemoved {
		t.Fatal("delete removed a folder a case-variant workspace still points at")
	}
	if !exists(keep) {
		t.Fatal("delete removed files another workspace still uses")
	}
}

func TestCreateRefusesOwnDataWithCaseVariant(t *testing.T) {
	lc, _, dataDir := newTestLifecycle(t)
	withCaseInsensitiveFolders(t)

	variant := strings.ToUpper(dataDir)
	if variant == dataDir {
		t.Fatal("test path has no letter case to vary")
	}
	if _, err := lc.Create(Create{DisplayName: "hijack", Dir: variant}); err == nil {
		t.Fatal("create used harbor's own data dir through a case variant")
	}
	if exists(variant) {
		t.Fatalf("create left a folder behind: %s", variant)
	}
}

func TestDeleteRefusesOwnDataWithCaseVariant(t *testing.T) {
	lc, store, dataDir := newTestLifecycle(t)
	withCaseInsensitiveFolders(t)

	variant := strings.ToUpper(dataDir)
	if variant == dataDir {
		t.Fatal("test path has no letter case to vary")
	}
	ws, err := store.AddWorkspace(db.Workspace{Name: "corrupt", Path: variant, CreatedByHarbor: true})
	if err != nil {
		t.Fatalf("add workspace: %v", err)
	}

	deleted, err := lc.Delete(ws.Name)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted.FolderRemoved {
		t.Fatal("delete removed harbor's own data through a case variant")
	}
}

// Rows written before the ownership column existed still resolve their managed
// folder, so upgrading does not strand every old workspace directory.
func TestDeleteRemovesALegacyManagedFolder(t *testing.T) {
	lc, store, dataDir := newTestLifecycle(t)
	path := filepath.Join(dataDir, "workspaces", "legacy")
	mustWriteFile(t, filepath.Join(path, "assets", "old.js"))

	if _, err := store.AddWorkspace(db.Workspace{Name: "legacy", Path: path}); err != nil {
		t.Fatalf("add workspace: %v", err)
	}

	deleted, err := lc.Delete("legacy")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !deleted.FolderRemoved {
		t.Fatal("delete did not recognize the legacy managed folder")
	}
	if exists(path) {
		t.Fatalf("legacy managed folder survived delete: %s", path)
	}
}

// The folder harbor lives in is never a workspace folder, whatever a caller or
// a slug hands over.
func TestCreateRefusesHarborOwnData(t *testing.T) {
	lc, _, dataDir := newTestLifecycle(t)
	sentinel := filepath.Join(dataDir, "harbor.db")
	mustWriteFile(t, sentinel)

	for _, dir := range []string{
		dataDir,
		filepath.Join(dataDir, "workspaces"),
		filepath.Join(dataDir, "store"),
	} {
		if _, err := lc.Create(Create{DisplayName: "x", Dir: dir}); err == nil {
			t.Fatalf("create accepted harbor's own folder %s", dir)
		}
	}
	if !exists(sentinel) {
		t.Fatal("a refused create touched harbor's data dir")
	}
}

// A leftover folder in the managed tree is a leftover, not a workspace to
// adopt: the new workspace must not inherit whatever is in it.
func TestCreateRefusesALeftoverManagedFolder(t *testing.T) {
	lc, _, dataDir := newTestLifecycle(t)
	leftover := filepath.Join(dataDir, "workspaces", "stale", "assets", "old.js")
	mustWriteFile(t, leftover)

	if _, err := lc.Create(Create{DisplayName: "stale"}); err == nil {
		t.Fatal("create adopted a leftover managed folder")
	}
	if !exists(leftover) {
		t.Fatal("the refused create removed the leftover folder")
	}
}

func TestCreateRequiresAName(t *testing.T) {
	lc, _, _ := newTestLifecycle(t)
	if _, err := lc.Create(Create{DisplayName: "   "}); err == nil {
		t.Fatal("create accepted a blank name")
	}
}
