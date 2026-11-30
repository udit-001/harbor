package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestLibrarySaysItFailedInsteadOfShowingZeroPages is the regression test for
// the dashboard reporting an empty library when the index query failed. The
// render path dropped the error and rendered "0 pages", so a broken search was
// indistinguishable from a library with nothing in it.
func TestLibrarySaysItFailedInsteadOfShowingZeroPages(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	if _, err := env.store.CreatePage(wsID, "Real Page", "", "", "", "html", "", "body", nil); err != nil {
		t.Fatalf("seed page: %v", err)
	}

	// Break every query the page list makes, the way a corrupt index or a
	// closed handle would.
	if err := env.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	for _, target := range []string{"/", "/api/pages"} {
		rec := env.get(t, target)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("GET %s = %d, want 500; body: %.120s", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "0 pages") {
			t.Errorf("GET %s rendered an empty library instead of an error", target)
		}
	}
}
