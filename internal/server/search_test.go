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

// TestLibraryFirstPaintNarrowsBySearch is the regression test for a search box
// that only worked after the client script loaded: the server-rendered library
// read the query for the browser filter but never passed it to the index, so
// first paint showed every page.
func TestLibraryFirstPaintNarrowsBySearch(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	for title, body := range map[string]string{
		"Alpha Page": "quarterly totals across regions",
		"Beta Page":  "unrelated words only",
	} {
		if _, err := env.store.CreatePage(wsID, title, "", "", "", "html", "", body, nil); err != nil {
			t.Fatalf("seed %q: %v", title, err)
		}
	}

	rec := env.get(t, "/?q=quarterly")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /?q=quarterly = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/page/alpha-page") {
		t.Errorf("first paint lost the matching page")
	}
	if strings.Contains(body, "/page/beta-page") {
		t.Errorf("first paint ignored ?q= and listed every page")
	}
	if !strings.Contains(body, "1 pages") {
		t.Errorf("first paint count does not reflect the search")
	}
}
