package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
)

// workspaceBindCmd maps the caller's current folder (or --dir) to a
// workspace. After binding, workspace-scoped commands in that folder tree
// need no --workspace: resolveWorkspace finds the deepest matching binding.
var workspaceBindCmd = &cobra.Command{
	Use:   "bind <name>",
	Short: "Bind this folder to a workspace",
	Long: `Map your current directory (or --dir) to a workspace. After binding,
commands run anywhere inside that folder resolve to the workspace without
--workspace — per-project truth outranks the global current-workspace setting.

Re-binding a folder replaces its mapping. Remove it with 'harbor workspace
unbind', and see every mapping with 'harbor workspace bindings'.

Examples:
  cd ~/Dev/payroll && harbor workspace bind payroll-app
  harbor workspace bind research --dir ~/notes/research
  harbor workspace bind research --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		dir, _ := cmd.Flags().GetString("dir")
		if dir == "" {
			cwd, err := os.Getwd()
			if err != nil {
				return formatError("cannot read the current directory", err)
			}
			dir = cwd
		}
		// Re-binding replaces the mapping. Say so, and name what it was: a
		// silent replacement is how a page lands in the last workspace someone
		// created rather than the one this project belongs to.
		previous := ""
		if prev, ok, err := s.BindingOnDir(dir); err != nil {
			return formatError("failed to read folder bindings", err)
		} else if ok {
			previous = prev.Workspace
		}

		if err := s.BindWorkspaceDir(dir, args[0]); err != nil {
			return err
		}
		bound, _, err := s.BindingOnDir(dir)
		if err != nil {
			return formatError("failed to read folder bindings", err)
		}

		if jsonEnabled(cmd) {
			type bindResult struct {
				db.Binding
				Bound             bool   `json:"bound"`
				PreviousWorkspace string `json:"previous_workspace,omitempty"`
			}
			result := bindResult{Binding: bound, Bound: true}
			if previous != "" && previous != bound.Workspace {
				result.PreviousWorkspace = previous
			}
			printJSON(result)
			return nil
		}

		fmt.Println()
		fmt.Printf("  ✓ Bound %s → %s\n", bound.Folder, bound.Workspace)
		if previous != "" && previous != args[0] {
			fmt.Printf("    Replaced the previous binding (was → %s).\n", previous)
		}
		fmt.Printf("    Commands run inside it now default to this workspace.\n")
		fmt.Printf("    All bindings: harbor workspace bindings\n")
		fmt.Println()
		return nil
	},
}

func init() {
	workspaceCmd.AddCommand(workspaceBindCmd)
	workspaceBindCmd.Flags().String("dir", "", "Bind this folder instead of the current one")
}
