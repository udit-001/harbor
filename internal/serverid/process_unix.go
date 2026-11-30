//go:build !windows

package serverid

import (
	"errors"
	"os"
	"syscall"
)

// signalStop asks the server to shut down cleanly. SIGINT is the signal
// server.Start waits for, so the database closes and the port is released
// before the process exits.
func signalStop(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return proc.Signal(syscall.SIGINT)
}

// processAlive reports whether pid names a live process. Signal 0 only tests
// for existence; EPERM still means the process exists.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
