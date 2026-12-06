package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/workspaces"
)

var workspaceDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a workspace",
	Long: `Delete a workspace, its harbor-managed files, and its row.

Removes the workspace row (cascading to its pages and folder bindings), the
managed artifact directory, and the workspace folder when harbor created that
folder. A folder you supplied with --dir that already existed is left on disk
with every file in it.

The deletion is irreversible. It prompts for confirmation unless --force is
given, and refuses to run without a terminal to prompt on: pass --force for
scripts. --json only changes the output format, never the confirmation.

Examples:
  harbor workspace delete "sql-for-research"
  harbor workspace delete "jump-start-a-car" --force`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		name := args[0]

		wsStore, err := s.Workspace(name)
		if err != nil {
			return fmt.Errorf("workspace %q not found\n  Use 'harbor workspace list' to see available workspaces", name)
		}
		ws := wsStore.Workspace()

		force, _ := cmd.Flags().GetBool("force")
		if !force {
			confirmed, err := confirmWorkspaceDelete(ws, os.Stdin, stdinIsTerminal())
			if err != nil {
				return err
			}
			if !confirmed {
				if jsonEnabled(cmd) {
					printJSON(map[string]any{"deleted": false, "cancelled": true, "name": ws.Name})
					return nil
				}
				fmt.Println("  Cancelled.")
				return nil
			}
		}

		// The lifecycle module owns the teardown: the row, the managed store,
		// and the workspace folder only when harbor created it.
		deleted, err := workspaces.New(s, serverid.DataDir()).Delete(ws.Name)
		if err != nil {
			return err
		}

		notifyServer("workspace:"+ws.Name, "changed", 0)
		notifyServer("home", "changed", 0)

		if jsonEnabled(cmd) {
			printJSON(map[string]any{
				"deleted":        true,
				"name":           ws.Name,
				"path":           deleted.Path,
				"folder_removed": deleted.FolderRemoved,
				"store_removed":  deleted.StoreRemoved,
			})
			return nil
		}

		fmt.Println()
		fmt.Printf("  ✓ Deleted workspace: %s\n", ws.DisplayName())
		switch {
		case deleted.FolderRemoved:
			fmt.Printf("    Removed folder: %s\n", deleted.Path)
		case deleted.Path != "":
			fmt.Printf("    Left folder in place: %s\n", deleted.Path)
			if !ws.CreatedByHarbor {
				fmt.Println("    Harbor did not create it, so its files are untouched.")
			}
		}
		fmt.Println()

		return nil
	},
}

// confirmWorkspaceDelete asks before an irreversible delete. A missing keyboard
// is not consent: with no terminal the caller gets an error, so a script that
// checks only the exit code cannot read a skipped prompt as a successful
// delete. An answer from a real terminal is final either way.
func confirmWorkspaceDelete(ws db.Workspace, in io.Reader, interactive bool) (bool, error) {
	if !interactive {
		return false, fmt.Errorf("refusing to delete %q: no terminal to confirm on\n  This cannot be undone. Re-run with --force to skip the prompt", ws.Name)
	}

	fmt.Fprintln(os.Stderr)
	fmt.Fprintf(os.Stderr, "  Delete workspace %q?\n", ws.DisplayName())
	fmt.Fprintf(os.Stderr, "  Path: %s\n", ws.Path)
	fmt.Fprintln(os.Stderr, "  Harbor removes this folder only if it created it.")
	fmt.Fprintln(os.Stderr)
	fmt.Fprint(os.Stderr, "  This cannot be undone. Continue? [y/N] ")

	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && answer == "" {
		return false, nil // ctrl-D on a real terminal: an answer, not a failure
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// stdinIsTerminal reports whether a human can answer a prompt. A pipe, a file,
// or /dev/null cannot. Git Bash on Windows hands a Go program a Cygwin pty,
// which Windows reports as a pipe, so it needs the second check.
func stdinIsTerminal() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func init() {
	workspaceCmd.AddCommand(workspaceDeleteCmd)
	workspaceDeleteCmd.Flags().Bool("force", false, "Skip confirmation prompt")
}
