package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/udit-001/harbor/internal/render"
)

// TestSearchAPIToleratesPunctuation is the regression test for the 500 a
// punctuated search returned. "/api/search?q=c++" reached FTS5 verbatim, which
// answered "fts5: syntax error near +", and the handler turned that into an
// internal error.
func TestSearchAPIToleratesPunctuation(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	if _, err := env.createPage(wsID, "Cpp Notes", "", "", "", "html", "", "templates and RAII in modern c++", nil); err != nil {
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
		if _, err := env.createPage(wsID, title, "", "", "", "html", "", body, nil); err != nil {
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

// TestPagesAPIAnswersSearchBoxFromTheIndex is the contract the library's search
// box depends on: /api/pages narrows by the same FTS match as first paint, so a
// query that reaches page body text is found in both. The client used to
// substring-match titles and tags over the fetched list, so a body-only word was
// found on first paint and lost the moment the script took over.
func TestPagesAPIAnswersSearchBoxFromTheIndex(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	// "quarterly" appears in this page's body and nowhere else: not in a title,
	// a description, a tag, or a workspace name.
	if _, err := env.createPage(wsID, "Alpha Page", "a chart", "", "", "html", "", "quarterly totals across regions", nil); err != nil {
		t.Fatalf("seed alpha: %v", err)
	}
	if _, err := env.createPage(wsID, "Beta Page", "", "", "", "html", "", "unrelated words only", nil); err != nil {
		t.Fatalf("seed beta: %v", err)
	}

	var rows []render.PageRow
	rec := env.get(t, "/api/pages?q=quarterly")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/pages?q=quarterly = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode rows: %v", err)
	}
	if len(rows) != 1 || rows[0].Slug != "alpha-page" {
		t.Fatalf("search rows = %+v, want only the page whose body matches", rows)
	}

	// No query means the whole library, which is what the client keeps in hand
	// for the facet filters.
	json.Unmarshal(env.get(t, "/api/pages").Body.Bytes(), &rows)
	if len(rows) != 2 {
		t.Fatalf("unfiltered rows = %d, want 2", len(rows))
	}

	// Punctuation reaches here from a search box: it must be a plain query.
	if rec := env.get(t, "/api/pages?q="+url.QueryEscape("c++")); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/pages?q=c++ = %d", rec.Code)
	}
}

func TestSearchSnippetKeepsCharactersWhole(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	desc := strings.Repeat("漢", 250)
	if _, err := env.createPage(wsID, "CJK Page", desc, "", "", "html", "", "needle body", nil); err != nil {
		t.Fatalf("seed page: %v", err)
	}

	rec := env.get(t, "/api/search?q=needle")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/search?q=needle = %d (%s)", rec.Code, rec.Body.String())
	}
	var results []struct {
		Title   string `json:"title"`
		Snippet string `json:"snippet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &results); err != nil {
		t.Fatalf("decode results: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	if !utf8.ValidString(results[0].Snippet) {
		t.Fatalf("snippet is not valid UTF-8: %q", results[0].Snippet)
	}
	if want := strings.Repeat("漢", 200) + "..."; results[0].Snippet != want {
		t.Fatalf("snippet = %q, want %q", results[0].Snippet, want)
	}
}
