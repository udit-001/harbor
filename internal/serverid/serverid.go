// Package serverid owns the identity of a running Harbor server: which library
// (data directory) it serves, where its pidfile lives, and whether a recorded
// PID really is that server.
//
// One library has one pidfile, so start, stop, init, upgrade, and notify all
// resolve the same server. Stop probes identity before it signals, so a PID
// that was recycled by the OS, or recorded for a different library, is never
// killed.
package serverid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/udit-001/harbor/internal/config"
	"github.com/udit-001/harbor/internal/server"
)

// ErrNotRunning means the library has no server that can be acted on: nothing
// is recorded, the record is unreadable, or the recorded process already
// exited (in which case the stale record is cleared).
var ErrNotRunning = errors.New("no running Harbor server for this library")

// ErrForeign means a record exists and its PID is alive, but that process is
// not the Harbor server for this library. Stop refuses to signal it.
var ErrForeign = errors.New("recorded PID is not this library's Harbor server")

const (
	// stopTimeout bounds how long Stop waits for a signalled server to exit.
	stopTimeout = 5 * time.Second

	probeTimeout = 250 * time.Millisecond
	pollInterval = 25 * time.Millisecond
)

// Identity is the server recorded for one library.
type Identity struct {
	DataDir string `json:"data_dir"`
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
}

// DataDir resolves the library both the CLI and the server should use: an
// explicit HARBOR_DATA_DIR wins (it propagates a resolved dir to the daemon
// child, immune to HOME/XDG differences), then the config file, then the
// default ~/.harbor. Every command resolves it through here so init, start,
// stop, and upgrade can never disagree about which library they mean.
func DataDir() string {
	if d := os.Getenv("HARBOR_DATA_DIR"); d != "" {
		return d
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil || cfg.DataDir == "" {
		return config.DefaultDataDir()
	}
	return cfg.DataDir
}

// PidFile is where the server for dataDir records itself. Keying the pidfile by
// library is what stops two libraries from reporting, or stopping, each other's
// server.
func PidFile(dataDir string) string {
	return filepath.Join(dataDir, "server.pid")
}

// Current returns the server recorded for dataDir. ok is false when the library
// has no usable record: a pidfile we cannot read or parse is a server we cannot
// identify, so callers treat it as not running rather than acting on a guess. A
// record naming a different library counts as unusable too, so a copied pidfile
// can never point Stop at this library's process.
func Current(dataDir string) (Identity, bool) {
	data, err := os.ReadFile(PidFile(dataDir))
	if err != nil {
		return Identity{}, false
	}
	var id Identity
	if err := json.Unmarshal(data, &id); err != nil || id.PID <= 0 || id.Port <= 0 {
		return Identity{}, false
	}
	if !sameDir(id.DataDir, dataDir) {
		return Identity{}, false
	}
	return id, true
}

// Write records id as the server for its library, replacing any earlier record
// in one rename so a reader never sees a half-written pidfile.
func Write(id Identity) error {
	if id.DataDir == "" || id.PID <= 0 || id.Port <= 0 {
		return fmt.Errorf("incomplete server identity: %+v", id)
	}
	if err := os.MkdirAll(id.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	data, err := json.Marshal(id)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(id.DataDir, "server.pid.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), PidFile(id.DataDir)); err != nil {
		return fmt.Errorf("record server: %w", err)
	}
	return nil
}

// Clear removes the record for id.DataDir, but only while it still names
// id.PID, so a server shutting down can never erase a newer server's record.
func Clear(id Identity) error {
	cur, ok := Current(id.DataDir)
	if !ok || cur.PID != id.PID {
		return nil
	}
	if err := os.Remove(PidFile(id.DataDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Running reports whether the recorded server still answers as that same
// process on its port.
func (id Identity) Running() bool {
	ready, err := id.probe(context.Background())
	return err == nil && ready
}

// Wait blocks until the server answers ready. It fails fast when the port is
// answered by a different server, and times out when nothing answers.
func (id Identity) Wait(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		ready, err := id.probe(context.Background())
		if err == nil {
			if ready {
				return nil
			}
			return fmt.Errorf("port %d is in use by another server; choose a different port with --port", id.Port)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Harbor did not respond on port %d within %s: %w", id.Port, timeout, err)
		}
		time.Sleep(pollInterval)
	}
}

// Stop stops the server recorded for dataDir and returns the identity it acted
// on. It is safe to call when nothing is running: the result is ErrNotRunning.
//
// Identity is probed first, through the same readiness endpoint start uses: a
// PID is signalled only when it answers /api/ready as this library's recorded
// server. A dead PID means the record is stale, so it is cleared. A live PID
// that does not answer as this server is ErrForeign, left untouched — that is
// the difference between stopping a server and killing a stranger.
func Stop(dataDir string) (Identity, error) {
	id, ok := Current(dataDir)
	if !ok {
		return Identity{}, ErrNotRunning
	}
	if !id.Running() {
		if processAlive(id.PID) {
			return id, fmt.Errorf("%w (PID %d in %s)", ErrForeign, id.PID, PidFile(dataDir))
		}
		_ = Clear(id)
		return id, ErrNotRunning
	}

	if err := signalStop(id.PID); err != nil {
		// The process can exit between the probe and the signal; that is still
		// a stopped server, not a failure to stop one.
		if !processAlive(id.PID) {
			_ = Clear(id)
			return id, ErrNotRunning
		}
		return id, fmt.Errorf("signal PID %d: %w", id.PID, err)
	}
	deadline := time.Now().Add(stopTimeout)
	for id.Running() {
		if time.Now().After(deadline) {
			return id, fmt.Errorf("server (PID %d) did not stop within %s", id.PID, stopTimeout)
		}
		time.Sleep(pollInterval)
	}
	_ = Clear(id)
	return id, nil
}

var readinessClient = &http.Client{
	Timeout: probeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// probe asks the recorded port whether the recorded PID is serving Harbor. A
// nil error with ready false means something else holds the port.
func (id Identity) probe(ctx context.Context) (bool, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d%s", id.Port, server.ReadyPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resp, err := readinessClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent &&
		resp.Header.Get(server.ReadyPIDHeader) == strconv.Itoa(id.PID), nil
}

// sameDir compares library paths the way the OS does. Windows paths are
// case-insensitive; elsewhere a byte comparison of cleaned paths is enough.
func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
