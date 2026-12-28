package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/skills"
)

var skillsUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Uninstall the harbor skill",
	Long: `Remove harbor skill files that were previously installed.

Scans the standard install locations (global + project) for installed
copies and offers interactive removal.

Examples:
  harbor skills uninstall
  harbor skills uninstall --all`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSkillsUninstall(cmd, args)
	},
}

func runSkillsUninstall(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")

	locs := discover()

	var installed []skillLocation
	for _, loc := range locs {
		if isSkillInstalled(loc.dir) {
			installed = append(installed, loc)
		}
	}

	if len(installed) == 0 {
		fmt.Println()
		fmt.Println("  No skills installed.")
		fmt.Println()
		return nil
	}

	if all {
		return uninstallAll(installed)
	}

	return uninstallInteractive(installed)
}

func uninstallAll(installed []skillLocation) error {
	fmt.Println()
	fmt.Printf("  Found %d skill install(s):\n\n", len(installed))
	for _, loc := range installed {
		fmt.Printf("    %s\n", formatLocationLine(loc))
	}
	if !defaultPrompter().yesNo(
		fmt.Sprintf("\n  Remove all %d? [y/N] ", len(installed)),
		"Run in a terminal to confirm.", false) {
		fmt.Println("  Cancelled.")
		return nil
	}
	fmt.Println()
	var errors []string
	for _, loc := range installed {
		if err := uninstallSkills(loc.dir); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", loc.dir, err))
			continue
		}
		fmt.Printf("  ✓ Removed %s\n", loc.dir)
	}
	if len(errors) > 0 {
		fmt.Println("  Errors:")
		for _, e := range errors {
			fmt.Printf("    • %s\n", e)
		}
	}
	fmt.Println()
	return nil
}

func uninstallInteractive(installed []skillLocation) error {
	fmt.Println()
	fmt.Printf("  Found %d skill install(s):\n\n", len(installed))
	for i, loc := range installed {
		fmt.Printf("    %d. %s\n", i+1, formatLocationLine(loc))
	}
	fmt.Println()
	p := defaultPrompter()
	input, ok := p.line("  Remove which? (comma-separated numbers, 'all', or 0 to cancel)\n  > ")
	if !ok {
		fmt.Println("  Cancelled. Run in a terminal to choose.")
		return nil
	}

	if input == "" || input == "0" {
		fmt.Println("  Cancelled.")
		return nil
	}
	if input == "all" {
		return uninstallAll(installed)
	}

	// Parse comma-separated numbers.
	var selected []skillLocation
	for _, part := range strings.Split(input, ",") {
		part = strings.TrimSpace(part)
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > len(installed) {
			fmt.Printf("  Ignoring invalid input: %s\n", part)
			continue
		}
		selected = append(selected, installed[n-1])
	}
	if len(selected) == 0 {
		fmt.Println("  Nothing selected.")
		return nil
	}
	fmt.Println()
	var errors []string
	for _, loc := range selected {
		if err := uninstallSkills(loc.dir); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", loc.dir, err))
			continue
		}
		fmt.Printf("  ✓ Removed %s\n", loc.dir)
	}
	if len(errors) > 0 {
		fmt.Println("  Errors:")
		for _, e := range errors {
			fmt.Printf("    • %s\n", e)
		}
	}
	fmt.Println()
	return nil
}

// uninstallSkills removes all installed skills under baseDir by reading
// each skill's manifest and deleting only the files it lists.
// Falls back to the embedded file list when no manifest exists (pre-upgrade).
func uninstallSkills(baseDir string) error {
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("open %s: %w", baseDir, err)
	}
	for _, skill := range skills.All {
		manifestRel := filepath.Join(skill, filepath.Base(skills.ManifestPath(skill)))

		var files []string
		data, readErr := root.ReadFile(manifestRel)
		if readErr != nil {
			embedded, err := skillFilesMap(skill)
			if err != nil {
				root.Close()
				return fmt.Errorf("read embedded %s files: %w", skill, err)
			}
			for p := range embedded {
				files = append(files, p)
			}
			sort.Strings(files)
		} else {
			m, err := skills.ParseManifest(data)
			if err != nil {
				root.Close()
				return fmt.Errorf("read manifest for %s: %w", skill, err)
			}
			files = m.Files
		}

		for _, f := range files {
			rel, ok := skillFileRel(skill, f)
			if !ok {
				fmt.Printf("  Warning: skipping manifest path outside skill folder: %s\n", f)
				continue
			}
			if err := root.Remove(rel); err != nil && !os.IsNotExist(err) {
				fmt.Printf("  Warning: could not delete %s: %v\n", filepath.Join(baseDir, rel), err)
			}
			for parent := filepath.Dir(rel); parent != "." && parent != skill; parent = filepath.Dir(parent) {
				if err := root.Remove(parent); err != nil {
					break
				}
			}
		}
		if err := root.Remove(manifestRel); err != nil && !os.IsNotExist(err) {
			fmt.Printf("  Warning: could not delete manifest: %v\n", err)
		}
		root.Remove(skill)
	}
	root.Close()
	os.Remove(baseDir)
	return nil
}

// skillFileRel returns a manifest entry as a path relative to baseDir only
// when it names a file strictly inside <baseDir>/<skill>. Absolute paths,
// paths that clean to the skill folder itself, and paths that escape through
// ".." are rejected.
func skillFileRel(skill, entry string) (string, bool) {
	if entry == "" || filepath.IsAbs(entry) || filepath.VolumeName(entry) != "" {
		return "", false
	}
	rel := filepath.Clean(entry)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(skill, rel), true
}
