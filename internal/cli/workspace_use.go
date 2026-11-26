package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
)

var workspaceUseCmd = &cobra.Command{
	Use:   "use <name>",
	Short: "Set the current workspace",
	Long: `Set the current workspace so subsequent commands default to it
without needing --workspace.

Examples:
  harbor workspace use "sql-for-research"
  harbor workspace use "yoga"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		name := args[0]

		wsStore, err := s.Workspace(name)
		if err != nil {
			return fmt.Errorf("workspace %q not found\n  Use 'harbor workspace list' to see available workspaces", name)
		}
		ws := wsStore.Workspace()

		if err := s.SetCurrentWorkspace(name); err != nil {
			return formatError("failed to set current workspace", err)
		}

		if jsonEnabled(cmd) {
			printJSON(ws)
			return nil
		}

		fmt.Println()
		fmt.Printf("  ✓ Current workspace: %s\n", ws.DisplayName())
		fmt.Println()
		return nil
	},
}

var workspaceCurrentCmd = &cobra.Command{
	Use:   "current",
	Short: "Show the current workspace",
	Long: `Print the current workspace name. When none is set, show a hint to pick one.

A folder binding outranks the current workspace, so this also reports the
binding that governs the current directory.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		name, err := s.CurrentWorkspace()
		if err != nil {
			return formatError("failed to get current workspace", err)
		}

		var here db.Binding
		hasHere := false
		if cwd, err := os.Getwd(); err == nil && cwd != "" {
			h, ok, err := s.BindingForDir(cwd)
			if err != nil {
				return formatError("failed to read folder bindings", err)
			}
			here, hasHere = h, ok
		}

		if name == "" {
			return printNoCurrentWorkspace(cmd, here, hasHere)
		}

		wsStore, err := s.Workspace(name)
		if err != nil {
			// Workspace was deleted — clear the stale reference
			_ = s.SetCurrentWorkspace("")
			return printNoCurrentWorkspace(cmd, here, hasHere)
		}
		ws := wsStore.Workspace()

		if jsonEnabled(cmd) {
			type currentJSON struct {
				db.Workspace
				Binding *db.Binding `json:"binding,omitempty"`
			}
			out := currentJSON{Workspace: ws}
			if hasHere {
				out.Binding = &here
			}
			printJSON(out)
			return nil
		}

		fmt.Println()
		fmt.Printf("  Current workspace: %s\n", ws.DisplayName())
		if hasHere {
			// The binding governs commands here even when it matches the
			// current workspace, so report it either way.
			suffix := ""
			if here.Workspace != ws.Name {
				suffix = "; overrides the current workspace"
			}
			fmt.Printf("  Folder binding:    %s (governs %s%s)\n", here.Workspace, here.Folder, suffix)
		}
		fmt.Println()
		return nil
	},
}

// printNoCurrentWorkspace reports the unset state, still telling the truth when
// a folder binding gives commands somewhere to go.
func printNoCurrentWorkspace(cmd *cobra.Command, here db.Binding, hasHere bool) error {
	if jsonEnabled(cmd) {
		if !hasHere {
			printJSON(nil)
			return nil
		}
		printJSON(map[string]any{"current": nil, "binding": here})
		return nil
	}
	fmt.Println()
	fmt.Println("  No current workspace set.")
	if hasHere {
		fmt.Printf("  Folder binding:    %s — commands in %s resolve through it.\n", here.Workspace, here.Folder)
	}
	fmt.Println("  Use 'harbor workspace use <name>' to set one.")
	fmt.Println()
	return nil
}

func init() {
	workspaceCmd.AddCommand(workspaceUseCmd)
	workspaceCmd.AddCommand(workspaceCurrentCmd)
}
