package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/extract"
	"github.com/udit-001/harbor/internal/render"
	"github.com/udit-001/harbor/internal/urls"
	"github.com/udit-001/harbor/internal/web"
)

const ReadyPath = "/api/ready"
const ReadyPIDHeader = "X-Harbor-Pid"

// NewMux builds the HTTP handler for the Harbor server: CSS serving, JSON API,
// page handlers. This is the testable internal seam — tests construct the mux
// and drive routes through httptest.NewRecorder without booting a real server.
//
// The route table is wrapped in guard, so every route — including one added
// later — answers only requests that came from the dashboard's own origin.
//
// devCSS serves CSS from disk (no embed, no-cache) for `harbor dev`.
func NewMux(store *db.Store, dataDir string, devCSS bool) http.Handler {
	mux := http.NewServeMux()
	broker := NewBroker()

	mux.HandleFunc("GET "+ReadyPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set(ReadyPIDHeader, strconv.Itoa(os.Getpid()))
		w.WriteHeader(http.StatusNoContent)
	})

	// Serve Tailwind CSS. In dev mode (DevCSS) read web/app.css from disk
	// on each request so styling changes are live without a Go rebuild;
	// disable caching so the browser always fetches the freshest file.
	mux.HandleFunc("GET /css/app.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		if devCSS {
			data, err := os.ReadFile("web/app.css")
			if err != nil {
				http.Error(w, "app.css not built — run `harbor dev` from the project root", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Write(data)
			return
		}
		if r.URL.Query().Get("v") == web.CSSVersion {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Write(web.CSS)
	})

	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.FaviconICO)
	})
	mux.HandleFunc("GET /favicon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.FaviconPNG)
	})
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.FaviconSVG)
	})

	mux.HandleFunc("GET /icon-192.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.Icon192)
	})
	mux.HandleFunc("GET /icon-512.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.Icon512)
	})

	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.Manifest)
	})

	// Vendored excalidraw viewer bundles (read-only app family, HARB-PLAN-4).
	// Path is sanitized by stripping the prefix; the remaining segments are
	// matched against the embedded FS so only vendored files can be served.
	mux.HandleFunc("GET /excalidraw/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/excalidraw/")
		if name == "" || strings.Contains(name, "..") {
			http.NotFound(w, r)
			return
		}
		data, err := web.Excalidraw.ReadFile("excalidraw/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ct := "application/octet-stream"
		switch {
		case strings.HasSuffix(name, ".js"):
			ct = "text/javascript; charset=utf-8"
		case strings.HasSuffix(name, ".woff2"):
			ct = "font/woff2"
		case strings.HasSuffix(name, ".md"):
			ct = "text/markdown; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // content-pinned vendor dir
		_, _ = w.Write(data)
	})

	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Write(web.ServiceWorker)
	})

	mux.HandleFunc("GET /stopped.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(web.StoppedPage)
	})

	// JSON API
	mux.HandleFunc("GET /api/workspaces", jsonHandler(handleListWorkspaces(store)))
	mux.HandleFunc("GET /api/workspaces/{id}", jsonHandler(handleGetWorkspace(store)))
	mux.HandleFunc("GET /api/stats", jsonHandler(handleStats(store)))
	mux.HandleFunc("GET /api/search", jsonHandler(handleSearch(store)))
	mux.HandleFunc("GET /api/pages", jsonHandler(handlePagesJSON(store)))
	mux.HandleFunc("GET /api/pages/{slug}/comments", jsonHandler(handleListPageComments(store)))
	mux.HandleFunc("POST /api/pages/{slug}/comments", jsonHandler(handleCreatePageComment(store)))
	mux.HandleFunc("PATCH /api/pages/{slug}/comments/{id}", jsonHandler(handleUpdatePageComment(store)))
	mux.HandleFunc("GET /api/pages/{slug}/changes", jsonHandler(handleListPageChanges(store)))

	// App pages
	mux.HandleFunc("GET /", handleAppShell(store))
	mux.HandleFunc("GET /page/{slug}", handlePageView(store, dataDir))
	mux.HandleFunc("GET /page/{slug}/raw", handleArtifactFile(store, dataDir, false))
	mux.HandleFunc("GET /page/{slug}/download", handleArtifactFile(store, dataDir, true))
	mux.HandleFunc("GET /page/{slug}/view", handlePageViewDoc(store, dataDir))
	mux.HandleFunc("GET /page/{slug}/assets/{path...}", handlePageAssets(store))
	mux.HandleFunc("GET /about", handleAboutPage(store))

	// Live-sync: CLI mutations broadcast through the broker; the dashboard
	// subscribes via SSE. See events.go.
	mux.HandleFunc("GET /api/events", handleSSE(broker))
	mux.HandleFunc("POST /api/notify", handleNotify(broker))

	return guard(mux)
}

// dateShort returns the YYYY-MM-DD prefix of a timestamp.
func dateShort(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

// ── helpers ──

func jsonHandler(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fn(w, r)
	}
}

func jsonResponse(w http.ResponseWriter, v any) {
	json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// writePage renders a full page and writes it to the response. The sidebar
// data is emptied until later tickets add workspace-of-pages navigation.
func writePage(w http.ResponseWriter, title, activeWS string, content string) {
	f := render.Frame{Title: title, ActiveWS: activeWS}
	fmt.Fprint(w, render.Page(f, content))
}

// writeUnavailable renders a 500 inside the app frame, so a failed read says so
// instead of rendering as empty content.
func writeUnavailable(w http.ResponseWriter, message string) {
	w.WriteHeader(http.StatusInternalServerError)
	writePage(w, "Library unavailable", "", render.Notice("Library unavailable", message))
}

// writeNotFound renders a styled 404 page inside the app frame.
func writeNotFound(w http.ResponseWriter, title, message string) {
	w.WriteHeader(http.StatusNotFound)
	writePage(w, title, "", render.NotFound(title, message))
}

// ── API Handlers ──

func handleListWorkspaces(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, _ := store.GetWorkspaces()
		if ws == nil {
			ws = []db.Workspace{}
		}
		jsonResponse(w, ws)
	}
}

func handleGetWorkspace(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		ws, err := store.GetWorkspace(id)
		if err != nil {
			jsonError(w, "not found", 404)
			return
		}
		jsonResponse(w, ws)
	}
}

func handleStats(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, _ := store.GetWorkspaces()
		jsonResponse(w, map[string]any{"totalWorkspaces": len(ws)})
	}
}

// handleSearch performs full-text search over the page library (title,
// description, context, body, tag names/descriptions). Returns flat results.
func handleSearch(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		if q == "" {
			jsonError(w, "missing q", 400)
			return
		}

		pages, err := store.ListPages(db.PageFilter{Query: q})
		if err != nil {
			jsonError(w, "search failed", http.StatusInternalServerError)
			return
		}
		type apiResult struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet,omitempty"`
		}
		results := make([]apiResult, 0, len(pages))
		for _, p := range pages {
			results = append(results, apiResult{
				Type:    "page",
				Title:   p.Title,
				URL:     "/page/" + p.Slug,
				Snippet: truncateSnippet(p.Description, 200),
			})
		}
		jsonResponse(w, results)
	}
}

func truncateSnippet(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= maxLen {
		return trimmed
	}
	cut := maxLen
	for i := maxLen - 1; i >= 1; i-- {
		if runes[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(runes[:cut])) + "..."
}

// ── Pages ──

func handleAboutPage(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writePage(w, "About", "", render.About())
	}
}

// handleAppShell serves the Harbor Library home ("decide" surface): sidebar of
// workspaces + tags, status segment, live-search box, and the page list. Query
// params (status/workspace/tag/q) narrow the list via server-side render.
func handleAppShell(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			writeNotFound(w, "Page not found", "The page you're looking for doesn't exist.")
			return
		}
		data, err := buildLibraryData(store, r)
		if err != nil {
			writeUnavailable(w, "The page list could not be read. The library is still there; check the server log and retry.")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(render.Library(data)))
	}
}

// handlePagesJSON serves the page list as JSON: the display rows the library
// renders, narrowed by the same filter the page shell uses. The client asks here
// for the text match (the index lives on this side) and keeps the status /
// workspace / tag facets in the browser over the rows it gets back, so a pill or
// sidebar click stays instant while a search still runs through FTS.
func handlePagesJSON(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := libraryRows(store, pageFilterFromQuery(r))
		if err != nil {
			jsonError(w, "the page list could not be read", http.StatusInternalServerError)
			return
		}
		jsonResponse(w, rows)
	}
}

// handleListPageComments serves the full comment thread for a page (oldest
// first). The shell's comment panel fetches this when it opens.
func handleListPageComments(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		if _, err := store.PageBySlug(slug); err != nil {
			jsonError(w, "page not found", http.StatusNotFound)
			return
		}
		comments, err := store.ListComments(db.CommentFilter{PageSlug: slug, Status: r.URL.Query().Get("status")})
		if err != nil {
			jsonError(w, "failed to load comments", http.StatusInternalServerError)
			return
		}
		if comments == nil {
			comments = []db.CommentView{}
		}
		jsonResponse(w, comments)
	}
}

// handleListPageChanges serves the changes recorded for a page — what the
// what-changed walkthrough tours. The shell fetches this to know which
// data-cf-change markers exist and their title/description.
func handleListPageChanges(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		if _, err := store.PageBySlug(slug); err != nil {
			jsonError(w, "page not found", http.StatusNotFound)
			return
		}
		changes, err := store.ListChanges(slug, 0)
		if err != nil {
			jsonError(w, "failed to load changes", http.StatusInternalServerError)
			return
		}
		if changes == nil {
			changes = []db.Change{}
		}
		jsonResponse(w, changes)
	}
}

// handleCreatePageComment writes a new comment to the DB for a page. The page
// file is never touched. The multi-anchor `anchors` list is canonical (HARB-29);
// the legacy type/anchor/quote fields are accepted as a single-anchor fallback
// so old clients keep working.
func handleCreatePageComment(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		var body struct {
			Type    string      `json:"type"`
			Anchor  string      `json:"anchor"`
			Quote   string      `json:"quote"`
			Body    string      `json:"body"`
			Anchors []db.Anchor `json:"anchors"`
			ReplyTo int64       `json:"replyTo"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			jsonError(w, "invalid request body", http.StatusBadRequest)
			return
		}
		var (
			created db.CommentView
			err     error
		)
		if len(body.Anchors) > 0 {
			created, err = store.CreateCommentAnchors(slug, body.Body, body.Anchors, body.ReplyTo)
		} else {
			created, err = store.CreateComment(slug, body.Anchor, body.Quote, body.Type, body.Body)
		}
		if err != nil {
			if _, perr := store.PageBySlug(slug); perr != nil {
				jsonError(w, "page not found", http.StatusNotFound)
				return
			}
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		jsonResponse(w, created)
	}
}

// handleUpdatePageComment applies a partial edit to a comment on the page named
// in the URL. The slug is part of the address, not decoration: a comment that
// is not on this page is not found through this page's path. Validation and the
// write happen inside db.PatchComment, so a rejected field changes nothing.
func handleUpdatePageComment(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			jsonError(w, "invalid comment id", http.StatusBadRequest)
			return
		}
		var body struct {
			Body    *string     `json:"body"`
			Anchors []db.Anchor `json:"anchors"`
			Status  *string     `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			jsonError(w, "invalid request body", http.StatusBadRequest)
			return
		}
		current, err := store.CommentByID(id)
		if err != nil || current.PageSlug != slug {
			jsonError(w, "comment not found", http.StatusNotFound)
			return
		}
		out, err := store.PatchComment(id, db.CommentPatch{Body: body.Body, Anchors: body.Anchors, Status: body.Status})
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		jsonResponse(w, out)
	}
}

// pageFilterFromQuery reads the dashboard's whole filter and sort off the URL,
// including the search box. Every surface that narrows or orders a list goes
// through this, so `?q=` and `?sort=` mean the same thing on first paint as they
// do after the client takes over. Unknown sort keys/directions and unknown
// formats normalize to their safe defaults instead of leaking into SQL or UI.
func pageFilterFromQuery(r *http.Request) db.PageFilter {
	q := r.URL.Query()
	format := q.Get("format")
	if !extract.ValidArtifactFormat(format) {
		format = ""
	}
	sort, dir := db.NormalizePageSort(q.Get("sort"), q.Get("dir"))
	return db.PageFilter{
		Status:        q.Get("status"),
		WorkspaceSlug: q.Get("workspace"),
		TagName:       q.Get("tag"),
		Format:        format,
		Query:         q.Get("q"),
		Sort:          sort,
		Dir:           dir,
	}
}

// libraryRows builds the render rows for a filter. One query via
// ListPageRows (workspace name, tags, and open-feedback counts are all folded
// into it — no per-page follow-ups). filter.Query, when set, narrows by the
// same index match the CLI and API use.
//
// A read that fails returns its error. It used to return an empty slice, which
// rendered as "0 pages": a broken index was indistinguishable from a library
// with nothing in it, and the one state a reader needed to see was the one the
// UI hid.
func libraryRows(store *db.Store, filter db.PageFilter) ([]render.PageRow, error) {
	list, err := store.ListPageRows(filter)
	if err != nil {
		return nil, err
	}
	rows := make([]render.PageRow, 0, len(list))
	for _, p := range list {
		rows = append(rows, render.PageRow{
			Slug:         p.Slug,
			Title:        p.Title,
			Desc:         p.Description,
			Workspace:    p.Workspace,
			Format:       p.Format,
			Status:       p.Status,
			Tags:         p.TagList(),
			Created:      p.CreatedAt,
			Updated:      p.UpdatedAt,
			FeedbackOpen: p.FeedbackOpen,
		})
	}
	return rows, nil
}

func buildLibraryData(store *db.Store, r *http.Request) (render.LibraryData, error) {
	filter := pageFilterFromQuery(r)

	data := render.LibraryData{Filter: renderLibraryFilter(filter)}

	facets, err := store.CountPageFacets(filter)
	if err != nil {
		return data, err
	}
	data.StatusCounts = facets.Status
	data.FormatCounts = facets.Format
	data.AllCount = facets.All
	for _, w := range mustWorkspaces(store) {
		data.Workspaces = append(data.Workspaces, render.LibrarySection{Name: w.Name, Count: facets.Workspace[w.Name]})
	}
	for _, t := range mustTags(store) {
		data.Tags = append(data.Tags, render.LibrarySection{Name: t.Name, Count: facets.Tag[t.Name]})
	}

	pages, err := libraryRows(store, filter)
	if err != nil {
		return data, err
	}
	data.Pages = pages
	data.Total = len(data.Pages)
	data.HrefQuery = filterQueryString(filter)
	return data, nil
}

// renderLibraryFilter maps the store filter onto the library view model.
func renderLibraryFilter(filter db.PageFilter) render.LibraryFilter {
	return render.LibraryFilter{
		Status:    filter.Status,
		Workspace: filter.WorkspaceSlug,
		Tag:       filter.TagName,
		Format:    filter.Format,
		Q:         filter.Query,
		Sort:      filter.Sort,
		Dir:       filter.Dir,
	}
}

// filterQueryString carries the current set across a page-link navigation and
// shareable URLs through the one query-string builder the library uses.
func filterQueryString(filter db.PageFilter) string {
	return render.LibraryQueryString(renderLibraryFilter(filter))
}

// managedArtifactPath resolves the served copy through internal/artifacts —
// the store layout has exactly one definition.
func managedArtifactPath(dataDir, workspaceName, slug, format string) string {
	return artifacts.Path(dataDir, workspaceName, slug, format)
}

func formatContentType(format string, data []byte) string {
	switch format {
	case extract.ArtifactPDF:
		return "application/pdf"
	case extract.ArtifactSVG:
		return "image/svg+xml"
	case extract.ArtifactImage:
		ct := http.DetectContentType(data)
		if !strings.HasPrefix(ct, "image/") {
			return "application/octet-stream"
		}
		return ct
	case extract.ArtifactMarkdown:
		return "text/markdown; charset=utf-8"
	case extract.ArtifactText:
		return "text/plain; charset=utf-8"
	case extract.ArtifactExcalidraw:
		return "application/json"
	default:
		return "text/html; charset=utf-8"
	}
}

func downloadExtension(format, contentType string, data []byte) string {
	switch format {
	case extract.ArtifactMarkdown:
		return ".md"
	case extract.ArtifactText:
		return ".txt"
	case extract.ArtifactImage:
		switch contentType {
		case "image/png":
			return ".png"
		case "image/jpeg":
			return ".jpg"
		case "image/gif":
			return ".gif"
		case "image/webp":
			return ".webp"
		case "image/bmp":
			return ".bmp"
		case "image/x-icon":
			if bytes.HasPrefix(data, []byte("\x00\x00\x02\x00")) {
				return ".cur"
			}
			return ".ico"
		default:
			return ".bin"
		}
	default:
		return "." + format
	}
}

func handleArtifactFile(store *db.Store, dataDir string, attachment bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := store.PageBySlug(r.PathValue("slug"))
		var ws db.Workspace
		if err == nil {
			ws, err = store.GetWorkspace(page.WorkspaceID)
		}
		if err != nil {
			if attachment && !errors.Is(err, db.ErrNotFound) {
				http.Error(w, "Could not look up the artifact in Harbor. Try again.", http.StatusInternalServerError)
			} else {
				writeRawNotFound(w)
			}
			return
		}
		data, err := os.ReadFile(managedArtifactPath(dataDir, ws.Name, page.Slug, page.Format))
		if err != nil {
			switch {
			case !attachment:
				writeRawNotFound(w)
			case errors.Is(err, os.ErrNotExist):
				http.Error(w, "Artifact file is missing. Restore the file in Harbor and try again.", http.StatusNotFound)
			default:
				http.Error(w, "Could not read the artifact file. Check the file in Harbor and try again.", http.StatusInternalServerError)
			}
			return
		}
		contentType := formatContentType(page.Format, data)
		w.Header().Set("Content-Type", contentType)
		if attachment {
			name := page.Slug + downloadExtension(page.Format, contentType, data)
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		}
		_, _ = w.Write(data)
	}
}

// handlePageAssets serves a page's workspace assets: GET /page/{slug}/assets/*
// maps to <the page's workspace>/assets/* — so an artifact referencing
// assets/foo.css relatively just works, byte-for-byte, with no rewrite.
// Workspace-scoped on purpose: two workspaces may hold different files under
// the same name; the page's own workspace wins. Assets are raw by model (no
// DB row), so this is a plain guarded file serve.
func handlePageAssets(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := store.PageBySlug(r.PathValue("slug"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ws, err := store.GetWorkspace(page.WorkspaceID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		root := filepath.Join(ws.Path, "assets")
		req := filepath.Clean(filepath.Join(root, r.PathValue("path")))
		if req != root && !strings.HasPrefix(req, root+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, req)
	}
}

// handlePageViewDoc serves derived views the pageview iframe can host:
// text-frame formats render from their source (markdown via goldmark, text as
// styled <pre>), excalidraw gets the vendored read-only viewer shell, svg gets
// a zoom/pan stage over the drawing's live DOM. The stored file is never
// touched — the view is derived on read, raw bytes remain at /raw (pop-out
// shows them). html/pdf/image don't route here; the iframe points at /raw.
func handlePageViewDoc(store *db.Store, dataDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := store.PageBySlug(r.PathValue("slug"))
		if err != nil {
			writeRawNotFound(w)
			return
		}

		// App family: the shell only needs the raw URL — it fetches the scene
		// itself, so no file read here.
		if page.Format == extract.ArtifactExcalidraw {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			rawURL := "/page/" + page.Slug + "/raw"
			_, _ = w.Write([]byte(render.ExcalidrawView(render.PageMeta{Slug: page.Slug, Title: page.Title, Format: page.Format}, rawURL)))
			return
		}

		// SVG: same fetch-it-yourself seam as excalidraw — a zoom/pan stage over
		// live DOM (comment capture, jumps, and tour markers all keep working).
		// A bare SVG document renders at whatever intrinsic size it wants; the
		// stage gives fit / 100% / zoom / pan instead. /raw stays byte-for-byte.
		if page.Format == extract.ArtifactSVG {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			rawURL := "/page/" + page.Slug + "/raw"
			_, _ = w.Write([]byte(render.SVGView(render.PageMeta{Slug: page.Slug, Title: page.Title, Format: page.Format}, rawURL)))
			return
		}

		wsName := ""
		if ws, werr := store.GetWorkspace(page.WorkspaceID); werr == nil {
			wsName = ws.Name
		}
		data, err := os.ReadFile(managedArtifactPath(dataDir, wsName, page.Slug, page.Format))
		if err != nil {
			writeRawNotFound(w)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(render.TextFrameView(render.PageMeta{Slug: page.Slug, Title: page.Title, Format: page.Format}, string(data))))
	}
}

func writeRawNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("page not found"))
}

// handlePageView serves the page view (consume surface): one shared header for
// container ⇄ full modes, an iframe onto /page/{slug}/raw. prev/next are scoped
// to the current Library set (the filter query params).
func handlePageView(store *db.Store, dataDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := store.PageBySlug(r.PathValue("slug"))
		if err != nil {
			writeRawNotFound(w)
			return
		}

		filter := pageFilterFromQuery(r)
		set, listErr := libraryRows(store, filter) // ordered current set
		if listErr != nil {
			writeUnavailable(w, "The page list could not be read, so this page has no place in it. Retry once the library is readable.")
			return
		}
		prevURL, nextURL := "", ""
		wsName := ""
		tags := []string{}
		openFb := 0
		for i, row := range set {
			if row.Slug != page.Slug {
				continue
			}
			// The row already carries everything the header needs (workspace,
			// tags, open feedback) — no follow-up queries for the current page.
			wsName, tags, openFb = row.Workspace, row.Tags, row.FeedbackOpen
			if i > 0 {
				prevURL = "/page/" + set[i-1].Slug + filterQueryString(filter)
			}
			if i < len(set)-1 {
				nextURL = "/page/" + set[i+1].Slug + filterQueryString(filter)
			}
			break
		}
		if wsName == "" {
			// Direct visit with a filter that excludes this page (or a dangling
			// workspace): fall back to direct lookups for the header.
			if ws, werr := store.GetWorkspace(page.WorkspaceID); werr == nil {
				wsName = ws.Name
			}
			if ts, terr := store.TagsForPage(page.Slug); terr == nil {
				tags = []string{}
				for _, t := range ts {
					tags = append(tags, t.Name)
				}
			}
			if m, merr := store.OpenCommentCounts(); merr == nil {
				openFb = m[page.Slug]
			}
		}

		// The iframe src follows the view family: native formats (html/pdf/
		// image) serve their raw bytes; text-frame formats (markdown/text),
		// excalidraw, and svg get the derived view. Pop-out always targets the
		// raw bytes.
		iframeURL := "/page/" + page.Slug + "/raw"
		switch page.Format {
		case extract.ArtifactMarkdown, extract.ArtifactText, extract.ArtifactExcalidraw, extract.ArtifactSVG:
			iframeURL = "/page/" + page.Slug + "/view"
		}
		data := render.PageViewData{
			Slug:         page.Slug,
			Title:        page.Title,
			Status:       page.Status,
			Format:       page.Format,
			Workspace:    wsName,
			Tags:         tags,
			IframeURL:    iframeURL,
			RawURL:       "/page/" + page.Slug + "/raw",
			DownloadURL:  "/page/" + page.Slug + "/download",
			BackURL:      "/" + filterQueryString(filter),
			PrevURL:      prevURL,
			NextURL:      nextURL,
			FeedbackOpen: openFb,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The shell embeds behavior (inline JS) and live state (open-comment
		// badge) — after a harbor rebuild an open tab must not keep serving the
		// old document from memory/cache. Revalidate every time.
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(render.PageView(data)))
	}
}

func mustWorkspaces(store *db.Store) []db.Workspace {
	ws, err := store.GetWorkspaces()
	if err != nil {
		return nil
	}
	return ws
}

func mustTags(store *db.Store) []db.Tag {
	tags, err := store.ListTags()
	if err != nil {
		return nil
	}
	return tags
}

func shortDate(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

// ── Live-sync: SSE subscribe + CLI notify broadcast ──

// handleSSE opens a Server-Sent Events stream that delivers broker
// broadcasts to the dashboard client. The topic query param selects
// which event stream to subscribe to ("workspace:<name>" or "home").
// The handler blocks until the client disconnects (r.Context cancelled),
// then unsubscribes to release the broker's channel.
func handleSSE(b *Broker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		topic := r.URL.Query().Get("topic")
		if topic == "" {
			jsonError(w, "missing topic", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		// Prevent the response from being buffered by intermediaries.
		// Localhost has none, but the header is cheap insurance.
		w.Header().Set("X-Accel-Buffering", "no")

		// SSE connections are long-lived; the server's global WriteTimeout
		// (30s) would otherwise kill them. Clear the deadline for this
		// connection only — other routes keep the timeout backstop.
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		// Write a comment line so the client knows the stream is live
		// before any broadcast arrives.
		fmt.Fprintf(w, ":connected\n\n")
		flusher.Flush()

		ch, unsub := b.Subscribe(topic)
		defer unsub()

		ctx := r.Context()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				data, _ := json.Marshal(ev)
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
			}
		}
	}
}

// handleNotify accepts a JSON payload from the CLI and broadcasts it to
// dashboard clients. For topic-scoped events ("changed", "page-changed"),
// it broadcasts to the named topic's subscribers. For "navigate" events
// (agent-driven URL navigation), the url must be a dashboard path — checked
// here, before the broadcast, because every open tab will follow it — and the
// event goes to all subscribers regardless of topic. Returns JSON with the
// delivered subscriber count.
func handleNotify(b *Broker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Topic    string `json:"topic"`
			Type     string `json:"type"`
			PageType string `json:"pageType"`
			Seq      int    `json:"seq"`
			Slug     string `json:"slug"`
			URL      string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			jsonError(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if body.Type == "" {
			jsonError(w, "type is required", http.StatusBadRequest)
			return
		}
		ev := Event{
			Type:     body.Type,
			PageType: body.PageType,
			Seq:      body.Seq,
			Slug:     body.Slug,
			URL:      body.URL,
		}
		var delivered int
		if body.Type == "navigate" {
			target, ok := urls.DashboardPath(body.URL)
			if !ok {
				jsonError(w, "url must be a path on the dashboard", http.StatusBadRequest)
				return
			}
			ev.URL = target
			delivered = b.BroadcastAll(ev)
		} else {
			if body.Topic == "" {
				jsonError(w, "topic is required for non-navigate events", http.StatusBadRequest)
				return
			}
			delivered = b.Broadcast(body.Topic, ev)
		}
		jsonResponse(w, map[string]int{"delivered": delivered})
	}
}
