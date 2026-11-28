package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/config"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/server"
	"github.com/udit-001/harbor/internal/urls"
	"github.com/udit-001/harbor/internal/version"
)

func startDaemon(port int) (*exec.Cmd, error) {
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
	// Propagate the resolved data dir to the daemon child explicitly, so it
	// opens the same database the invoking CLI used — resilient to HOME/XDG
	// differences between the parent shell and the re-exec'd child.
	c.Env = append(os.Environ(), "HARBOR_DATA_DIR="+resolveDataDir())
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

If a server is already running, prints its URL and returns.
Otherwise, starts the server in the background and prints the URL.

The dashboard opens on the current workspace if one is set,
otherwise on the main dashboard page.

Examples:
  harbor start
  harbor start --port 9090
  harbor start --foreground`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		port := resolvePort(cmd)

		// Check if server is already running
		if info, err := readPidFile(); err == nil && isServerRunning(*info) {
			url := dashboardURL(s, info.Port)
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"url": url, "running": true, "port": info.Port})
				return nil
			}
			fmt.Println()
			fmt.Printf("  Harbor dashboard already running (%s)\n", version.DisplayVersion())
			fmt.Printf("  %s\n", url)
			fmt.Println()
			return nil
		}

		background := startFlags.background && !startFlags.foreground
		if background && !startFlags.daemon {
			c, err := startDaemon(port)
			if err != nil {
				return fmt.Errorf("failed to start background server: %w", err)
			}

			info := pidInfo{Port: port, PID: c.Process.Pid}
			if err := waitForServer(info, daemonReadyTimeout); err != nil {
				return fmt.Errorf("background server failed to come up: %w", err)
			}

			url := dashboardURL(s, port)
			if jsonEnabled(cmd) {
				printJSON(map[string]any{"url": url, "running": true, "port": port})
				return nil
			}
			fmt.Println()
			fmt.Printf("  Harbor server started in background (%s, PID: %d)\n", version.DisplayVersion(), c.Process.Pid)
			fmt.Printf("  %s\n", url)
			fmt.Println()
			return nil
		}

		if !startFlags.daemon {
			fmt.Println()
			fmt.Println("  Starting Harbor dashboard...")
			fmt.Println()
		}

		return server.Start(server.Config{
			Port:    port,
			DB:      s,
			DataDir: resolveDataDir(),
			NoOpen:  startFlags.noOpen,
			Silent:  startFlags.daemon,
			DevCSS:  startFlags.devCSS,
			OnListen: func() error {
				return writePidFile(pidInfo{Port: port, PID: os.Getpid()})
			},
		})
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

// pidInfo represents the server.pid file content.
type pidInfo struct {
	Port int `json:"port"`
	PID  int `json:"pid"`
}

func readPidFile() (*pidInfo, error) {
	pidPath := config.PidPath()
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return nil, err
	}
	var info pidInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func writePidFile(info pidInfo) error {
	if err := os.MkdirAll(config.ConfigDir(), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return os.WriteFile(config.PidPath(), data, 0o644)
}

const daemonReadyTimeout = 5 * time.Second

var readinessClient = &http.Client{
	Timeout: 250 * time.Millisecond,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func waitForServer(info pidInfo, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready, err := probeServer(ctx, info)
		if err == nil {
			if ready {
				return nil
			}
			return fmt.Errorf("port %d is in use by another server; choose a different port with --port", info.Port)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Harbor did not respond on port %d within %s: %w", info.Port, timeout, err)
		case <-ticker.C:
		}
	}
}

func isServerRunning(info pidInfo) bool {
	ready, err := probeServer(context.Background(), info)
	return err == nil && ready
}

func probeServer(ctx context.Context, info pidInfo) (bool, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d%s", info.Port, server.ReadyPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resp, err := readinessClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent && resp.Header.Get(server.ReadyPIDHeader) == strconv.Itoa(info.PID), nil
}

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
