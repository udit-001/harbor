package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/skills"
)

// --- Types ---

// provider is a supported AI coding agent. Used for detection (which
// providers are installed) and display (which providers read each family).
// The read paths are encoded in the families struct, not here.
type provider struct {
	name    string
	aliases []string
	detect  func() bool
}

// installFamily is a write target: a directory name + which providers
// read it. readers is for display ("read by"); installFor is which
// detected providers trigger writing to this family.
type installFamily struct {
	name       string
	subdir     string
	readers    []string
	installFor []string
}

// skillLocation is a discovered skill directory with its classification.
type skillLocation struct {
	dir       string
	subdir    string
	scope     string
	readers   []string
	family    string
	status    string
	unmanaged bool
}

// --- Vars ---

var providers = []provider{
	{name: "opencode", detect: func() bool { return hasBinary("opencode") || hasDir(".opencode") }},
	{name: "codex", detect: func() bool { return hasBinary("codex") || hasDir(".codex") }},
	{name: "pi.dev", aliases: []string{"pi"}, detect: func() bool { return hasBinary("pi") || hasDir(".pi") }},
	{name: "claude-code", aliases: []string{"claude"}, detect: func() bool { return hasBinary("claude") || hasDir(".claude") }},
}

var families = []installFamily{
	{
		name:       "agents",
		subdir:     ".agents/skills",
		readers:    []string{"opencode", "codex", "pi.dev"},
		installFor: []string{"opencode", "codex", "pi.dev"},
	},
	{
		name:       "claude",
		subdir:     ".claude/skills",
		readers:    []string{"opencode", "claude-code"},
		installFor: []string{"claude-code"},
	},
}

// --- Discovery ---

// discover finds skill installs at the two family subdirs (.agents/skills,
// .claude/skills) at global (home) and project (CWD) scope. No ancestor
// walk — only checks these four locations.
func discover() []skillLocation {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	cwd, _ = filepath.Abs(cwd)
	return discoverAt(home, cwd)
}

// discoverAt is the testable core of discover — takes home and cwd as
// parameters so tests can control the scan without touching the real
// filesystem.
func discoverAt(home, cwd string) []skillLocation {
	var locs []skillLocation
	for _, f := range families {
		globalDir := filepath.Join(home, f.subdir)
		if dirExists(globalDir) {
			locs = append(locs, skillLocation{
				dir:     globalDir,
				subdir:  f.subdir,
				scope:   "global",
				readers: f.readers,
				family:  f.name,
			})
		}
		projectDir := filepath.Join(cwd, f.subdir)
		if projectDir != globalDir && dirExists(projectDir) {
			locs = append(locs, skillLocation{
				dir:     projectDir,
				subdir:  f.subdir,
				scope:   "project",
				readers: f.readers,
				family:  f.name,
			})
		}
	}

	embedded, _ := skillFilesMap(skills.SkillName)
	for i := range locs {
		classifyLocation(&locs[i], embedded)
	}
	return locs
}

func classifyLocation(loc *skillLocation, embedded map[string][]byte) {
	if anySkillChanged(loc.dir, skills.SkillName, embedded) {
		loc.status = "outdated"
	} else {
		loc.status = "current"
	}
	manifestPath := skills.ManifestPath(filepath.Join(loc.dir, skills.SkillName))
	if _, err := os.Stat(manifestPath); err != nil {
		loc.unmanaged = true
	}
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// --- Detection ---

func detectProviders() []provider {
	var found []provider
	for _, p := range providers {
		if p.detect() {
			found = append(found, p)
		}
	}
	return found
}

func familiesForProviders(detected []provider) []installFamily {
	var result []installFamily
	for _, f := range families {
		for _, name := range f.installFor {
			for _, p := range detected {
				if p.name == name {
					result = append(result, f)
					break
				}
			}
		}
	}
	return result
}

func hasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func hasDir(name string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(home, name)); err == nil {
		return true
	}
	if _, err := os.Stat(name); err == nil {
		return true
	}
	return false
}

// --- Install ---

func runSkillsInstall(cmd *cobra.Command, args []string) error {
	agentsOnly, _ := cmd.Flags().GetBool("agents-only")
	claudeOnly, _ := cmd.Flags().GetBool("claude-only")
	all, _ := cmd.Flags().GetBool("all")
	project, _ := cmd.Flags().GetBool("project")

	if all && (agentsOnly || claudeOnly) {
		return fmt.Errorf("--all is mutually exclusive with --agents-only and --claude-only")
	}
	if agentsOnly && claudeOnly {
		return fmt.Errorf("use --all to install both families, not --agents-only and --claude-only together")
	}

	nonInteractive := all || agentsOnly || claudeOnly

	p := defaultPrompter()
	detected := detectProviders()
	if len(detected) == 0 {
		if !nonInteractive {
			if !p.terminal {
				return fmt.Errorf("no terminal to answer the install prompt\n  Install without prompting: harbor skills install --all")
			}
			fmt.Println()
			ok := p.yesNo(
				"  No AI coding agent detected. Install the harbor skills anyway? [y/N] ",
				"Install on purpose with: harbor skills install --all", false)
			if !ok {
				return nil
			}
		}
		return installFamilies(families, project)
	}

	names := make([]string, len(detected))
	for i, p := range detected {
		names[i] = p.name
	}
	fmt.Println()
	fmt.Printf("  Detected: %s\n", strings.Join(names, ", "))

	var selectedFamilies []installFamily
	switch {
	case agentsOnly:
		selectedFamilies = []installFamily{families[0]}
	case claudeOnly:
		selectedFamilies = []installFamily{families[1]}
	case all:
		selectedFamilies = familiesForProviders(detected)
		if len(selectedFamilies) == 0 {
			fmt.Println("  No installable families for detected providers.")
			return nil
		}
	default:
		avail := familiesForProviders(detected)
		if len(avail) == 0 {
			fmt.Println("  No installable families for detected providers.")
			return nil
		}
		if len(avail) <= 1 {
			selectedFamilies = avail
		} else {
			var cancelled bool
			var err error
			selectedFamilies, cancelled, err = promptFamilySelect(avail, p)
			if err != nil {
				return err
			}
			if cancelled {
				return nil
			}
		}
	}

	if !nonInteractive && !project {
		var cancelled bool
		var err error
		project, cancelled, err = promptInstallScope(selectedFamilies, p)
		if err != nil {
			return err
		}
		if cancelled {
			return nil
		}
	}

	return installFamilies(selectedFamilies, project)
}

func promptFamilySelect(avail []installFamily, p prompter) ([]installFamily, bool, error) {
	if !p.terminal {
		return nil, false, fmt.Errorf("no terminal to choose an install family\n  Re-run with --all, --agents-only, or --claude-only")
	}
	fmt.Fprintln(p.out)
	fmt.Fprintln(p.out, "  Install to:")
	fmt.Fprintf(p.out, "    1. Both           — %s, %s\n", familyGlobalDir(families[0]), familyGlobalDir(families[1]))
	fmt.Fprintf(p.out, "    2. Standard only  — %s  (%s)\n", familyGlobalDir(families[0]), strings.Join(families[0].readers, ", "))
	fmt.Fprintf(p.out, "    3. Claude only    — %s  (%s)\n", familyGlobalDir(families[1]), strings.Join(families[1].readers, ", "))
	fmt.Fprintln(p.out, "    0. Cancel")
	fmt.Fprintln(p.out)

	input, _ := p.line("  Enter number [1]: ")

	switch input {
	case "0":
		fmt.Fprintln(p.out, "  Cancelled.")
		return nil, true, nil
	case "2":
		return []installFamily{families[0]}, false, nil
	case "3":
		return []installFamily{families[1]}, false, nil
	default:
		return avail, false, nil
	}
}

func promptInstallScope(selectedFamilies []installFamily, p prompter) (bool, bool, error) {
	if !p.terminal {
		return false, false, fmt.Errorf("no terminal to choose the install scope\n  Re-run with --all (global) or --all --project (this project)")
	}
	globalDirs := make([]string, len(selectedFamilies))
	projectDirs := make([]string, len(selectedFamilies))
	for i, f := range selectedFamilies {
		globalDirs[i] = familyGlobalDir(f)
		projectDirs[i] = "./" + f.subdir
	}
	fmt.Fprintln(p.out)
	fmt.Fprintln(p.out, "  Scope:")
	fmt.Fprintf(p.out, "    1. Globally     — %s\n", strings.Join(globalDirs, ", "))
	fmt.Fprintf(p.out, "    2. This project — %s\n", strings.Join(projectDirs, ", "))
	fmt.Fprintln(p.out, "    0. Cancel")
	fmt.Fprintln(p.out)

	input, _ := p.line("  Enter number [1]: ")

	switch input {
	case "0":
		fmt.Fprintln(p.out, "  Cancelled.")
		return true, true, nil
	case "2":
		return true, false, nil
	default:
		return false, false, nil
	}
}

func familyGlobalDir(f installFamily) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return f.subdir
	}
	return filepath.Join(home, f.subdir)
}

func familyDir(f installFamily, project bool) string {
	if project {
		return f.subdir
	}
	return familyGlobalDir(f)
}

func installFamilies(selectedFamilies []installFamily, project bool) error {
	var errs []error
	for _, f := range families {
		if !familyInList(f, selectedFamilies) {
			continue
		}
		baseDir := familyDir(f, project)
		action := "Installed"
		if isSkillInstalled(baseDir) {
			if anySkillChangedForAll(baseDir) {
				action = "Updated"
			} else {
				fmt.Printf("  ✓ Already current at %s (%s)\n", baseDir, strings.Join(f.readers, ", "))
				continue
			}
		}
		n, err := installAllSkills(baseDir)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.name, err))
			continue
		}
		fmt.Printf("  ✓ %s %s to %s/ (%d files) — %s\n", action, skills.SkillName, baseDir, n, strings.Join(f.readers, ", "))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	fmt.Println()
	printNextSteps()
	fmt.Println()
	return nil
}

func familyInList(f installFamily, list []installFamily) bool {
	for _, x := range list {
		if x.name == f.name {
			return true
		}
	}
	return false
}

// installAllSkills installs every embedded skill into baseDir/<skillName>,
// then writes a manifest for change detection. Returns total file count.
func installAllSkills(baseDir string) (int, error) {
	total := 0
	var errs []error
	for _, skill := range skills.All {
		skillDir := filepath.Join(baseDir, skill)
		files, err := skillFilesMap(skill)
		if err != nil {
			errs = append(errs, fmt.Errorf("read %s skill files: %w", skill, err))
			continue
		}
		n, err := writeSkillFiles(files, skillDir)
		total += n
		if err != nil {
			errs = append(errs, fmt.Errorf("install %s skill: %w", skill, err))
			continue
		}
		hash := skills.ManifestHash(files)
		relPaths := make([]string, 0, len(files))
		for p := range files {
			relPaths = append(relPaths, p)
		}
		sort.Strings(relPaths)
		if err := skills.WriteManifest(skillDir, relPaths, hash); err != nil {
			errs = append(errs, fmt.Errorf("write manifest for %s: %w", skill, err))
		}
	}
	return total, errors.Join(errs...)
}

func writeSkillFiles(files map[string][]byte, destDir string) (int, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, fmt.Errorf("create directories: %w", err)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	written := 0
	var errs []error
	for _, rel := range paths {
		out := filepath.Join(destDir, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			errs = append(errs, fmt.Errorf("create directory for %s: %w", out, err))
			continue
		}
		if err := os.WriteFile(out, files[rel], 0o644); err != nil {
			errs = append(errs, fmt.Errorf("write %s: %w", out, err))
			continue
		}
		written++
	}
	return written, errors.Join(errs...)
}

// --- Skill content helpers ---

func skillFilesMap(skill string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	prefix := skill + "/"
	err := fs.WalkDir(skills.Files, skill, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(path, prefix)
		data, err := skills.Files.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	return files, err
}

func anySkillChangedForAll(baseDir string) bool {
	for _, skill := range skills.All {
		embedded, err := skillFilesMap(skill)
		if err != nil {
			return true
		}
		if anySkillChanged(baseDir, skill, embedded) {
			return true
		}
	}
	return false
}

func anySkillChanged(baseDir, skill string, embedded map[string][]byte) bool {
	dir := filepath.Join(baseDir, skill)
	m, err := skills.ReadManifest(dir)
	if err != nil {
		return true
	}
	if m.Hash != skills.ManifestHash(embedded) {
		return true
	}
	for _, f := range m.Files {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return true
		}
	}
	return false
}

func isSkillInstalled(baseDir string) bool {
	_, err := os.Stat(filepath.Join(baseDir, skills.SkillName, "SKILL.md"))
	return err == nil
}

// --- Startup hooks ---

func offerSkillInstall() {
	detected := detectProviders()
	if len(detected) == 0 {
		return
	}
	avail := familiesForProviders(detected)
	if len(avail) == 0 {
		return
	}
	allCurrent := true
	for _, f := range avail {
		baseDir := familyGlobalDir(f)
		if !isSkillInstalled(baseDir) || anySkillChangedForAll(baseDir) {
			allCurrent = false
			break
		}
	}
	if allCurrent {
		return
	}
	fmt.Println()
	names := make([]string, len(detected))
	for i, d := range detected {
		names[i] = d.name
	}
	question := fmt.Sprintf("  Detected %s — install the harbor skill? [Y/n] ", strings.Join(names, ", "))
	if !defaultPrompter().yesNo(question, "Install it on purpose with: harbor skills install", true) {
		return
	}
	if err := installFamilies(avail, false); err != nil {
		fmt.Printf("  Warning: failed to install harbor skills: %v\n", err)
	}
}

func offerSkillUpgrade() {
	locs := discover()

	var outdated []skillLocation
	for _, loc := range locs {
		if !isSkillInstalled(loc.dir) {
			continue
		}
		if loc.status == "outdated" {
			outdated = append(outdated, loc)
		}
	}

	if len(outdated) == 0 {
		return
	}

	fmt.Println()
	fmt.Println("  Outdated skill installs found:")
	for _, o := range outdated {
		fmt.Printf("    ⚠ %s\n", formatLocationLine(o))
	}
	if defaultPrompter().yesNo(
		"  Update them? [Y/n] ",
		"Update them on purpose with: harbor skills install", true) {
		for _, o := range outdated {
			n, err := installAllSkills(o.dir)
			if err != nil {
				fmt.Printf("  Warning: failed to update %s: %v\n", o.dir, err)
			} else {
				fmt.Printf("  ✓ Updated %s (%d files)\n", o.dir, n)
			}
		}
	}
}

// formatLocationLine renders a skillLocation for human-readable output.
func formatLocationLine(loc skillLocation) string {
	parts := []string{loc.dir, "—", loc.status, "—", loc.scope}
	if len(loc.readers) > 0 {
		parts = append(parts, "—", strings.Join(loc.readers, ", "))
	}
	if loc.unmanaged {
		parts = append(parts, "[unmanaged]")
	}
	return strings.Join(parts, " ")
}

func printNextSteps() {
	fmt.Println("  Next steps:")
	fmt.Printf("  - Skills are auto-discovered at session start\n")
	fmt.Printf("  - Ask your agent to organize and find artifacts with harbor\n")
	fmt.Printf("  - Run 'harbor skills uninstall' to remove installed skills\n")
}
