package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
