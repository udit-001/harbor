package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/db"
)

// testEnv bundles a store and mux for server tests. The store uses a real
// SQLite temp file (matching db test pattern). Workspace files are written
// to a real temp dir so handlers that read from disk work correctly.
type testEnv struct {
	store   *db.Store
	mux     http.Handler
	wsDir   string
	dataDir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	wsDir := filepath.Join(dir, "alpha")
	os.MkdirAll(filepath.Join(wsDir, "assets"), 0755)

	store.AddWorkspace(db.Workspace{Name: "alpha", Topic: "Alpha", Path: wsDir})

	// Workspace documents.
	os.WriteFile(filepath.Join(wsDir, "RESOURCES.md"), []byte("{some placeholder}"), 0644)
	os.WriteFile(filepath.Join(wsDir, "NOTES.md"), []byte("# Notes\n\nReal notes"), 0644)

	dataDir := filepath.Join(dir, "store")
	return &testEnv{store: store, mux: NewMux(store, dataDir, false), wsDir: wsDir, dataDir: dataDir}
}

// createPage seeds a page with a slug derived from the title.
func (e *testEnv) createPage(wsID int64, title, description, context, status, format, originPath, bodyText string, tagNames []string) (db.Page, error) {
	return e.store.CreatePage(wsID, db.Slugify(title), title, description, context, status, format, originPath, bodyText, tagNames)
}

func (e *testEnv) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	return e.serve(newRequest("GET", target, nil))
}

// serve drives one request through the mux.
func (e *testEnv) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

// newRequest builds a request from the dashboard's own origin. httptest
// defaults Host to example.com, which guard refuses.
func newRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:7788"
	return req
}

func (e *testEnv) workspaceID(t *testing.T) int64 {
	t.Helper()
	rec := e.get(t, "/api/workspaces")
	var wsList []db.Workspace
	json.Unmarshal(rec.Body.Bytes(), &wsList)
	if len(wsList) == 0 {
		t.Fatal("no workspaces in test store")
	}
	return wsList[0].ID
}

// ── Smoke tests: surviving routes return 200 + correct content-type ──

func TestSmokeAPIRoutes(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	id := strconv.FormatInt(wsID, 10)

	cases := []struct {
		name        string
		path        string
		wantContent string
	}{
		{"workspaces", "/api/workspaces", "application/json"},
		{"workspace-by-id", "/api/workspaces/" + id, "application/json"},
		{"stats", "/api/stats", "application/json"},
		{"search", "/api/search?q=alpha", "application/json"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := env.get(t, c.path)
			if rec.Code != 200 {
				t.Errorf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, c.wantContent) {
				t.Errorf("content-type = %q, want prefix %q", ct, c.wantContent)
			}
		})
	}
}

func TestSmokePageRoutes(t *testing.T) {
	env := newTestEnv(t)

	cases := []struct {
		name string
		path string
	}{
		{"css", "/css/app.css"},
		{"dashboard", "/"},
		{"about", "/about"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := env.get(t, c.path)
			if rec.Code != 200 {
				t.Errorf("status = %d, want 200; body: %s", rec.Code, rec.Body.String()[:min(200, rec.Body.Len())])
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, "text/") {
				t.Errorf("content-type = %q, want text/ prefix", ct)
			}
		})
	}
}

func TestPWAStaticRoutes(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name, path, wantContent string
	}{
		{"manifest", "/manifest.webmanifest", "application/manifest+json"},
		{"service-worker", "/sw.js", "application/javascript"},
		{"stopped-page", "/stopped.html", "text/html"},
		{"icon-192", "/icon-192.png", "image/png"},
		{"icon-512", "/icon-512.png", "image/png"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := env.get(t, c.path)
			if rec.Code != 200 {
				t.Errorf("status = %d, want 200", rec.Code)
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, c.wantContent) {
				t.Errorf("content-type = %q, want prefix %q", ct, c.wantContent)
			}
		})
	}
}

func TestPWAAppPages(t *testing.T) {
	env := newTestEnv(t)
	page, err := env.createPage(env.workspaceID(t), "PWA test", "", "", "", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/about", "/page/" + page.Slug} {
		res := env.get(t, path)
		if res.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, res.Code)
		}
		for _, want := range []string{`rel="manifest" href="/manifest.webmanifest"`, `serviceWorker.register('/sw.js')`} {
			if !strings.Contains(res.Body.String(), want) {
				t.Errorf("%s missing %s", path, want)
			}
		}
	}
}

func TestPWAShellCacheVersions(t *testing.T) {
	env := newTestEnv(t)
	css := env.get(t, "/css/app.css")
	digest := sha256.Sum256(css.Body.Bytes())
	cssURL := "/css/app.css?v=" + hex.EncodeToString(digest[:8])
	if !strings.Contains(env.get(t, "/about").Body.String(), cssURL) {
		t.Errorf("about page must request the current stylesheet at %s", cssURL)
	}
	if got := env.get(t, cssURL).Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("versioned stylesheet cache policy = %q", got)
	}
	if got := env.get(t, "/css/app.css?v=old").Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("mismatched stylesheet version cache policy = %q", got)
	}
	stopped := env.get(t, "/stopped.html")
	digest = sha256.Sum256(stopped.Body.Bytes())
	if !strings.Contains(env.get(t, "/sw.js").Body.String(), "harbor-shell-"+hex.EncodeToString(digest[:8])) {
		t.Error("stopped-page bytes must version the service worker cache")
	}
}

func TestLibraryHome(t *testing.T) {
	env := newTestEnv(t)
	rec := env.get(t, "/")
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()

	checks := []struct{ name, want string }{
		{"brand", "harbor"},
		{"page title", "All pages"},
		{"empty prompt", "No pages yet"},
		{"empty copy (human-facing, no CLI)", "nothing for you to do"},
		{"search box", `id="q"`},
		{"status segment", "Published"},
	}
	for _, c := range checks {
		if !strings.Contains(body, c.want) {
			t.Errorf("library HTML missing %s (%q)", c.name, c.want)
		}
	}
}

func TestLibraryListsSeededPages(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	if _, err := env.store.CreateTag("finance", "money"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.createPage(wsID, "Revenue Deep Dive", "quarterly analysis", "board", "", "",
		"", "revenue hero body", []string{"finance"}); err != nil {
		t.Fatalf("create page: %v", err)
	}

	// Home renders the row with workspace + tag + status.
	body := env.get(t, "/").Body.String()
	for _, want := range []string{`href="/page/revenue-deep-dive"`, "Revenue Deep Dive", "alpha", "finance"} {
		if !strings.Contains(body, want) {
			t.Errorf("library home missing %q", want)
		}
	}

	// Status segment renders backend: published shows the row, draft hides it.
	if got := env.get(t, "/?status=published").Body.String(); strings.Contains(got, "Revenue Deep Dive") {
		t.Error("published filter should not show a draft page")
	}
	if got := env.get(t, "/?status=draft").Body.String(); !strings.Contains(got, "Revenue Deep Dive") {
		t.Error("draft filter should show the draft page")
	}

	// /api/pages serves the full dataset as JSON for client-side filtering —
	// unfiltered, so the browser can narrow status/search/workspace/tag locally.
	buf := env.get(t, "/api/pages")
	ct := buf.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("/api/pages content-type = %q, want application/json", ct)
	}
	bodyJSON := buf.Body.String()
	for _, want := range []string{`"slug":"revenue-deep-dive"`, "Revenue Deep Dive", `"workspace":"alpha"`, `"status":"draft"`, `"finance"`} {
		if !strings.Contains(bodyJSON, want) {
			t.Errorf("/api/pages JSON missing %q in: %s", want, bodyJSON)
		}
	}
	if strings.Contains(bodyJSON, "<div") {
		t.Errorf("/api/pages should return JSON, not HTML, got: %s", bodyJSON)
	}
}

func TestPageViewAndRaw(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)

	const html = `<!doctype html><html><head><title>deep</title></head><body><h1>Revenue Deep Dive</h1><p>raw hero</p></body></html>`
	if _, err := env.createPage(wsID, "Revenue Deep Dive", "quarterly", "board", "", "", "", "raw hero", nil); err != nil {
		t.Fatalf("create page: %v", err)
	}
	// Managed file byte-for-byte (no injection/restyle): the server serves it as-is.
	dir := filepath.Join(env.dataDir, "store", "alpha")
	os.MkdirAll(dir, 0755)
	os.WriteFile(filepath.Join(dir, "revenue-deep-dive.html"), []byte(html), 0644)

	// Raw serves the exact bytes.
	raw := env.get(t, "/page/revenue-deep-dive/raw")
	if raw.Code != 200 {
		t.Fatalf("raw status = %d, want 200", raw.Code)
	}
	if got := raw.Body.String(); got != html {
		t.Errorf("raw body not byte-for-byte:\n%q", got)
	}

	// Page view renders the header + iframe onto the raw URL, title intact.
	view := env.get(t, "/page/revenue-deep-dive").Body.String()
	for _, want := range []string{`src="/page/revenue-deep-dive/raw"`, "Revenue Deep Dive", `data-slug="revenue-deep-dive"`, "Pop out", "alpha"} {
		if !strings.Contains(view, want) {
			t.Errorf("page view missing %q", want)
		}
	}

	// Missing page/raw → 404.
	if env.get(t, "/page/nope/raw").Code != 404 {
		t.Error("missing raw page should 404")
	}
	if env.get(t, "/page/nope").Code != 404 {
		t.Error("missing page view should 404")
	}
}

// TestSVGPageViewRoutes pins the svg seam: the pageview iframe hosts the
// derived viewer at /view (not /raw), /raw stays byte-for-byte, and the
// viewer shell wires its fetch/base to the raw endpoint.
func TestSVGPageViewRoutes(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)

	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2400 1200"><rect width="2400" height="1200" fill="#fff"/><circle cx="600" cy="600" r="300" fill="#5e81ac"/></svg>`
	if _, err := env.createPage(wsID, "Morning Loop", "", "", "published", "svg", "", "", nil); err != nil {
		t.Fatalf("create page: %v", err)
	}
	dir := filepath.Join(env.dataDir, "store", "alpha")
	os.MkdirAll(dir, 0755)
	os.WriteFile(filepath.Join(dir, "morning-loop.svg"), []byte(svg), 0644)

	// Page view points the iframe at the derived view, not raw bytes.
	view := env.get(t, "/page/morning-loop").Body.String()
	for _, want := range []string{`src="/page/morning-loop/view"`, `href="/page/morning-loop/raw"`} {
		if !strings.Contains(view, want) {
			t.Errorf("svg page view missing %q", want)
		}
	}
	if strings.Contains(view, `src="/page/morning-loop/raw"`) {
		t.Error("svg page view must not point the iframe at /raw")
	}

	// Viewer shell: stage + toolbar present, base/fetch pinned to raw.
	doc := env.get(t, "/page/morning-loop/view")
	if doc.Code != 200 {
		t.Fatalf("view status = %d, want 200", doc.Code)
	}
	if ct := doc.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("view content-type = %q, want text/html", ct)
	}
	body := doc.Body.String()
	for _, want := range []string{`id="stage"`, `id="zFit"`, `<base href="/page/morning-loop/raw">`, `image/svg+xml`} {
		if !strings.Contains(body, want) {
			t.Errorf("svg viewer missing %q", want)
		}
	}

	// Raw keeps serving the exact bytes (pop-out parity).
	raw := env.get(t, "/page/morning-loop/raw")
	if got := raw.Body.String(); got != svg {
		t.Error("svg raw body not byte-for-byte")
	}
}

func TestPageDownload(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	dir := filepath.Join(env.dataDir, "store", "alpha")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		format, ext, body string
	}{
		{"html", ".html", `<link rel="stylesheet" href="assets/style.css"><main>Hello</main>`},
		{"markdown", ".md", "# Notes\n"},
		{"text", ".txt", "Notes\n"},
		{"pdf", ".pdf", "%PDF-1.7\n"},
		{"svg", ".svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`},
		{"excalidraw", ".excalidraw", `{"type":"excalidraw","elements":[]}`},
		{"image", ".png", "\x89PNG\r\n\x1a\n"},
		{"image", ".jpg", "\xff\xd8\xff"},
		{"image", ".gif", "GIF89a"},
		{"image", ".webp", "RIFF\x00\x00\x00\x00WEBPVP8 "},
		{"image", ".bmp", "BM"},
		{"image", ".ico", "\x00\x00\x01\x00\x01\x00"},
		{"image", ".cur", "\x00\x00\x02\x00\x01\x00"},
		{"image", ".bin", "unrecognized image bytes"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			page, err := env.createPage(wsID, "Download "+tc.ext, "", "", "", tc.format, "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, page.Slug+"."+tc.format), []byte(tc.body), 0644); err != nil {
				t.Fatal(err)
			}
			path := "/page/" + page.Slug
			download := env.get(t, path+"/download")
			if download.Code != http.StatusOK || download.Body.String() != tc.body {
				t.Fatalf("download returned %d and %q", download.Code, download.Body.String())
			}
			disposition, params, err := mime.ParseMediaType(download.Header().Get("Content-Disposition"))
			if err != nil || disposition != "attachment" || params["filename"] != page.Slug+tc.ext {
				t.Errorf("unexpected download disposition %q", download.Header().Get("Content-Disposition"))
			}
			raw := env.get(t, path+"/raw")
			if raw.Code != http.StatusOK || raw.Body.String() != tc.body || raw.Header().Get("Content-Disposition") != "" || raw.Header().Get("Content-Type") != download.Header().Get("Content-Type") {
				t.Errorf("raw returned %d, %v, %q", raw.Code, raw.Header(), raw.Body.String())
			}
			view := env.get(t, path).Body.String()
			if !strings.Contains(view, `href="`+path+`/download" data-tooltip="Download artifact"`) {
				t.Error("page toolbar is missing the download link")
			}
		})
	}

	missingFile, err := env.createPage(wsID, "Missing File", "", "", "", "html", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	unreadableFile, err := env.createPage(wsID, "Unreadable File", "", "", "", "html", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, unreadableFile.Slug+".html"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		slug string
		want int
	}{
		{"missing-page", http.StatusNotFound},
		{missingFile.Slug, http.StatusNotFound},
		{unreadableFile.Slug, http.StatusInternalServerError},
	} {
		path := "/page/" + tc.slug
		download := env.get(t, path+"/download")
		if download.Code != tc.want || download.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s/download returned %d, disposition %q, body %q", path, download.Code, download.Header().Get("Content-Disposition"), download.Body.String())
		}
		raw := env.get(t, path+"/raw")
		if raw.Code != http.StatusNotFound || raw.Body.String() != "page not found" || raw.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s/raw returned %d, %v, %q", path, raw.Code, raw.Header(), raw.Body.String())
		}
	}
}

func TestPageDownloadLookupFailure(t *testing.T) {
	env := newTestEnv(t)
	if err := env.store.Close(); err != nil {
		t.Fatal(err)
	}
	res := env.get(t, "/page/unavailable/download")
	if res.Code != http.StatusInternalServerError || res.Header().Get("Content-Disposition") != "" {
		t.Errorf("download returned %d, disposition %q, body %q", res.Code, res.Header().Get("Content-Disposition"), res.Body.String())
	}
}

func TestSearchAPIOverPages(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	if _, err := env.createPage(wsID, "Machine Learning Roadmap", "linear algebra first", "career", "", "", "", "linear algebra body", nil); err != nil {
		t.Fatalf("create page: %v", err)
	}

	rec := env.get(t, "/api/search?q=algebra")
	if rec.Code != 200 {
		t.Fatalf("search status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var results []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 {
		t.Fatal("search for 'algebra' returned no page results")
	}
	if results[0]["type"] != "page" || results[0]["title"] != "Machine Learning Roadmap" {
		t.Errorf("first result = %v, want a page titled 'Machine Learning Roadmap'", results[0])
	}
	if url, _ := results[0]["url"].(string); url != "/page/machine-learning-roadmap" {
		t.Errorf("result url = %v, want /page/machine-learning-roadmap", results[0]["url"])
	}
}
