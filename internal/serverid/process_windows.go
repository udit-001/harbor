//go:build windows

package serverid

import (
	"fmt"
	"os/exec"
	"syscall"
)

// processSynchronize lets us wait on the process handle for liveness.
const processSynchronize = 0x00100000

// signalStop ends the server. Windows cannot deliver SIGINT to another process,
// and the daemon runs detached with no console to receive Ctrl-C, so taskkill
// is the only way to stop it and the children it spawned. Identity is probed
// before this runs, so it never lands on an unrelated PID.
func signalStop(pid int) error {
	return exec.Command("taskkill", "/PID", fmt.Sprintf("%d", pid), "/T", "/F").Run()
}

// processAlive reports whether pid names a live process. Opening fails once the
// process has exited; a zero-millisecond wait tells a live handle from an
// exited one.
func processAlive(pid int) bool {
	h, err := syscall.OpenProcess(processSynchronize, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	event, err := syscall.WaitForSingleObject(h, 0)
	if err != nil {
		return false
	}
	return event == syscall.WAIT_TIMEOUT
}
