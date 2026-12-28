package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/skills"
)

func TestPromptWithoutTerminalAnswersNoAndPrintsHint(t *testing.T) {
	var out bytes.Buffer
	p := prompter{in: strings.NewReader("y\n"), out: &out, terminal: false}

	if p.yesNo("install? [Y/n] ", "Install it on purpose with: harbor skills install", true) {
		t.Fatal("yes default consented without a terminal")
	}
	got := out.String()
	if !strings.Contains(got, "Install it on purpose with: harbor skills install") {
		t.Fatalf("hint missing from output: %q", got)
	}
}

func TestPromptLineWithoutTerminalReportsNoAnswer(t *testing.T) {
	var out bytes.Buffer
	p := prompter{in: strings.NewReader("1\n"), out: &out, terminal: false}

	if _, ok := p.line("pick: "); ok {
		t.Fatal("line prompt took an answer without a terminal")
	}
}

func TestPromptDefaultYesAtTerminal(t *testing.T) {
	var out bytes.Buffer
	p := prompter{in: strings.NewReader("\n"), out: &out, terminal: true}
	if !p.yesNo("install? [Y/n] ", "hint", true) {
		t.Fatal("empty answer at a terminal should take the yes default")
	}

	p = prompter{in: strings.NewReader("no\n"), out: &out, terminal: true}
	if p.yesNo("install? [Y/n] ", "hint", true) {
		t.Fatal("explicit no consented")
	}

	p = prompter{in: strings.NewReader("\n"), out: &out, terminal: true}
	if p.yesNo("install? [y/N] ", "hint", false) {
		t.Fatal("empty answer at a terminal should take the no default")
	}
}

func TestOfferSkillInstallRefusesWithoutTerminal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, ".opencode"), 0o755); err != nil {
		t.Fatal(err)
	}

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	oldStdin, oldStdout := os.Stdin, os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin, os.Stdout = devNull, w
	defer func() {
		os.Stdin, os.Stdout = oldStdin, oldStdout
	}()

	offerSkillInstall()
	w.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatal(err)
	}

	installed := filepath.Join(home, ".agents", "skills", skills.SkillName, "SKILL.md")
	if _, err := os.Stat(installed); err == nil {
		t.Fatalf("skill installed without a terminal: %s", installed)
	}
	if !strings.Contains(out.String(), "harbor skills install") {
		t.Fatalf("output does not say how to install on purpose: %q", out.String())
	}
}
