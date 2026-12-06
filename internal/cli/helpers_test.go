package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/serverid"
	"github.com/udit-001/harbor/internal/testenv"
	"github.com/udit-001/harbor/internal/workspaces"
)

// TestMain sandboxes the user directories for the whole package, so a test that
// forgets to call testenv.Sandbox still cannot rewrite the real harbor config.
func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m))
}

// newTestStore opens a fresh temp SQLite database with migrations applied.
// Returned cleanup closes the store and removes the temp file.
func newTestStore(t *testing.T) (*db.Store, func()) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	return store, func() { _ = store.Close() }
}

// createTestWorkspace makes a workspace through the lifecycle module, the same
// path the CLI takes, so tests exercise real folder resolution and ownership.
// The data dir is pinned to a temp folder when the test has not chosen one, so
// nothing lands in the real harbor data dir.
func createTestWorkspace(t *testing.T, store *db.Store, name, topic, description, dir string) (db.Workspace, error) {
	t.Helper()
	if os.Getenv("HARBOR_DATA_DIR") == "" {
		t.Setenv("HARBOR_DATA_DIR", t.TempDir())
	}
	return workspaces.New(store, serverid.DataDir()).Create(workspaces.Create{
		DisplayName: name,
		Topic:       topic,
		Description: description,
		Dir:         dir,
	})
}

// newRootForTest returns the shared root command (with all init()-registered
// subcommands), but with every flag reset to its registered default so state
// never leaks between test executions on the shared command objects. Callers
// set SetArgs + PersistentPreRunE before Execute.
func newRootForTest() *cobra.Command {
	resetCommandFlags(rootCmd)
	return rootCmd
}

// resetCommandFlags resets every flag (local and persistent) on a command and
// its whole subtree to its DefValue. cobra re-uses the same command objects
// across test runs, so a flag left set by a previous Execute (e.g. --tag)
// would otherwise poison later runs.
func resetCommandFlags(c *cobra.Command) {
	resetFlagSet(c.Flags())
	resetFlagSet(c.PersistentFlags())
	for _, sub := range c.Commands() {
		resetCommandFlags(sub)
	}
}

func resetFlagSet(fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		switch f.Value.Type() {
		case "stringSlice", "stringArray":
			// Composite pflag values append rather than replace on Set, so a
			// previous run's elements (e.g. --tag ml) would otherwise leak.
			// Their concrete type exposes Replace, which resets them cleanly.
			if r, ok := f.Value.(interface{ Replace([]string) error }); ok {
				_ = r.Replace(nil)
			}
		default:
			_ = f.Value.Set(f.DefValue)
		}
		// Changed is separate state that Set does not touch, and commands that
		// distinguish "flag absent" from "flag set to zero" read it. A leak
		// would make a later run believe --name or --description was passed.
		f.Changed = false
	})
}

// runWithStore executes the named cobra subcommand with the given store
// injected via context (the seam created in LEARN-9). Captures stdout and
// fails the test on command error.
func runWithStore(t *testing.T, args []string, store *db.Store) string {
	t.Helper()
	root := newRootForTest()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		cmd.SetContext(context.WithValue(cmd.Context(), ctxStore{}, store))
		return nil
	}
	root.PersistentPostRunE = nil
	ctx := context.WithValue(context.Background(), ctxStore{}, store)

	orig := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	err := root.ExecuteContext(ctx)
	w.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	if err != nil {
		t.Fatalf("run %v: %v\n%s", args, err, buf.String())
	}
	return buf.String()
}

// writeBodyFile writes the given content to a temp file and returns its path.
// Used to seed HTML/body files for page import tests.
func writeBodyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "body.html")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write body file: %v", err)
	}
	return path
}
