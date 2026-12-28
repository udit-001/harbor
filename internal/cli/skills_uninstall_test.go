package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/skills"
)

func TestUninstallSkillsSkipsManifestPathsOutsideSkillDir(t *testing.T) {
	baseDir := t.TempDir()
	skillDir := filepath.Join(baseDir, skills.SkillName)
	if err := os.MkdirAll(filepath.Join(skillDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}

	inside := filepath.Join(skillDir, "docs", "guide.md")
	if err := os.WriteFile(inside, []byte("guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(baseDir, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	absVictim := filepath.Join(baseDir, "abs-victim.txt")
	if err := os.WriteFile(absVictim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	files := []string{
		"../victim.txt",
		"docs/../../victim.txt",
		absVictim,
		".",
		"docs/guide.md",
	}
	if err := skills.WriteManifest(skillDir, files, "sha256:test"); err != nil {
		t.Fatal(err)
	}

	if err := uninstallSkills(baseDir); err != nil {
		t.Fatalf("uninstallSkills: %v", err)
	}

	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatalf("file inside skill dir still exists: %v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("outside victim was removed: %v", err)
	}
	if _, err := os.Stat(absVictim); err != nil {
		t.Fatalf("absolutely named victim was removed: %v", err)
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill dir still exists: %v", err)
	}
}

func TestUninstallSkillsDoesNotDeleteThroughDirLink(t *testing.T) {
	baseDir := t.TempDir()
	skillDir := filepath.Join(baseDir, skills.SkillName)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(skillDir, "docs")
	makeDirLink(t, outside, linkDir)

	inside := filepath.Join(skillDir, "guide.md")
	if err := os.WriteFile(inside, []byte("guide"), 0o644); err != nil {
		t.Fatal(err)
	}

	files := []string{
		"docs/victim.txt",
		"guide.md",
	}
	if err := skills.WriteManifest(skillDir, files, "sha256:test"); err != nil {
		t.Fatal(err)
	}

	if err := uninstallSkills(baseDir); err != nil {
		t.Fatalf("uninstallSkills: %v", err)
	}

	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("outside victim was removed: %v", err)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatalf("file inside skill dir still exists: %v", err)
	}
	if _, err := os.Lstat(linkDir); !os.IsNotExist(err) {
		t.Fatalf("link dir still exists: %v", err)
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill dir still exists: %v", err)
	}
}

func installSkillForUninstallTest(t *testing.T, cwd string) string {
	t.Helper()
	baseDir := filepath.Join(cwd, ".agents", "skills")
	if _, err := installAllSkills(baseDir); err != nil {
		t.Fatalf("install skill: %v", err)
	}
	return baseDir
}

func TestSkillsUninstallWithoutTerminalRefusesPrompt(t *testing.T) {
	cwd := setupSkillsCwd(t)
	baseDir := installSkillForUninstallTest(t, cwd)
	skillDir := filepath.Join(baseDir, skills.SkillName)

	code, _, stderr := runSkillsCLI(t, []string{"skills", "uninstall", "--all"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "--force") {
		t.Errorf("stderr does not name --force:\n%s", stderr)
	}
	if _, err := os.Stat(skillDir); err != nil {
		t.Fatalf("refused uninstall removed the skill: %v", err)
	}

	code, _, stderr = runSkillsCLI(t, []string{"skills", "uninstall"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	for _, want := range []string{"--all", "--force"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
	if _, err := os.Stat(skillDir); err != nil {
		t.Fatalf("refused uninstall removed the skill: %v", err)
	}
}

func TestSkillsUninstallAllForceRemovesWithoutPrompt(t *testing.T) {
	cwd := setupSkillsCwd(t)
	baseDir := installSkillForUninstallTest(t, cwd)
	skillDir := filepath.Join(baseDir, skills.SkillName)

	code, _, stderr := runSkillsCLI(t, []string{"skills", "uninstall", "--all", "--force"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\nstderr:\n%s", code, stderr)
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill still exists after --all --force: %v", err)
	}
}

func TestSkillsUninstallExitsOneWhenAFileRemovalFails(t *testing.T) {
	cwd := setupSkillsCwd(t)
	skillDir := filepath.Join(cwd, ".agents", "skills", skills.SkillName)
	blocked := filepath.Join(skillDir, "SKILL.md")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := skills.WriteManifest(skillDir, []string{"SKILL.md"}, "sha256:test"); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runSkillsCLI(t, []string{"skills", "uninstall", "--all", "--force"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "SKILL.md") {
		t.Errorf("stderr does not name the path that could not be removed:\n%s", stderr)
	}
	if _, err := os.Stat(blocked); err != nil {
		t.Fatalf("blocked path was removed despite the error: %v", err)
	}
}

func makeDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
	// Windows without symlink privilege: junctions need no elevation.
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("junction %s -> %s: %v: %s", link, target, err, out)
	}
}
