package db

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/udit-001/harbor/internal/folders"
)

// Workspace directory bindings map a project folder to the workspace its
// artifacts belong in. resolveWorkspace consults them before the global
// current-workspace setting: per-project truth outranks global convenience.
// One binding covers the bound folder and everything below it.

// BindWorkspaceDir maps folder (cleaned, absolute) to the named workspace.
// Re-binding a folder replaces the old mapping.
func (s *Store) BindWorkspaceDir(folder, workspaceName string) error {
	wsStore, err := s.Workspace(workspaceName)
	if err != nil {
		return fmt.Errorf("workspace %q not found\n  Use 'harbor workspace list' to see available workspaces", workspaceName)
	}
	wsID := wsStore.Workspace().ID
	folder = normalizeFolder(folder)
	if folder == "" {
		return fmt.Errorf("cannot bind an empty folder")
	}
	return s.Tx(func(tx *Store) error {
		all, err := tx.Bindings()
		if err != nil {
			return err
		}
		for _, b := range all {
			if b.Folder == folder || !folders.Same(b.Folder, folder) {
				continue
			}
			if _, err := tx.db.Exec(`DELETE FROM workspace_bindings WHERE folder_path = ?`, b.Folder); err != nil {
				return err
			}
		}
		_, err = tx.db.Exec(`INSERT INTO workspace_bindings (folder_path, workspace_id, created_at)
			VALUES (?, ?, ?)
			ON CONFLICT(folder_path) DO UPDATE SET workspace_id = excluded.workspace_id`,
			folder, wsID, nowTimestamp())
		return err
	})
}

// UnbindWorkspaceDir removes the binding written on folder itself, matching by
// folder identity. removed reports whether a row was there, so a repeated
// unbind can say so instead of pretending it deleted something.
func (s *Store) UnbindWorkspaceDir(folder string) (removed bool, err error) {
	folder = normalizeFolder(folder)
	if folder == "" {
		return false, nil
	}
	err = s.Tx(func(tx *Store) error {
		all, err := tx.Bindings()
		if err != nil {
			return err
		}
		for _, b := range all {
			if !folders.Same(b.Folder, folder) {
				continue
			}
			res, err := tx.db.Exec(`DELETE FROM workspace_bindings WHERE folder_path = ?`, b.Folder)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n > 0 {
				removed = true
			}
		}
		return nil
	})
	return removed, err
}

// Binding is one folder-to-workspace mapping.
//
// Folder is normalized (absolute, cleaned), so it is safe to print, compare,
// and hand back to the --dir flag.
type Binding struct {
	Folder    string `json:"folder"`
	Workspace string `json:"workspace"`
}

// Bindings returns every folder binding, ordered by folder path.
func (s *Store) Bindings() ([]Binding, error) {
	rows, err := s.db.Query(`SELECT b.folder_path, w.name FROM workspace_bindings b
		JOIN workspaces w ON w.id = b.workspace_id
		ORDER BY b.folder_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Binding
	for rows.Next() {
		var b Binding
		if err := rows.Scan(&b.Folder, &b.Workspace); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BindingForDir returns the binding that governs dir: the deepest binding on
// dir itself or on one of its ancestors, comparing by folder identity. ok is
// false when nothing governs dir.
func (s *Store) BindingForDir(dir string) (Binding, bool, error) {
	dir = normalizeFolder(dir)
	if dir == "" {
		return Binding{}, false, nil
	}
	all, err := s.Bindings()
	if err != nil {
		return Binding{}, false, err
	}
	var best Binding
	found := false
	for _, b := range all {
		if !b.governs(dir) {
			continue
		}
		if !found || len(b.Folder) > len(best.Folder) {
			best, found = b, true
		}
	}
	return best, found, nil
}

// BindingOnDir returns the binding written on dir itself, ignoring any binding
// on a parent folder. Matching is by folder identity. Unbind needs this:
// removing a folder's binding must never reach up and delete a parent's.
func (s *Store) BindingOnDir(dir string) (Binding, bool, error) {
	if normalizeFolder(dir) == "" {
		return Binding{}, false, nil
	}
	all, err := s.Bindings()
	if err != nil {
		return Binding{}, false, err
	}
	for _, b := range all {
		if folders.Same(b.Folder, dir) {
			return b, true, nil
		}
	}
	return Binding{}, false, nil
}

// WorkspaceForDir returns the name of the workspace bound to dir or any of
// its ancestors — the deepest (longest path) match wins. Empty string when
// nothing binds.
func (s *Store) WorkspaceForDir(dir string) (string, error) {
	b, ok, err := s.BindingForDir(dir)
	if err != nil || !ok {
		return "", err
	}
	return b.Workspace, nil
}

// governs reports whether the binding covers dir itself or anything below it.
func (b Binding) governs(dir string) bool {
	return folders.Contains(dir, b.Folder)
}

// BindCwd binds the caller's current working directory to the named
// workspace. Convenience for `workspace bind`.
func (s *Store) BindCwd(workspaceName string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if err := s.BindWorkspaceDir(cwd, workspaceName); err != nil {
		return "", err
	}
	return normalizeFolder(cwd), nil
}

// normalizeFolder makes a folder absolute and clean for storage and display.
func normalizeFolder(folder string) string {
	if folder == "" {
		return ""
	}
	abs, err := filepath.Abs(folder)
	if err != nil {
		return ""
	}
	return filepath.Clean(abs)
}
