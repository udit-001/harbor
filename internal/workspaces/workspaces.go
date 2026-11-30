// Package workspaces owns the workspace lifecycle: the folder a workspace
// lives in, the row that names it, and the managed store directory that holds
// its artifacts.
//
// A caller hands over a display name and, optionally, a folder. This package
// resolves that folder to an absolute path, records whether harbor created it,
// and on delete removes only the folders that record says harbor owns. The
// database layer below it stores rows and never touches the filesystem, so no
// caller can point a RemoveAll at a path it did not earn.
package workspaces

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
)

// Lifecycle creates and deletes workspaces against one store and one data dir.
// The data dir holds the managed workspaces/ and store/ trees — the only trees
// harbor may create in, or remove from, without being told to.
type Lifecycle struct {
	store   *db.Store
	dataDir string
}

// New binds a lifecycle to the store that holds the rows and the data dir that
// holds the managed folders.
func New(store *db.Store, dataDir string) *Lifecycle {
	return &Lifecycle{store: store, dataDir: dataDir}
}

// Create describes a workspace to make.
type Create struct {
	DisplayName string // what the user typed; drives the slug and the default topic
	Topic       string // friendly title; defaults to DisplayName
	Description string
	Dir         string // "" = <dataDir>/workspaces/<slug>; a relative path resolves against the process cwd
}

// Create makes a workspace: resolve the folder, create it only when absent,
// seed the defaults, then insert the row. A failure after the folder was
// created removes that folder again, and only that folder.
//
// The returned Workspace carries CreatedByHarbor. A folder the caller supplied
// with --dir that already existed is adopted as-is, recorded as not harbor's,
// and left in place by Delete.
func (l *Lifecycle) Create(in Create) (db.Workspace, error) {
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		return db.Workspace{}, errors.New("workspace name is required")
	}

	slug := slugFor(name)
	if _, err := l.store.Workspace(slug); err == nil {
		return db.Workspace{}, fmt.Errorf("workspace %q already exists\n  Delete it first: harbor workspace delete %q", slug, slug)
	}

	path, err := l.folderFor(in.Dir, slug)
	if err != nil {
		return db.Workspace{}, err
	}
	created, err := ensureFolder(path)
	if err != nil {
		return db.Workspace{}, err
	}
	// The managed tree is harbor's alone: a folder there with no row is a
	// leftover, and adopting it would hand the new workspace the old files.
	if !created && in.Dir == "" {
		return db.Workspace{}, fmt.Errorf("workspace folder already exists: %s\n  Remove it, or create the workspace somewhere else with --dir", path)
	}
	if err := seed(path); err != nil {
		rollback(path, created)
		return db.Workspace{}, fmt.Errorf("seed workspace: %w", err)
	}

	topic := in.Topic
	if topic == "" {
		topic = name
	}
	ws, err := l.store.AddWorkspace(db.Workspace{
		Name:            slug,
		Topic:           topic,
		Description:     in.Description,
		Path:            path,
		CreatedByHarbor: created,
	})
	if err != nil {
		rollback(path, created)
		return db.Workspace{}, err
	}
	return ws, nil
}

// Deleted reports what Delete tore down.
type Deleted struct {
	Path          string // absolute folder path, as recorded
	FolderRemoved bool   // the workspace folder was harbor's and is gone
	StoreRemoved  bool   // the managed artifacts directory was removed
}

// Delete removes a workspace row, its managed artifacts directory, and its
// folder when harbor created that folder. An adopted folder keeps every file.
func (l *Lifecycle) Delete(name string) (Deleted, error) {
	w, err := l.store.GetWorkspaceByName(name)
	if err != nil {
		return Deleted{}, fmt.Errorf("workspace %q not found", name)
	}

	path, removeFolder := l.teardownTarget(w)

	if err := l.store.DeleteWorkspace(w.ID); err != nil {
		return Deleted{}, fmt.Errorf("delete workspace row: %w", err)
	}
	if current, _ := l.store.CurrentWorkspace(); current == w.Name {
		_ = l.store.SetCurrentWorkspace("")
	}

	out := Deleted{Path: path}
	if removeFolder {
		if err := os.RemoveAll(path); err != nil {
			return out, fmt.Errorf("remove workspace folder %s: %w", path, err)
		}
		out.FolderRemoved = true
	}

	// The managed store is harbor's by definition: page artifacts live under
	// <dataDir>/store/<name>, so deleting the workspace must take them with it.
	// Left behind, they would be served again by the next workspace of the
	// same name.
	storeDir := artifacts.WorkspaceDir(l.dataDir, w.Name)
	if _, err := os.Stat(storeDir); err == nil {
		if err := os.RemoveAll(storeDir); err != nil {
			return out, fmt.Errorf("remove managed artifacts %s: %w", storeDir, err)
		}
		out.StoreRemoved = true
	}
	return out, nil
}

// teardownTarget decides what Delete may remove. The folder is harbor's when
// the row says harbor created it; rows written before that record existed are
// recognized structurally by the managed workspaces/<name> path. A folder that
// is protected, shared with another workspace, or merely adopted is left alone.
func (l *Lifecycle) teardownTarget(w db.Workspace) (path string, remove bool) {
	if w.Path == "" {
		return "", false
	}
	abs, err := filepath.Abs(w.Path)
	if err != nil {
		return w.Path, false
	}
	owned := w.CreatedByHarbor || abs == filepath.Join(l.dataDir, "workspaces", w.Name)
	if !owned || l.refusesTeardown(abs) != nil || l.sharedWith(abs, w.ID) {
		return abs, false
	}
	return abs, true
}

// sharedWith reports whether another workspace row points at the same folder.
// Deleting one workspace must not take a folder another one still uses.
func (l *Lifecycle) sharedWith(path string, id int64) bool {
	all, err := l.store.GetWorkspaces()
	if err != nil {
		return true // cannot tell: leave the folder
	}
	for _, other := range all {
		if other.ID == id || other.Path == "" {
			continue
		}
		if abs, err := filepath.Abs(other.Path); err == nil && abs == path {
			return true
		}
	}
	return false
}

// folderFor resolves the folder a workspace lives in: the caller's --dir when
// given, else the managed <dataDir>/workspaces/<slug>. The result is always
// absolute, so the row stays correct when delete runs from another directory.
func (l *Lifecycle) folderFor(dir, slug string) (string, error) {
	if dir == "" {
		dir = filepath.Join(l.dataDir, "workspaces", slug)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve workspace folder %q: %w", dir, err)
	}
	if err := l.refusesCreate(abs); err != nil {
		return "", err
	}
	return abs, nil
}

// refusesCreate rejects the folders harbor may never take over: a filesystem
// root, the data dir, and the managed trees under it. It is what stops a stray
// --dir from adopting harbor's own database directory.
func (l *Lifecycle) refusesCreate(path string) error {
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return fmt.Errorf("refusing to use %s as a workspace folder", path)
	}
	for _, own := range l.ownedTrees() {
		if path == own {
			return fmt.Errorf("refusing to use %s as a workspace folder: it is harbor's own data\n  Use a folder under %s or a project folder of your own", path, filepath.Join(l.dataDir, "workspaces"))
		}
	}
	return nil
}

// refusesTeardown rejects the folders harbor must never remove: its own trees
// and every ancestor that contains them, which is what a RemoveAll on the
// workspaces root would take with it.
func (l *Lifecycle) refusesTeardown(path string) error {
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return fmt.Errorf("refusing to remove %s", path)
	}
	for _, own := range l.ownedTrees() {
		if within(path, own) {
			return fmt.Errorf("refusing to remove %s: it contains harbor's own data", path)
		}
	}
	return nil
}

// ownedTrees are the folders harbor writes itself: the data dir and the two
// managed trees under it.
func (l *Lifecycle) ownedTrees() []string {
	return []string{
		filepath.Clean(l.dataDir),
		filepath.Join(l.dataDir, "workspaces"),
		filepath.Join(l.dataDir, "store"),
	}
}

// slugFor turns a display name into the workspace key. A name with no ASCII
// letters or digits (a Japanese title, say) still needs a stable key, so the
// slug falls back to a short hash of the name rather than collapsing to "".
func slugFor(name string) string {
	if slug := db.Slugify(name); slug != "" {
		return slug
	}
	sum := sha256.Sum256([]byte(name))
	return "ws-" + hex.EncodeToString(sum[:6])
}

// ensureFolder creates path when absent and reports whether it did. An existing
// directory is adopted as-is; an existing file is an error, never a reason to
// remove anything.
func ensureFolder(path string) (created bool, err error) {
	info, statErr := os.Stat(path)
	switch {
	case statErr == nil && info.IsDir():
		return false, nil
	case statErr == nil:
		return false, fmt.Errorf("%s exists and is not a directory", path)
	case !os.IsNotExist(statErr):
		return false, fmt.Errorf("inspect %s: %w", path, statErr)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return false, fmt.Errorf("create %s: %w", path, err)
	}
	return true, nil
}

// seed writes the workspace subdirectories and the default assets. Existing
// files are preserved, so adopting a folder never overwrites its contents.
func seed(path string) error {
	layout := db.NewLayout(path)
	for _, sub := range layout.Subdirs() {
		if err := os.MkdirAll(filepath.Join(layout.Root, sub), 0o755); err != nil {
			return fmt.Errorf("create %s directory: %w", sub, err)
		}
	}
	return db.SeedWorkspaceDefaults(layout)
}

// rollback removes a folder this create made. It never touches a folder that
// was already there.
func rollback(path string, created bool) {
	if created {
		_ = os.RemoveAll(path)
	}
}

// within reports whether child is parent or sits below it.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
