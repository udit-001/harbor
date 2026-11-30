package cli

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/version"
)

var upgradeForce bool

func init() {
	upgradeCmd.Flags().BoolVarP(&upgradeForce, "force", "f", false, "Reinstall even if already up to date")
	upgradeCmd.Flags().Bool("no-skills", false, "Skip the skill upgrade prompt")
	rootCmd.AddCommand(upgradeCmd)
}

var upgradeCmd = &cobra.Command{
	Use:   "upgrade",
	Short: "Upgrade harbor to the latest version via 'go install'",
	Long: `Upgrade harbor to the latest release by running:
  go install github.com/udit-001/harbor/cmd/harbor@latest

This compiles from source — no binary download.

If this library's server is running, it is stopped before the upgrade and
restarted afterwards.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		goPath, err := exec.LookPath("go")
		if err != nil {
			fmt.Println()
			fmt.Println("  Go is not installed on your PATH.")
			fmt.Println("  Install manually with:")
			fmt.Println("    go install github.com/udit-001/harbor/cmd/harbor@latest")
			fmt.Println()
			return nil
		}

		fmt.Println()
		fmt.Printf("  Checking for upgrades...\n")

		fmt.Printf("  Current version: %s\n", version.DisplayVersion())

		latest, err := latestVersionFromProxy(goPath)
		if err != nil {
			return err
		}
		fmt.Printf("  Latest version:  %s\n", latest)

		current := strings.TrimPrefix(version.Version, "v")
		tag := strings.TrimPrefix(latest, "v")
		if !upgradeForce && current != "" && current != "dev" && semverCompare(current, tag) >= 0 {
			fmt.Printf("  Already up to date (%s)\n", version.DisplayVersion())
			fmt.Println()
			return nil
		}

		// Stop this library's server through the shared identity module: it
		// probes before signalling, and it knows the platform's stop path
		// (SIGINT on Unix, taskkill on Windows, where a running binary would
		// otherwise lock the rebuild).
		dataDir := serverid.DataDir()
		var serverInfo *serverid.Identity
		info, err := serverid.Stop(dataDir)
		switch {
		case err == nil:
			serverInfo = &info
			fmt.Printf("  Stopped server (PID %d, library %s)\n", info.PID, dataDir)
		case errors.Is(err, serverid.ErrNotRunning):
			// Nothing was running; carry on with the install.
		default:
			return fmt.Errorf("stop the running server first: %w", err)
		}

		module := fmt.Sprintf("github.com/udit-001/harbor/cmd/harbor@%s", latest)
		fmt.Printf("  Running: go install %s\n", module)

		c := exec.Command(goPath, "install", module)
		output, err := c.CombinedOutput()
		if err != nil {
			return fmt.Errorf("go install failed: %w\n%s", err, string(output))
		}

		fmt.Printf("  Upgraded to %s\n", latest)

		if serverInfo != nil {
			fmt.Printf("  Restarting server...\n")
			rc, err := startDaemon(serverInfo.Port, dataDir)
			if err != nil {
				fmt.Printf("  Warning: could not restart server: %v\n", err)
				fmt.Printf("  Run 'harbor start' manually.\n")
			} else {
				fmt.Printf("  Server restarted in background (PID: %d)\n", rc.Process.Pid)
				fmt.Printf("  http://127.0.0.1:%d\n", serverInfo.Port)
			}
		} else {
			fmt.Printf("  Run 'harbor start' to launch the server.\n")
		}

		noSkills, _ := cmd.Flags().GetBool("no-skills")
		if !noSkills {
			offerSkillUpgrade()
		}

		fmt.Println()
		return nil
	},
}

func latestVersionFromProxy(goPath string) (string, error) {
	cmd := exec.Command(goPath, "list", "-m", "-versions", "github.com/udit-001/harbor")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("check for versions failed: %w", err)
	}
	parts := strings.Fields(string(output))
	if len(parts) < 2 {
		return "", fmt.Errorf("no versions found — push a git tag first")
	}
	return parts[len(parts)-1], nil
}

func semverCompare(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	min := len(pa)
	if len(pb) < min {
		min = len(pb)
	}
	for i := 0; i < min; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return 0
}

func parseSemver(v string) []int {
	// Strip pre-release (everything after "-") and build metadata (after "+").
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nums
		}
		nums = append(nums, n)
	}
	return nums
}
