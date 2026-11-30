package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/serverid"
)

var stopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the running dashboard server",
	Long: `Stop this library's dashboard server.

Each library (data directory) records its own server, so this stops only the
server serving the library this command resolves. The recorded PID is probed
first: a process that is not this library's Harbor server is left running.

Examples:
  harbor stop
  HARBOR_DATA_DIR=~/labs harbor stop`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		dataDir := serverid.DataDir()

		id, err := serverid.Stop(dataDir)
		switch {
		case err == nil:
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"running": false, "message": "server stopped", "pid": id.PID, "dataDir": dataDir})
				return nil
			}
			fmt.Println()
			fmt.Printf("  Harbor server stopped (PID %d)\n", id.PID)
			fmt.Printf("  Library: %s\n", dataDir)
			fmt.Println()
			return nil

		case errors.Is(err, serverid.ErrNotRunning):
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"running": false, "message": "no server running", "dataDir": dataDir})
				return nil
			}
			fmt.Println()
			fmt.Printf("  No running Harbor server for %s\n", dataDir)
			fmt.Println()
			return nil

		default:
			return err
		}
	},
}

func init() {
	rootCmd.AddCommand(stopCmd)
}
