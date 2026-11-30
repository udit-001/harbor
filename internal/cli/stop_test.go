package cli

import (
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/server"
	"github.com/udit-001/harbor/internal/serverid"
)

// TestStopRefusesAPIDThatIsNotHarbor is the regression guard for the worst
// identity bug: a pidfile naming a live process that is not this library's
// server used to be signalled, and reported as a stopped server.
func TestStopRefusesAPIDThatIsNotHarbor(t *testing.T) {
	lib := filepath.Join(t.TempDir(), "labs")
	t.Setenv("HARBOR_DATA_DIR", lib)
	// The test process is alive and is not serving Harbor.
	record := serverid.Identity{DataDir: lib, Port: freePort(t), PID: os.Getpid()}
	if err := serverid.Write(record); err != nil {
		t.Fatal(err)
	}

	err := runCommandForTest("stop")
	if !errors.Is(err, serverid.ErrForeign) {
		t.Fatalf("stop = %v, want ErrForeign", err)
	}
	if !strings.Contains(err.Error(), lib) {
		t.Fatalf("stop error must name the library it resolved: %v", err)
	}
	if _, ok := serverid.Current(lib); !ok {
		t.Fatal("stop must leave a record it refused to act on")
	}
}

func TestStopWithNoRecordIsANoop(t *testing.T) {
	t.Setenv("HARBOR_DATA_DIR", t.TempDir())
	if err := runCommandForTest("stop"); err != nil {
		t.Fatalf("stop with nothing running = %v, want nil", err)
	}
}

// TestInitUsesTheResolvedLibrary guards the other half of the identity bug:
// init resolved the library from the config file, so `HARBOR_DATA_DIR=x harbor
// init --force` recreated the default library instead of x.
func TestInitUsesTheResolvedLibrary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("PATH", t.TempDir()) // no agent CLIs, so no skill prompt
	lib := filepath.Join(home, "labs")
	t.Setenv("HARBOR_DATA_DIR", lib)

	if err := runCommandForTest("init"); err != nil {
		t.Fatalf("init = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(lib, "harbor.db")); err != nil {
		t.Fatalf("init did not create the resolved library: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".harbor")); !os.IsNotExist(err) {
		t.Fatalf("init touched the default library: %v", err)
	}

	if err := runCommandForTest("init", "--force"); err != nil {
		t.Fatalf("init --force = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(lib, "harbor.db")); err != nil {
		t.Fatalf("init --force removed the resolved library database: %v", err)
	}
}

// TestInitForceRefusesALiveServer keeps a database from being recreated under a
// server that still holds it open.
func TestInitForceRefusesALiveServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("PATH", t.TempDir())
	lib := filepath.Join(home, "labs")
	t.Setenv("HARBOR_DATA_DIR", lib)
	if err := runCommandForTest("init"); err != nil {
		t.Fatalf("init = %v, want nil", err)
	}

	dashboard := httptest.NewServer(server.NewMux(nil, lib, false))
	defer dashboard.Close()
	port := dashboard.Listener.Addr().(*net.TCPAddr).Port
	if err := serverid.Write(serverid.Identity{DataDir: lib, Port: port, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}

	err := runCommandForTest("init", "--force")
	if err == nil || !strings.Contains(err.Error(), "harbor stop") {
		t.Fatalf("init --force under a live server = %v, want a refusal", err)
	}
}

// runCommandForTest executes the shared root command with args, discarding its
// output, and returns the error.
func runCommandForTest(args ...string) error {
	root := newRootForTest()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}
