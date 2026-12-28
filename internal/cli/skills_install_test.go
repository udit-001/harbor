package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/skills"
	"github.com/udit-001/harbor/internal/testenv"
)

func setupSkillsCwd(t *testing.T) string {
	t.Helper()
	testenv.Sandbox(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	for _, d := range []string{".opencode", ".claude"} {
		if err := os.MkdirAll(filepath.Join(cwd, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return cwd
}

func runSkillsCLI(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	newRootForTest()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	var errBuf bytes.Buffer
	code := execute(args, &errBuf)
	w.Close()
	out, err := io.ReadAll(r)
	r.Close()
	os.Stdout = orig
	if err != nil {
		t.Fatal(err)
	}
	return code, string(out), errBuf.String()
}

func TestSkillsInstallExitsOneWhenAFileWriteFails(t *testing.T) {
	cwd := setupSkillsCwd(t)
	blocked := filepath.Join(cwd, ".agents", "skills", skills.SkillName, "SKILL.md")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runSkillsCLI(t, []string{"skills", "install", "--all", "--project"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	for _, want := range []string{"agents:", "SKILL.md"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}

	other := filepath.Join(cwd, ".claude", "skills", skills.SkillName, "SKILL.md")
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unaffected family did not install: %v", err)
	}
}

func TestSkillsInstallWithoutTerminalRefusesPrompt(t *testing.T) {
	cwd := setupSkillsCwd(t)

	code, _, stderr := runSkillsCLI(t, []string{"skills", "install"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstderr:\n%s", code, stderr)
	}
	for _, want := range []string{"--all", "--agents-only"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
	installed := filepath.Join(cwd, ".agents", "skills", skills.SkillName, "SKILL.md")
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("install wrote files after a refused prompt: %v", err)
	}
}
