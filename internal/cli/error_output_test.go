package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/testenv"
)

func TestErrorOutputUsageErrors(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantUsage string
		wantRun   string
	}{
		{
			name:      "missing arg",
			args:      []string{"page", "add"},
			wantUsage: "Usage: harbor page add <source> [flags]",
			wantRun:   "Run 'harbor page add --help' for flags and examples.",
		},
		{
			name:      "unknown flag",
			args:      []string{"page", "add", "--bogus"},
			wantUsage: "Usage: harbor page add <source> [flags]",
			wantRun:   "Run 'harbor page add --help' for flags and examples.",
		},
		{
			name:      "unknown subcommand",
			args:      []string{"page", "definitely-not-a-subcommand"},
			wantUsage: "Usage: harbor page",
			wantRun:   "Run 'harbor page --help' for flags and examples.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newRootForTest()
			var buf bytes.Buffer
			if code := execute(tc.args, &buf); code != 1 {
				t.Fatalf("execute(%v) = %d, want 1\nstderr:\n%s", tc.args, code, buf.String())
			}
			out := buf.String()
			if !strings.HasPrefix(out, "Error: ") {
				t.Errorf("stderr should start with an Error line, got:\n%s", out)
			}
			if !strings.Contains(out, tc.wantUsage) {
				t.Errorf("stderr missing %q:\n%s", tc.wantUsage, out)
			}
			if !strings.Contains(out, tc.wantRun) {
				t.Errorf("stderr missing %q:\n%s", tc.wantRun, out)
			}
			if strings.Contains(out, "Flags:") {
				t.Errorf("stderr must not print the flags block:\n%s", out)
			}
			if strings.Contains(out, "--description") {
				t.Errorf("stderr must not print the full flag list:\n%s", out)
			}
		})
	}
}

func TestErrorOutputNotFoundOmitsDriverText(t *testing.T) {
	testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	_, err := runWithStoreErr(t, []string{"page", "read", "missing-page"}, store)
	if err == nil {
		t.Fatal("want an error for a missing page")
	}
	if got, want := err.Error(), `page "missing-page" not found`; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if strings.Contains(err.Error(), "no rows") {
		t.Errorf("error leaks driver text: %q", err)
	}
}

func TestErrorOutputAppErrorOmitsUsage(t *testing.T) {
	newRootForTest()
	testenv.Sandbox(t)
	var buf bytes.Buffer
	if code := execute([]string{"config", "set", "port", "x"}, &buf); code != 1 {
		t.Fatalf("execute = %d, want 1\nstderr:\n%s", code, buf.String())
	}
	out := buf.String()
	if !strings.HasPrefix(out, "Error: ") {
		t.Errorf("stderr should start with an Error line, got:\n%s", out)
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("app error must not print usage:\n%s", out)
	}
	if strings.Contains(out, "--help") {
		t.Errorf("app error must not point at --help:\n%s", out)
	}
}
