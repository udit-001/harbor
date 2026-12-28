package cli

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestWorkspaceFlagHasWShorthand(t *testing.T) {
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if f := cmd.Flags().Lookup("workspace"); f != nil && f.Shorthand != "w" {
			t.Errorf("%s: --workspace shorthand = %q, want %q", cmd.CommandPath(), f.Shorthand, "w")
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)
}
