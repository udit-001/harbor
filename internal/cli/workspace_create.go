package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/workspaces"
)

var workspaceCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new workspace",
	Long: `Create a new workspace and make it the current workspace.

The workspace is a directory under your data directory's workspaces/ containing
an assets/ directory seeded with default files (copy-code.js and the Inter
font). Creating from a project folder also binds that folder to the workspace.
Pass --description so later sessions know what belongs here.

Use '--dir <path>' to place the workspace in a folder of your own. An existing
folder is used as-is, and harbor leaves it alone when the workspace is deleted.

Examples:
  harbor workspace create "Payroll App" --description "payroll dashboard and reports"
  harbor workspace create "Design System" --dir ./my-workspace`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)

		customDir, _ := cmd.Flags().GetString("dir")
		topic, _ := cmd.Flags().GetString("topic")
		description, _ := cmd.Flags().GetString("description")

		// The lifecycle module owns the folder: it resolves the absolute path,
		// creates only what is missing, and records whether harbor made the
		// folder. The CLI only prints what came back.
		ws, err := workspaces.New(s, serverid.DataDir()).Create(workspaces.Create{
			DisplayName: args[0],
			Topic:       topic,
			Description: description,
			Dir:         customDir,
		})
		if err != nil {
			return formatError("failed to create workspace", err)
		}

		// Auto-set as current workspace, and auto-bind the folder harbor was
		// run from: creating a workspace from a project directory is the
		// one-time setup that makes later commands need no --workspace.
		_ = s.SetCurrentWorkspace(ws.Name)
		boundFolder := ""
		if folder, berr := s.BindCwd(ws.Name); berr != nil {
			fmt.Printf("  ⚠ Could not bind this folder to %s (%v)\n", ws.Name, berr)
			fmt.Printf("    Bind it later with: harbor workspace bind %s\n", ws.Name)
		} else {
			boundFolder = folder
		}

		notifyServer("home", "changed", 0)

		fmt.Println()
		fmt.Printf("  ✓ Created workspace: %s\n", ws.DisplayName())
		fmt.Printf("    Path: %s\n", ws.Path)
		if !ws.CreatedByHarbor {
			fmt.Println("    Folder already existed — harbor adopted it and will not delete it")
		}
		if boundFolder != "" {
			fmt.Printf("    Bound: %s → %s\n", boundFolder, ws.Name)
		}
		fmt.Println()
		fmt.Println("  Next steps:")
		if boundFolder != "" {
			fmt.Println("    harbor page add <file> --description \"what it shows\"")
		} else {
			fmt.Println("    harbor page add <file> --workspace " + ws.Name + " --description \"what it shows\"")
		}
		fmt.Println("    harbor tag create <name> --description \"why it exists\"")
		if boundFolder != "" {
			fmt.Println("    harbor workspace unbind              # undo the binding for this folder")
		}
		fmt.Println()

		return nil
	},
}

func init() {
	workspaceCmd.AddCommand(workspaceCreateCmd)
	workspaceCreateCmd.Flags().String("dir", "", "Create workspace at a custom path")
	workspaceCreateCmd.Flags().String("topic", "", "Friendly display title for the workspace (default: the name you passed)")
	workspaceCreateCmd.Flags().String("description", "", "Semantic description of this body of work (powers disambiguation and search)")
}
