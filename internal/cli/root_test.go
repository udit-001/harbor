package cli

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/udit-001/harbor/internal/serverid"
)

// TestResolveDataDirEnvOverride guards the HARB-14 fix: the daemon child must
// resolve the same data dir the parent resolved, via HARBOR_DATA_DIR. The
// resolution itself lives in internal/serverid, which is what every command
// now calls.
func TestResolveDataDirEnvOverride(t *testing.T) {
	t.Setenv("HARBOR_DATA_DIR", "/tmp/override-harbor")
	if got := serverid.DataDir(); got != "/tmp/override-harbor" {
		t.Fatalf("DataDir = %q, want the HARBOR_DATA_DIR override", got)
	}
}

func TestStopDoesNotOpenDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)

	// A regular file makes both the database open and the pidfile read fail.
	bogus := filepath.Join(dir, "data")
	if err := os.WriteFile(bogus, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARBOR_DATA_DIR", bogus)
	if pidFile := serverid.PidFile(serverid.DataDir()); filepath.Dir(pidFile) != bogus {
		t.Fatalf("stop must read the pidfile inside the resolved library, got %s", pidFile)
	}

	root := newRootForTest()
	root.SetArgs([]string{"stop"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err != nil {
		t.Fatalf("harbor stop with an unopenable DB must succeed: %v", err)
	}
}
