package serverid

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/udit-001/harbor/internal/server"
	"github.com/udit-001/harbor/internal/testenv"
)

// TestMain sandboxes the user directories for the whole package, so a test that
// forgets to call testenv.Sandbox still cannot rewrite the real harbor config.
func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m))
}

func TestDataDirEnvOverrideWins(t *testing.T) {
	t.Setenv("HARBOR_DATA_DIR", "/tmp/override-harbor")
	if got := DataDir(); got != "/tmp/override-harbor" {
		t.Fatalf("DataDir = %q, want the HARBOR_DATA_DIR override", got)
	}
}

func TestDataDirFallsBackToDefault(t *testing.T) {
	home := testenv.Sandbox(t)
	t.Setenv("HARBOR_DATA_DIR", "")
	want := filepath.Join(home, ".harbor")
	if got := DataDir(); got != want {
		t.Fatalf("DataDir = %q, want %q", got, want)
	}
}

func TestPidFileIsPerLibrary(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if PidFile(a) == PidFile(b) {
		t.Fatalf("two libraries share one pidfile: %s", PidFile(a))
	}

	idA := Identity{DataDir: a, Port: 9090, PID: 111}
	idB := Identity{DataDir: b, Port: 9091, PID: 222}
	if err := Write(idA); err != nil {
		t.Fatalf("record library A: %v", err)
	}
	if err := Write(idB); err != nil {
		t.Fatalf("record library B: %v", err)
	}

	if got, ok := Current(a); !ok || got != idA {
		t.Fatalf("library A record = %+v (%t), want %+v", got, ok, idA)
	}
	if got, ok := Current(b); !ok || got != idB {
		t.Fatalf("library B record = %+v (%t), want %+v", got, ok, idB)
	}

	if err := Clear(idA); err != nil {
		t.Fatalf("clear A: %v", err)
	}
	if _, ok := Current(a); ok {
		t.Fatal("library A record should be gone")
	}
	if _, ok := Current(b); !ok {
		t.Fatal("clearing library A must not touch library B")
	}
}

func TestCurrentRejectsARecordForAnotherLibrary(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := Write(Identity{DataDir: a, Port: 9090, PID: 111}); err != nil {
		t.Fatal(err)
	}
	// Simulate a pidfile copied into the wrong library.
	data, err := os.ReadFile(PidFile(a))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PidFile(b), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := Current(b); ok {
		t.Fatalf("Current(B) = %+v, want no usable record", got)
	}
}

func TestCurrentIgnoresAnUnreadableRecord(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(PidFile(dir), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := Current(dir); ok {
		t.Fatal("a corrupt record must not identify a server")
	}
	if _, err := Stop(dir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Stop on a corrupt record = %v, want ErrNotRunning", err)
	}
}

func TestClearKeepsANewerRecord(t *testing.T) {
	dir := t.TempDir()
	newer := Identity{DataDir: dir, Port: 9090, PID: 222}
	if err := Write(newer); err != nil {
		t.Fatal(err)
	}
	if err := Clear(Identity{DataDir: dir, Port: 9090, PID: 111}); err != nil {
		t.Fatalf("stale clear: %v", err)
	}
	if got, ok := Current(dir); !ok || got != newer {
		t.Fatalf("stale Clear erased a newer record: %+v (%t)", got, ok)
	}
}

func TestRunningRequiresTheRecordedPID(t *testing.T) {
	dir := t.TempDir()
	dashboard := httptest.NewServer(server.NewMux(nil, dir, false))
	defer dashboard.Close()
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer foreign.Close()

	port := func(u *httptest.Server) int { return u.Listener.Addr().(*net.TCPAddr).Port }
	for _, tc := range []struct {
		name string
		port int
		pid  int
		want bool
	}{
		{"this library's server", port(dashboard), os.Getpid(), true},
		{"another pid on the same port", port(dashboard), os.Getpid() + 1, false},
		{"something else on the port", port(foreign), os.Getpid(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := Identity{DataDir: dir, Port: tc.port, PID: tc.pid}
			if got := id.Running(); got != tc.want {
				t.Fatalf("Running = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestWaitFailsFastWhenAnotherServerHoldsThePort(t *testing.T) {
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer foreign.Close()

	id := Identity{Port: foreign.Listener.Addr().(*net.TCPAddr).Port, PID: os.Getpid()}
	start := time.Now()
	err := id.Wait(5 * time.Second)
	if err == nil || !strings.Contains(err.Error(), "another server") {
		t.Fatalf("Wait = %v, want a port conflict", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("Wait should fail fast on a foreign server, took %s", time.Since(start))
	}
}

func TestWaitTimesOutWhenNothingListens(t *testing.T) {
	id := Identity{Port: freePort(t), PID: os.Getpid()}
	if err := id.Wait(150 * time.Millisecond); err == nil {
		t.Fatal("Wait should time out when nothing answers")
	}
}

func TestStopLeavesAForeignPIDAlone(t *testing.T) {
	dir := t.TempDir()
	child := startHelper(t, "sleep", 0)
	record := Identity{DataDir: dir, Port: freePort(t), PID: child.Process.Pid}
	if err := Write(record); err != nil {
		t.Fatal(err)
	}

	_, err := Stop(dir)
	if !errors.Is(err, ErrForeign) {
		t.Fatalf("Stop = %v, want ErrForeign", err)
	}
	if !processAlive(child.Process.Pid) {
		t.Fatal("Stop killed a process it could not identify")
	}
	if _, ok := Current(dir); !ok {
		t.Fatal("Stop must leave the record for a live PID it refused to kill")
	}
	_ = child.Process.Kill()
	_ = child.Wait()
}

func TestStopStopsTheRecordedServer(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	child := startHelper(t, "serve", port)
	record := Identity{DataDir: dir, Port: port, PID: child.Process.Pid}
	if err := Write(record); err != nil {
		t.Fatal(err)
	}
	if err := record.Wait(5 * time.Second); err != nil {
		t.Fatalf("helper server never came up: %v", err)
	}

	stopped, err := Stop(dir)
	if err != nil {
		t.Fatalf("Stop = %v, want the PID %d server stopped", err, record.PID)
	}
	if stopped.PID != record.PID {
		t.Fatalf("Stop stopped PID %d, want %d", stopped.PID, record.PID)
	}
	if _, ok := Current(dir); ok {
		t.Fatal("Stop must clear the record it acted on")
	}
	_ = child.Wait()
	if processAlive(record.PID) {
		t.Fatalf("PID %d survived Stop", record.PID)
	}
}

func TestStopClearsAStaleRecord(t *testing.T) {
	dir := t.TempDir()
	child := startHelper(t, "sleep", 0)
	pid := child.Process.Pid
	_ = child.Process.Kill()
	_ = child.Wait()
	if err := Write(Identity{DataDir: dir, Port: freePort(t), PID: pid}); err != nil {
		t.Fatal(err)
	}

	if _, err := Stop(dir); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Stop = %v, want ErrNotRunning", err)
	}
	if _, ok := Current(dir); ok {
		t.Fatal("Stop must clear a stale record")
	}
}

// TestHelperProcess is not a test. The Stop tests spawn this binary with
// helperModeEnv set, so the child behaves like a process Harbor did not start
// ("sleep") or like a server another library started ("serve").
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv(helperModeEnv)
	if mode == "" {
		return
	}
	switch mode {
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "serve":
		port, err := strconv.Atoi(os.Getenv(helperPortEnv))
		if err != nil {
			os.Exit(2)
		}
		pid := strconv.Itoa(os.Getpid())
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+server.ReadyPath, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(server.ReadyPIDHeader, pid)
			w.WriteHeader(http.StatusNoContent)
		})
		if err := http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), mux); err != nil {
			os.Exit(1)
		}
	}
	os.Exit(2)
}

const (
	helperModeEnv = "HARBOR_SERVERID_TEST_MODE"
	helperPortEnv = "HARBOR_SERVERID_TEST_PORT"
)

// startHelper re-execs this test binary in the requested helper mode.
func startHelper(t *testing.T, mode string, port int) *exec.Cmd {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	c.Env = append(os.Environ(),
		helperModeEnv+"="+mode,
		helperPortEnv+"="+strconv.Itoa(port),
	)
	c.Stdout = nil
	c.Stderr = nil
	if err := c.Start(); err != nil {
		t.Fatalf("spawn helper: %v", err)
	}
	t.Cleanup(func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	})
	return c
}

// freePort reserves and releases a port, so a stop test talks to a real socket
// that nothing answers on.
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
