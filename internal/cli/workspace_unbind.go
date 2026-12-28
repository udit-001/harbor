package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
)

// workspaceUnbindCmd is the inverse of `workspace bind`: it removes the binding
// written on this folder so commands here fall back to the current workspace.
// The pair is deliberate — a binding the agent can create but not remove is
// state it cannot repair.
var workspaceUnbindCmd = &cobra.Command{
	Use:   "unbind",
	Short: "Remove this folder's workspace binding",
	Long: `Remove the binding on your current directory (or --dir). Commands run in that
folder fall back to the current workspace.

Unbinding is exact. It removes the binding written on that folder and leaves
any parent folder's binding in place; on a case-insensitive platform, a
letter-case difference is the same folder. When a parent's binding still covers
the folder, the error names the folder to unbind instead. Unbinding a folder
with no binding succeeds and says so, so a retry is safe.

Examples:
  cd ~/Dev/payroll && harbor workspace unbind
  harbor workspace unbind --dir ~/notes/research`,
	Args: cobra.NoArgs,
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

		exact, ok, err := s.BindingOnDir(dir)
		if err != nil {
			return formatError("failed to read folder bindings", err)
		}
		if !ok {
			covering, covered, err := s.BindingForDir(dir)
			if err != nil {
				return formatError("failed to read folder bindings", err)
			}
			if covered {
				return fmt.Errorf("%s has no binding of its own\n  It is covered by the binding on %s → %s\n  Run 'harbor workspace unbind --dir %s' to remove that one",
					dir, covering.Folder, covering.Workspace, covering.Folder)
			}
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"folder": dir, "unbound": false})
				return nil
			}
			fmt.Println()
			fmt.Printf("  • %s is not bound to a workspace — nothing to remove.\n", dir)
			fmt.Println()
			return nil
		}

		removed, err := s.UnbindWorkspaceDir(dir)
		if err != nil {
			return formatError("failed to remove the folder binding", err)
		}
		if !removed {
			return fmt.Errorf("binding on %s disappeared while unbinding — run 'harbor workspace bindings' to see the current ones", exact.Folder)
		}

		if jsonEnabled(cmd) {
			printJSON(struct {
				db.Binding
				Unbound bool `json:"unbound"`
			}{Binding: exact, Unbound: true})
			return nil
		}
		fmt.Println()
		fmt.Printf("  ✓ Unbound %s (was → %s)\n", exact.Folder, exact.Workspace)
		fmt.Printf("    Commands here now resolve through the current workspace.\n")
		fmt.Printf("    Re-bind with: harbor workspace bind %s\n", exact.Workspace)
		fmt.Println()
		return nil
	},
}

func init() {
	workspaceCmd.AddCommand(workspaceUnbindCmd)
	workspaceUnbindCmd.Flags().String("dir", "", "Unbind this folder instead of the current one")
}
