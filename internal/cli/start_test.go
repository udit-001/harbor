package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/udit-001/harbor/internal/server"
)

func TestWaitForServerRequiresMatchingDashboard(t *testing.T) {
	dashboard := server.NewMux(nil, t.TempDir(), false)
	foreign := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	for _, tc := range []struct {
		name      string
		handler   http.Handler
		pid       int
		wantReady bool
	}{
		{"expected dashboard", dashboard, os.Getpid(), true},
		{"different dashboard", dashboard, os.Getpid() + 1, false},
		{"unrelated server", foreign, os.Getpid(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			info := pidInfo{Port: srv.Listener.Addr().(*net.TCPAddr).Port, PID: tc.pid}
			if got := isServerRunning(info); got != tc.wantReady {
				t.Fatalf("isServerRunning = %t, want %t", got, tc.wantReady)
			}
			err := waitForServer(info, time.Second)
			if tc.wantReady {
				if err != nil {
					t.Fatalf("expected the dashboard to be ready: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "another server") {
				t.Fatalf("expected a port conflict, got %v", err)
			}
		})
	}
}

func TestWaitForServerTimesOutWhenNothingListens(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	info := pidInfo{Port: port, PID: os.Getpid()}
	if err := waitForServer(info, 200*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not respond") {
		t.Fatalf("expected a readiness timeout, got %v", err)
	}
}
