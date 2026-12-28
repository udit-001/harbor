package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/udit-001/harbor/internal/testenv"
)

func TestSearchDoesNotSplitAccentedTitle(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()

	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	title := strings.Repeat("é", 25)
	src := writeBodyFile(t, "<html><body><p>needle body</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", title, "--slug", "accents"}, store)

	out := runWithStore(t, []string{"search", "needle"}, store)

	if !utf8.ValidString(out) {
		t.Fatalf("search output is not valid UTF-8:\n%q", out)
	}
	if strings.ContainsRune(out, utf8.RuneError) {
		t.Fatalf("search output contains replacement characters:\n%s", out)
	}
}
