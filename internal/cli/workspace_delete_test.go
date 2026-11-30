package cli

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/db"
)

// --json changes the output format, not the confirmation. With no terminal to
// ask on, the command must fail rather than delete unasked.
func TestDeleteJSONDoesNotSkipConfirmation(t *testing.T) {
	t.Setenv("HARBOR_DATA_DIR", t.TempDir())
	store, cleanup := newTestStore(t)
	defer cleanup()

	created, err := createTestWorkspace(t, store, "keepme", "", "", "")
	if err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "delete", "keepme", "--json"}, store)
	if err == nil {
		t.Fatalf("delete --json deleted without --force:\n%s", out)
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("error does not name the way to confirm: %v", err)
	}
	if _, err := store.Workspace("keepme"); err != nil {
		t.Fatalf("workspace gone after a refused delete: %v", err)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatalf("folder gone after a refused delete: %v", err)
	}
}

// --force is the one thing that skips the prompt, and the JSON reports what was
// actually torn down.
func TestDeleteForceRemovesTheWorkspaceAndReports(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("HARBOR_DATA_DIR", dataDir)
	store, cleanup := newTestStore(t)
	defer cleanup()

	created, err := createTestWorkspace(t, store, "gone", "", "", "")
	if err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	out, err := runWithStoreErr(t, []string{"workspace", "delete", "gone", "--force", "--json"}, store)
	if err != nil {
		t.Fatalf("delete --force failed: %v\n%s", err, out)
	}
	if _, err := store.Workspace("gone"); err == nil {
		t.Fatal("workspace row survived the delete")
	}
	if _, err := os.Stat(created.Path); err == nil {
		t.Fatalf("workspace folder survived the delete: %s", created.Path)
	}
	if !strings.Contains(out, `"folder_removed": true`) || !strings.Contains(out, `"deleted": true`) {
		t.Fatalf("delete json missing the outcome:\n%s", out)
	}
}

func TestConfirmWorkspaceDeleteAnswers(t *testing.T) {
	ws := db.Workspace{Name: "ws", Topic: "My Workspace", Path: "/tmp/ws"}

	for _, tc := range []struct {
		name   string
		answer string
		want   bool
	}{
		{"yes", "y\n", true},
		{"yes word", "YES\n", true},
		{"no", "n\n", false},
		{"empty", "\n", false},
		{"eof", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := confirmWithSilencedStderr(t, ws, tc.answer, true)
			if got != tc.want {
				t.Fatalf("confirm(%q) = %v, want %v", tc.answer, got, tc.want)
			}
		})
	}
}

// No keyboard is not a "no". A script must see an error, never exit 0 after a
// prompt nobody answered.
func TestConfirmWorkspaceDeleteWithoutTerminalErrors(t *testing.T) {
	ws := db.Workspace{Name: "ws", Path: "/tmp/ws"}

	var ok bool
	var err error
	silenceStderr(t, func() {
		ok, err = confirmWorkspaceDelete(ws, strings.NewReader("y\n"), false)
	})
	if err == nil {
		t.Fatal("confirm reported success with no terminal to ask on")
	}
	if ok {
		t.Fatal("confirm treated a missing keyboard as consent")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("error does not name the way to confirm: %v", err)
	}
}

func confirmWithSilencedStderr(t *testing.T, ws db.Workspace, answer string, interactive bool) bool {
	t.Helper()
	var ok bool
	var err error
	silenceStderr(t, func() {
		ok, err = confirmWorkspaceDelete(ws, strings.NewReader(answer), interactive)
	})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	return ok
}

// silenceStderr swallows the prompt text so test output stays readable.
func silenceStderr(t *testing.T, fn func()) {
	t.Helper()
	orig := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	fn()

	w.Close()
	_, _ = io.Copy(io.Discard, r)
}
