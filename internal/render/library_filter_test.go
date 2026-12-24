package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func libraryFilterFixture() LibraryData {
	return LibraryData{
		Workspaces: []LibrarySection{{Name: "ws", Count: 1}},
		Tags:       []LibrarySection{{Name: "t", Count: 1}},
		Filter: LibraryFilter{
			Format: "markdown",
			Q:      "q?",
			Sort:   "created",
			Dir:    "asc",
		},
		Pages: []PageRow{{
			Slug:         "alpha",
			Title:        "Alpha",
			Desc:         "desc",
			Workspace:    "ws",
			Format:       "markdown",
			Status:       "published",
			Tags:         []string{"t"},
			Created:      "2026-01-02 03:04:05.000",
			Updated:      "2026-02-03 04:05:06.000",
			FeedbackOpen: 2,
		}},
		Total:        1,
		AllCount:     1,
		StatusCounts: map[string]int{"": 1, "draft": 0, "published": 1, "archived": 0},
		FormatCounts: map[string]int{"": 1, "markdown": 1, "pdf": 0},
		HrefQuery:    "?format=markdown&q=q%3F&sort=created&dir=asc",
	}
}

func libDoc(t *testing.T, data LibraryData) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(Library(data)))
	if err != nil {
		t.Fatalf("parse library HTML: %v", err)
	}
	return doc
}

func selText(doc *goquery.Document, selector string) string {
	return strings.TrimSpace(doc.Find(selector).First().Text())
}

func selChecked(doc *goquery.Document, selector string) bool {
	return doc.Find(selector).First().AttrOr("aria-checked", "") == "true"
}

func TestLibraryControlsReflectFilterSortState(t *testing.T) {
	doc := libDoc(t, libraryFilterFixture())

	if got := selText(doc, "#sort-label"); got != "Created" {
		t.Errorf("sort label = %q, want Created", got)
	}
	if got := doc.Find("#sort-btn").AttrOr("aria-label", ""); got != "Sort pages: Created ascending" {
		t.Errorf("sort button accessible name = %q, want Created ascending", got)
	}
	if !selChecked(doc, `#sort-menu [data-sort="created"]`) {
		t.Errorf("active sort key is not marked checked")
	}
	for _, key := range []string{"updated", "title", "feedback"} {
		if selChecked(doc, `#sort-menu [data-sort="`+key+`"]`) {
			t.Errorf("inactive sort key %q marked checked", key)
		}
	}
	if !selChecked(doc, `#sort-menu [data-sort-dir="asc"]`) {
		t.Errorf("active sort direction is not marked checked")
	}

	if got := selText(doc, "#type-label"); got != "Markdown" {
		t.Errorf("type label = %q, want Markdown", got)
	}
	if got := doc.Find("#type-btn").AttrOr("aria-label", ""); got != "Filter by file type: Markdown (filter active)" {
		t.Errorf("type button accessible name = %q", got)
	}
	if _, hidden := doc.Find("#type-dot").Attr("hidden"); hidden {
		t.Errorf("active format should show the accent dot")
	}
	typeOpt := doc.Find(`#type-menu [data-format="markdown"]`).First()
	if typeOpt.Length() == 0 {
		t.Fatalf("missing markdown type option")
	}
	if typeOpt.AttrOr("aria-checked", "") != "true" {
		t.Errorf("markdown type option is not marked checked")
	}
	if got := strings.TrimSpace(typeOpt.Find(".menu-count").Text()); got != "1" {
		t.Errorf("markdown option count = %q, want 1", got)
	}
	if !strings.Contains(typeOpt.Text(), "Markdown") {
		t.Errorf("markdown option label = %q", typeOpt.Text())
	}
}

func TestLibraryRowsShowSortDateAndTitles(t *testing.T) {
	// Created sort shows the created date; the tooltip always names both.
	doc := libDoc(t, libraryFilterFixture())
	row := doc.Find("#list .row").First()
	if row.Length() == 0 {
		t.Fatal("library rendered no rows")
	}
	if got := strings.TrimSpace(row.Find(".updated").Text()); got != "2026-01-02" {
		t.Errorf("row date under created sort = %q, want 2026-01-02", got)
	}
	if title := row.Find(".updated").AttrOr("title", ""); !strings.Contains(title, "Created 2026-01-02") || !strings.Contains(title, "Updated 2026-02-03") {
		t.Errorf("date tooltip = %q, want both dates", title)
	}
	if got := row.AttrOr("href", ""); got != "/page/alpha?format=markdown&q=q%3F&sort=created&dir=asc" {
		t.Errorf("row href = %q, want filter state preserved", got)
	}

	// Default sort shows the updated date, descending control state, and a
	// different direction icon from ascending.
	d := libraryFilterFixture()
	d.Filter = LibraryFilter{Sort: "updated", Dir: "desc"}
	d.HrefQuery = ""
	doc = libDoc(t, d)
	if got := selText(doc, "#sort-label"); got != "Updated" {
		t.Errorf("default sort label = %q, want Updated", got)
	}
	if !selChecked(doc, `#sort-menu [data-sort="updated"]`) || !selChecked(doc, `#sort-menu [data-sort-dir="desc"]`) {
		t.Errorf("default sort state is not marked checked")
	}
	row = doc.Find("#list .row").First()
	if got := strings.TrimSpace(row.Find(".updated").Text()); got != "2026-02-03" {
		t.Errorf("row date under default sort = %q, want 2026-02-03", got)
	}
	if got := row.AttrOr("href", ""); got != "/page/alpha" {
		t.Errorf("row href = %q, want /page/alpha", got)
	}
	descIcon, _ := doc.Find("#sort-icon").Html()
	ascIcon, _ := libDoc(t, libraryFilterFixture()).Find("#sort-icon").Html()
	if ascIcon == "" || descIcon == "" || ascIcon == descIcon {
		t.Errorf("sort direction icon should differ between ascending and descending")
	}
}

func TestLibrarySidebarAndStatusLinksPreserveToolsState(t *testing.T) {
	doc := libDoc(t, libraryFilterFixture())
	wantHrefs := map[string]string{
		`.status-seg a[data-status=""]`:          `/?format=markdown&q=q%3F&sort=created&dir=asc`,
		`.status-seg a[data-status="published"]`: `/?status=published&format=markdown&q=q%3F&sort=created&dir=asc`,
		`.nav a[data-ws="ws"]`:                   `/?workspace=ws&format=markdown&q=q%3F&sort=created&dir=asc`,
		`.nav a[data-tag="t"]`:                   `/?tag=t&format=markdown&q=q%3F&sort=created&dir=asc`,
	}
	for sel, want := range wantHrefs {
		if got := doc.Find(sel).First().AttrOr("href", ""); got != want {
			t.Errorf("%s href = %q, want %q", sel, got, want)
		}
	}
}

// libraryMeta is the client-facing metadata the page hands to its script.
type libraryMeta struct {
	SortLabels   map[string]string `json:"sortLabels"`
	SortNatural  map[string]string `json:"sortNatural"`
	FormatLabels map[string]string `json:"formatLabels"`
	DefaultSort  string            `json:"defaultSort"`
	DefaultDir   string            `json:"defaultDir"`
}

func libraryMetadata(t *testing.T, html string) libraryMeta {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatalf("parse library HTML: %v", err)
	}
	var meta libraryMeta
	found := false
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		raw, ok := strings.CutPrefix(strings.TrimSpace(s.Text()), "window.__harbor=")
		if !ok {
			return true
		}
		if err := json.Unmarshal([]byte(strings.TrimSuffix(raw, ";")), &meta); err != nil {
			t.Fatalf("decode library metadata: %v", err)
		}
		found = true
		return false
	})
	if !found {
		t.Fatal("library page carries no client metadata")
	}
	return meta
}

func TestLibraryMetadataProvidesClientVocabulary(t *testing.T) {
	meta := libraryMetadata(t, Library(libraryFilterFixture()))
	wantLabels := map[string]string{
		"updated": "Updated", "created": "Created", "title": "Title", "feedback": "Open comments",
	}
	wantNatural := map[string]string{
		"updated": "desc", "created": "desc", "title": "asc", "feedback": "desc",
	}
	if len(meta.SortLabels) != len(wantLabels) {
		t.Errorf("sort labels = %v, want keys %v", meta.SortLabels, wantLabels)
	}
	for key, want := range wantLabels {
		if meta.SortLabels[key] != want {
			t.Errorf("sort label %q = %q, want %q", key, meta.SortLabels[key], want)
		}
	}
	if len(meta.SortNatural) != len(wantNatural) {
		t.Errorf("natural directions = %v, want keys %v", meta.SortNatural, wantNatural)
	}
	for key, want := range wantNatural {
		if meta.SortNatural[key] != want {
			t.Errorf("natural direction %q = %q, want %q", key, meta.SortNatural[key], want)
		}
	}
	if meta.DefaultSort != "updated" || meta.DefaultDir != "desc" {
		t.Errorf("default sort = %q %q, want updated desc", meta.DefaultSort, meta.DefaultDir)
	}
	for format, want := range map[string]string{"": "All types", "markdown": "Markdown", "pdf": "PDF", "excalidraw": "Excalidraw"} {
		if got := meta.FormatLabels[format]; got != want {
			t.Errorf("format label %q = %q, want %q", format, got, want)
		}
	}
}

func TestLibraryEscapesPageContentInMarkup(t *testing.T) {
	title := `</script><img src=x onerror=alert(1)>`
	d := libraryFilterFixture()
	d.Pages = []PageRow{{
		Slug: "alpha", Title: title, Workspace: "ws", Format: "markdown", Status: "published",
		Created: "2026-01-02 03:04:05.000", Updated: "2026-02-03 04:05:06.000",
	}}
	doc := libDoc(t, d)
	if doc.Find("#list img").Length() != 0 {
		t.Errorf("page title injected markup into the library")
	}
	if got := selText(doc, "#list .row .name"); got != title {
		t.Errorf("row title text = %q, want %q", got, title)
	}
}

// TestLibraryQueryStringMatchesBrowserEncoding pins the shared URL contract:
// server-rendered hrefs must encode a query exactly as URLSearchParams does
// when the client rewrites the URL, including the two characters where Go's
// QueryEscape and the browser's form encoding disagree (~ and *).
func TestLibraryQueryStringMatchesBrowserEncoding(t *testing.T) {
	got := LibraryQueryString(LibraryFilter{Q: "a~b*c d?"})
	want := "?q=a%7Eb*c+d%3F"
	if got != want {
		t.Errorf("LibraryQueryString(q) = %q, want %q", got, want)
	}
}
