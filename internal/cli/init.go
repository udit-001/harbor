package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/config"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/serverid"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize harbor: create config and database",
	Long: `Set up harbor on this machine.

Creates the config file (harbor.toml) and the SQLite database. The database
lives in your data directory (default ~/.harbor, or HARBOR_DATA_DIR when set).

This command is idempotent: if everything already exists it is left
untouched (use --force to recreate the database). Workspaces are
created separately with 'harbor workspace create <name>'.

Examples:
  harbor init                # Set up harbor
  harbor init --force        # Recreate the database from scratch`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("force")
		// Resolve through the shared resolver so init always writes the library
		// the rest of the CLI reads — an env override included.
		dataDir := serverid.DataDir()

		// Step 1: ensure config file exists
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("config error: %w", err)
		}
		if cfg == nil {
			cfg = &config.Config{DataDir: config.DefaultDataDir()}
			if err := config.Save(cfg); err != nil {
				return fmt.Errorf("create config: %w", err)
			}
			fmt.Printf("  ✓ Created config: %s\n", config.Path())
		} else {
			fmt.Printf("  • Config exists: %s\n", config.Path())
		}
		fmt.Printf("  • Data directory: %s\n", dataDir)

		// Step 2: ensure data directory and database exist
		dbPath := filepath.Join(dataDir, "harbor.db")
		if _, statErr := os.Stat(dbPath); statErr == nil {
			if force {
				// A live server holds this database open; deleting it would
				// leave it writing to an unlinked file.
				if id, ok := serverid.Current(dataDir); ok && id.Running() {
					return fmt.Errorf("server (PID %d) is still serving %s: run 'harbor stop' before --force", id.PID, dataDir)
				}
				for _, suffix := range []string{"", "-wal", "-shm"} {
					if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
						return fmt.Errorf("remove existing database: %w", err)
					}
				}
				s, err := db.Open(dbPath)
				if err != nil {
					return fmt.Errorf("create database: %w", err)
				}
				_ = s.Close()
				fmt.Printf("  ✓ Recreated database: %s\n", dbPath)
			} else {
				fmt.Printf("  • Database already initialized: %s\n", dbPath)
			}
		} else {
			s, err := db.Open(dbPath)
			if err != nil {
				return fmt.Errorf("create database: %w", err)
			}
			_ = s.Close()
			fmt.Printf("  ✓ Created database: %s\n", dbPath)
		}

		fmt.Println()
		offerSkillInstall()
		fmt.Println()
		fmt.Println("  Next steps:")
		fmt.Println("    harbor workspace create \"Your topic\"")
		fmt.Println()

		return nil
	},
}

func init() {
	rootCmd.AddCommand(initCmd)
	initCmd.Flags().Bool("force", false, "Recreate the database if it exists")
}
