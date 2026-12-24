package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/udit-001/harbor/internal/render"
)

func parseLibraryDoc(t *testing.T, body string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse HTML: %v", err)
	}
	return doc
}

func docText(doc *goquery.Document, selector string) string {
	return strings.TrimSpace(doc.Find(selector).First().Text())
}

func docChecked(doc *goquery.Document, selector string) bool {
	return doc.Find(selector).First().AttrOr("aria-checked", "") == "true"
}

// TestLibraryFirstPaintHonorsFormatAndSort is the first-paint parity contract
// for the new controls: a deep link with format/sort must render the same
// narrowed, ordered rows the client would compute, and row/status links must
// carry that state onward.
func TestLibraryFirstPaintHonorsFormatAndSort(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	for _, p := range []struct{ title, format, status string }{
		{"Zebra Notes", "markdown", "draft"},
		{"apple Notes", "markdown", "draft"},
		{"Mango Report", "pdf", "draft"},
	} {
		if _, err := env.store.CreatePage(wsID, p.title, "", "", p.status, p.format, "", "body", nil); err != nil {
			t.Fatalf("seed %s: %v", p.title, err)
		}
	}

	rec := env.get(t, "/?format=markdown&sort=title&dir=desc")
	if rec.Code != 200 {
		t.Fatalf("GET filtered library = %d, want 200", rec.Code)
	}
	doc := parseLibraryDoc(t, rec.Body.String())

	var titles, hrefs []string
	doc.Find("#list .row").Each(func(_ int, row *goquery.Selection) {
		titles = append(titles, strings.TrimSpace(row.Find(".name").Text()))
		hrefs = append(hrefs, row.AttrOr("href", ""))
	})
	// Markdown only, title case-insensitive descending: Zebra before apple.
	if got := strings.Join(titles, "|"); got != "Zebra Notes|apple Notes" {
		t.Errorf("first paint rows = %q, want markdown rows in title-desc order", got)
	}
	if len(hrefs) != 2 || hrefs[0] != "/page/zebra-notes?format=markdown&sort=title&dir=desc" {
		t.Errorf("row links = %v, want format and sort preserved", hrefs)
	}

	// Controls reflect the deep link.
	if got := docText(doc, "#sort-label"); got != "Title" {
		t.Errorf("sort label = %q, want Title", got)
	}
	if !docChecked(doc, `#sort-menu [data-sort="title"]`) {
		t.Errorf("sort menu does not mark Title checked")
	}
	if got := docText(doc, "#type-label"); got != "Markdown" {
		t.Errorf("type label = %q, want Markdown", got)
	}
	if _, hidden := doc.Find("#type-dot").Attr("hidden"); hidden {
		t.Errorf("active type filter should show the accent dot")
	}

	// Opening a row keeps the filtered/ordered set for prev/next and Back.
	pv := env.get(t, "/page/zebra-notes?format=markdown&sort=title&dir=desc")
	if pv.Code != 200 {
		t.Fatalf("GET page view = %d, want 200", pv.Code)
	}
	pvDoc := parseLibraryDoc(t, pv.Body.String())
	links := map[string]bool{}
	pvDoc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		links[a.AttrOr("href", "")] = true
	})
	for _, want := range []string{
		"/?format=markdown&sort=title&dir=desc",
		"/page/apple-notes?format=markdown&sort=title&dir=desc",
	} {
		if !links[want] {
			t.Errorf("page view missing preserved navigation link %q", want)
		}
	}
}

// TestLibraryFirstPaintScopedFacetCounts checks the server-rendered counts
// follow the same skip-own-dimension rule the client uses: status counts ignore
// the active status and respect format, while type counts ignore format.
func TestLibraryFirstPaintScopedFacetCounts(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	for _, p := range []struct{ title, format, status string }{
		{"Markdown Pub", "markdown", "published"},
		{"Markdown Draft", "markdown", "draft"},
		{"PDF Pub", "pdf", "published"},
	} {
		if _, err := env.store.CreatePage(wsID, p.title, "", "", p.status, p.format, "", "body", nil); err != nil {
			t.Fatalf("seed %s: %v", p.title, err)
		}
	}

	doc := parseLibraryDoc(t, env.get(t, "/?format=markdown").Body.String())
	for _, want := range []struct{ status, count string }{
		{"", "2"}, {"draft", "1"}, {"published", "1"}, {"archived", "0"},
	} {
		sel := `.status-seg a[data-status="` + want.status + `"] .seg-count`
		if got := docText(doc, sel); got != want.count {
			t.Errorf("status facet %q count = %q, want %q", want.status, got, want.count)
		}
	}
	for _, want := range []struct {
		format  string
		count   string
		checked bool
	}{
		{"markdown", "2", true}, {"pdf", "1", false}, {"", "3", false},
	} {
		opt := doc.Find(`#type-menu [data-format="` + want.format + `"]`).First()
		if opt.Length() == 0 {
			t.Fatalf("missing type option %q", want.format)
		}
		if got := strings.TrimSpace(opt.Find(".menu-count").Text()); got != want.count {
			t.Errorf("type facet %q count = %q, want %q", want.format, got, want.count)
		}
		wantChecked := "false"
		if want.checked {
			wantChecked = "true"
		}
		if got := opt.AttrOr("aria-checked", ""); got != wantChecked {
			t.Errorf("type facet %q checked = %q, want %q", want.format, got, wantChecked)
		}
	}
	if doc.Find(`#list .row[href*="/page/pdf-pub"]`).Length() != 0 {
		t.Errorf("format=markdown leaked the PDF row")
	}
}

// TestPagesAPIFormatAndSort pins the JSON contract the client relies on: the
// same filter and total ordering as first paint, with full created/updated
// timestamps so browser-side sorting can match the server.
func TestPagesAPIFormatAndSort(t *testing.T) {
	env := newTestEnv(t)
	wsID := env.workspaceID(t)
	for _, p := range []struct{ title, format string }{
		{"Zebra Notes", "markdown"},
		{"apple Notes", "markdown"},
		{"Mango Report", "pdf"},
	} {
		if _, err := env.store.CreatePage(wsID, p.title, "", "", "", p.format, "", "body", nil); err != nil {
			t.Fatalf("seed %s: %v", p.title, err)
		}
	}

	rec := env.get(t, "/api/pages?format=markdown&sort=title&dir=desc")
	if rec.Code != 200 {
		t.Fatalf("GET /api/pages filtered = %d", rec.Code)
	}
	var rows []render.PageRow
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode rows: %v", err)
	}
	if len(rows) != 2 || rows[0].Slug != "zebra-notes" || rows[1].Slug != "apple-notes" {
		t.Fatalf("filtered/sorted rows = %+v, want zebra-notes then apple-notes", rows)
	}
	if rows[0].Created == "" || rows[0].Updated == "" || len(rows[0].Updated) <= 10 {
		t.Errorf("row timestamps should be full values for client sort, got created=%q updated=%q", rows[0].Created, rows[0].Updated)
	}

	// Unknown format/sort/dir are safe defaults, not errors.
	var all []render.PageRow
	rec = env.get(t, "/api/pages?format=zip&sort=bogus&dir=sideways")
	if rec.Code != 200 {
		t.Fatalf("GET /api/pages invalid params = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode all rows: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("invalid format should be ignored, got %d rows want 3", len(all))
	}
}

// TestLibraryControlMarkupAndState checks the controls are present in the
// server-rendered shell even before the client boots, with the canonical
// default sort/direction and all file-type options.
func TestLibraryControlMarkupAndState(t *testing.T) {
	env := newTestEnv(t)
	doc := parseLibraryDoc(t, env.get(t, "/").Body.String())

	sortBtn := doc.Find("#sort-btn").First()
	if sortBtn.Length() == 0 {
		t.Fatal("missing sort control")
	}
	if sortBtn.AttrOr("aria-haspopup", "") != "menu" || sortBtn.AttrOr("aria-expanded", "") != "false" {
		t.Errorf("sort button does not expose a closed menu")
	}
	if doc.Find(`#sort-menu[role="menu"]`).Length() == 0 {
		t.Errorf("missing sort menu")
	}
	if !docChecked(doc, `#sort-menu [data-sort="updated"]`) || !docChecked(doc, `#sort-menu [data-sort-dir="desc"]`) {
		t.Errorf("default sort state is not updated descending")
	}
	if got := sortBtn.AttrOr("aria-label", ""); got != "Sort pages: Updated descending" {
		t.Errorf("default sort accessible name = %q", got)
	}
	if opts := doc.Find("#sort-menu [data-sort]").Length(); opts != 4 {
		t.Errorf("sort menu has %d options, want 4", opts)
	}
	if text := docText(doc, "#sort-menu"); !strings.Contains(text, "Ascending") || !strings.Contains(text, "Descending") {
		t.Errorf("sort menu missing direction options")
	}
	if doc.Find("#sort-icon").Length() == 0 {
		t.Errorf("missing sort direction icon")
	}

	if doc.Find("#type-btn").Length() == 0 {
		t.Fatal("missing file-type control")
	}
	if !docChecked(doc, `#type-menu [data-format=""]`) {
		t.Errorf("default type filter is not All types")
	}
	for _, f := range []string{"html", "markdown", "pdf", "text", "svg", "image", "excalidraw"} {
		if doc.Find(`#type-menu [data-format="`+f+`"]`).Length() == 0 {
			t.Errorf("type menu missing option %q", f)
		}
	}
}
