package cli

import (
	"fmt"
	"os"

	"github.com/udit-001/harbor/internal/db"
)

// resolveWorkspace returns a WorkspaceStore for the named (or current
// auto-selected) workspace. It mirrors the legacy behaviour that used to live
// next to the lesson commands, preserved here because several surviving
// workspace-scoped commands depend on it. The error messages deliberately name
// the exact follow-up command to run.
func resolveWorkspace(s *db.Store, name string) (*db.WorkspaceStore, error) {
	if name != "" {
		ws, err := s.Workspace(name)
		if err != nil {
			return nil, fmt.Errorf("workspace %q not found\n  Use 'harbor workspace create %q --description \"...\"' to make it", name, name)
		}
		return ws, nil
	}

	// Directory binding: a folder bound to a workspace (once, via `workspace
	// bind` or by creating the workspace inside it) resolves for everything
	// below it. Per-project truth outranks the global current-workspace setting.
	// A binding that cannot be read, or that names a workspace that is gone,
	// fails the command: falling through would file the artifact somewhere else.
	bound, berr := s.WorkspaceForDir(cwdOrFallback())
	if berr != nil {
		return nil, formatError("failed to read folder bindings", berr)
	}
	if bound != "" {
		ws, err := s.Workspace(bound)
		if err != nil {
			return nil, fmt.Errorf("this folder is bound to workspace %q, which no longer exists\n  Re-bind it: harbor workspace bind <name>\n  Or remove it: harbor workspace unbind", bound)
		}
		return ws, nil
	}

	current, err := s.CurrentWorkspace()
	if err != nil {
		return nil, formatError("failed to get current workspace", err)
	}
	if current != "" {
		ws, err := s.Workspace(current)
		if err == nil {
			return ws, nil
		}
		_ = s.SetCurrentWorkspace("")
	}

	workspaces, err := s.GetWorkspaces()
	if err != nil {
		return nil, formatError("failed to list workspaces", err)
	}

	switch len(workspaces) {
	case 0:
		return nil, fmt.Errorf("no workspaces found\n  Create one from your project folder: harbor workspace create \"<name>\" --description \"<what this work is>\"")
	case 1:
		return s.Workspace(workspaces[0].Name)
	default:
		return nil, fmt.Errorf("no current workspace set. You have %d workspaces:\n  Set one:       harbor workspace use <name>\n  Pin this folder: harbor workspace bind <name>\n  Or pass -w <name> for this command only", len(workspaces))
	}
}

// cwdOrFallback returns the caller's working directory, or "" when it cannot
// be read (binding lookup then simply skips).
func cwdOrFallback() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}
