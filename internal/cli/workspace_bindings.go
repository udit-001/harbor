package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/folders"
)

// workspaceBindingsCmd makes bindings readable. Bind, unbind, and this list are
// the whole surface: state an agent can write is state it can inspect.
var workspaceBindingsCmd = &cobra.Command{
	Use:   "bindings",
	Short: "List folder → workspace bindings",
	Long: `The binding that governs your current directory is marked with *.

A binding covers its folder and everything below it, and outranks the current
workspace. Remove one with 'harbor workspace unbind --dir <folder>'.

Examples:
  harbor workspace bindings
  harbor workspace bindings --json`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		bindings, err := s.Bindings()
		if err != nil {
			return formatError("failed to list folder bindings", err)
		}

		cwd, _ := os.Getwd()
		var here db.Binding
		hasHere := false
		if cwd != "" {
			here, hasHere, err = s.BindingForDir(cwd)
			if err != nil {
				return formatError("failed to read folder bindings", err)
			}
		}

		if jsonEnabled(cmd) {
			type bindingJSON struct {
				Folder      string `json:"folder"`
				Workspace   string `json:"workspace"`
				AppliesHere bool   `json:"applies_here"`
			}
			result := make([]bindingJSON, len(bindings))
			for i, b := range bindings {
				result[i] = bindingJSON{
					Folder:      b.Folder,
					Workspace:   b.Workspace,
					AppliesHere: hasHere && folders.Same(b.Folder, here.Folder),
				}
			}
			printJSON(result)
			return nil
		}

		fmt.Println()
		if len(bindings) == 0 {
			fmt.Println("  No folder bindings.")
			if cwd != "" {
				fmt.Printf("  Commands in %s resolve through the current workspace.\n", cwd)
			}
			fmt.Println("  Bind a folder with: harbor workspace bind <name>")
			fmt.Println()
			return nil
		}

		fmt.Printf("  %d folder binding(s)\n\n", len(bindings))
		// One line per binding: folder paths are the key an unbind needs, and
		// a column table would truncate them.
		for _, b := range bindings {
			marker := " "
			if hasHere && folders.Same(b.Folder, here.Folder) {
				marker = "*"
			}
			fmt.Printf("  %s %s → %s\n", marker, b.Folder, b.Workspace)
		}
		if hasHere {
			fmt.Printf("\n  * covers %s\n", cwd)
		} else if cwd != "" {
			fmt.Printf("\n  No binding covers %s — it resolves through the current workspace.\n", cwd)
		}
		fmt.Println()
		return nil
	},
}

func init() {
	workspaceCmd.AddCommand(workspaceBindingsCmd)
}
