package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestSearchAPIToleratesPunctuation is the regression test for the 500 a
// punctuated search returned. "/api/search?q=c++" reached FTS5 verbatim, which
// answered "fts5: syntax error near +", and the handler turned that into an
// internal error.
func TestSearchAPIToleratesPunctuation(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	if _, err := env.store.CreatePage(wsID, "Cpp Notes", "", "", "", "html", "", "templates and RAII in modern c++", nil); err != nil {
		t.Fatalf("seed page: %v", err)
	}

	for _, q := range []string{"c++", "a:b", "100%", "guru-picture"} {
		rec := env.get(t, "/api/search?q="+url.QueryEscape(q))
		if rec.Code != http.StatusOK {
			t.Errorf("GET /api/search?q=%s = %d (%s), want 200", q, rec.Code, strings.TrimSpace(rec.Body.String()))
			continue
		}
	}
}
