package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/config"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/server"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/urls"
	"github.com/udit-001/harbor/internal/version"
)

// startDaemon re-execs this binary as the background server for dataDir. The
// library is passed explicitly so the child serves exactly what the parent
// resolved, and records the same pidfile the parent will look for.
func startDaemon(port int, dataDir string) (*exec.Cmd, error) {
	args := []string{
		os.Args[0], "start",
		"--port", strconv.Itoa(port),
		"--no-open",
		"--daemon",
	}
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = nil
	c.Stdout = nil
	c.Stderr = nil
	c.Env = append(os.Environ(), "HARBOR_DATA_DIR="+dataDir)
	detachDaemon(c)
	if err := c.Start(); err != nil {
		return nil, err
	}
	return c, nil
}

const defaultPort = config.DefaultPort

var startFlags struct {
	port       int
	noOpen     bool
	foreground bool
	background bool
	daemon     bool
	devCSS     bool
}

var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the web UI dashboard",
	Long: `Start a local web server with a read-only dashboard.

Each library (data directory) has its own server and its own pidfile. If the
server for this library is already running, prints its URL and returns.
Otherwise, starts the server in the background and prints the URL.

The dashboard opens on the current workspace if one is set,
otherwise on the main dashboard page.

Examples:
  harbor start
  harbor start --port 9090
  harbor start --foreground`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		dataDir := serverid.DataDir()
		s := mustStore(cmd)
		port := resolvePort(cmd)

		// Reuse the server already serving this library, and only this one.
		if id, ok := serverid.Current(dataDir); ok && id.Running() {
			url := dashboardURL(s, id.Port)
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"url": url, "running": true, "port": id.Port, "dataDir": dataDir})
				return nil
			}
			fmt.Println()
			fmt.Printf("  Harbor dashboard already running for %s (%s)\n", dataDir, version.DisplayVersion())
			fmt.Printf("  %s\n", url)
			fmt.Println()
			return nil
		}

		background := startFlags.background && !startFlags.foreground
		if background && !startFlags.daemon {
			c, err := startDaemon(port, dataDir)
			if err != nil {
				return fmt.Errorf("failed to start background server: %w", err)
			}

			id := serverid.Identity{DataDir: dataDir, Port: port, PID: c.Process.Pid}
			if err := id.Wait(daemonReadyTimeout); err != nil {
				return fmt.Errorf("background server failed to come up: %w", err)
			}

			url := dashboardURL(s, port)
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"url": url, "running": true, "port": port, "pid": c.Process.Pid, "dataDir": dataDir})
				return nil
			}
			fmt.Println()
			fmt.Printf("  Harbor server started in background (%s, PID: %d)\n", version.DisplayVersion(), c.Process.Pid)
			fmt.Printf("  Library: %s\n", dataDir)
			fmt.Printf("  %s\n", url)
			fmt.Println()
			return nil
		}

		if !startFlags.daemon {
			fmt.Println()
			fmt.Println("  Starting Harbor dashboard...")
			fmt.Println()
		}

		self := serverid.Identity{DataDir: dataDir, Port: port, PID: os.Getpid()}
		err := server.Start(server.Config{
			Port:    port,
			DB:      s,
			DataDir: dataDir,
			NoOpen:  startFlags.noOpen,
			Silent:  startFlags.daemon,
			DevCSS:  startFlags.devCSS,
			OnListen: func() error {
				return serverid.Write(self)
			},
		})
		// A clean shutdown leaves no record behind, so a later start, stop, or
		// upgrade never mistakes this library's dead server for a live one.
		_ = serverid.Clear(self)
		return err
	},
}

// resolvePort picks the port: explicit --port flag wins, otherwise the
// config file value, otherwise the default (9090). The port is an identity
// decision (pinned shortcuts record this origin), so there is no auto-increment.
func resolvePort(cmd *cobra.Command) int {
	if cmd.Flags().Changed("port") {
		return startFlags.port
	}
	cfg, err := config.Load()
	if err == nil && cfg != nil && cfg.Port != 0 {
		return cfg.Port
	}
	return defaultPort
}

func init() {
	rootCmd.AddCommand(startCmd)
	startCmd.Flags().IntVar(&startFlags.port, "port", defaultPort, "HTTP server port")
	startCmd.Flags().BoolVar(&startFlags.noOpen, "no-open", false, "Don't auto-open browser")
	startCmd.Flags().BoolVarP(&startFlags.foreground, "foreground", "f", false, "Run server in foreground")
	startCmd.Flags().BoolVarP(&startFlags.background, "background", "b", true, "Run server in background")
	startCmd.Flags().BoolVar(&startFlags.daemon, "daemon", false, "")
	startCmd.Flags().BoolVar(&startFlags.devCSS, "dev-css", false, "Serve CSS from disk (dev mode; run from project root)")
	startCmd.Flags().MarkHidden("daemon")
}

const daemonReadyTimeout = 5 * time.Second

// dashboardURL returns the URL for the dashboard, preferring the current workspace.
func dashboardURL(s *db.Store, port int) string {
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	current, err := s.CurrentWorkspace()
	if err != nil || current == "" {
		return base + "/"
	}
	// Verify the workspace exists
	_, err = s.Workspace(current)
	if err != nil {
		return base + "/"
	}
	return base + urls.Workspace(current)
}
