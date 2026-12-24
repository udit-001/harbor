package render

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/extract"
)

// LibraryData drives the Harbor Library home — the "decide" surface. Workspaces
// and Tags populate the sidebar; Pages is the current filtered list; Filter
// reflects the active query params so links can round-trip. StatusCounts,
// FormatCounts, and the sidebar sections are scoped facets: each ignores its
// own dimension and respects the rest of the active filter.
type LibraryData struct {
	Workspaces   []LibrarySection
	Tags         []LibrarySection
	Filter       LibraryFilter
	Pages        []PageRow
	Total        int
	AllCount     int
	StatusCounts map[string]int
	FormatCounts map[string]int
	// HrefQuery is the "?status=…&workspace=…&tag=…&format=…&q=…&sort=…&dir=…"
	// suffix appended to page row links so the page view's prev/next stays in
	// the same ordered set.
	HrefQuery string
}

// LibrarySection is one sidebar entry with its page count.
type LibrarySection struct {
	Name  string
	Count int
}

// LibraryFilter is the active narrowing and ordering. Q is the live search
// box; the rest are sidebar/segment/menu selections (all rendered as
// query-param links/controls).
type LibraryFilter struct {
	Status    string // "" | draft | published | archived
	Workspace string // "" = all
	Tag       string // "" = all
	Format    string // "" = all; extract.Artifact* format
	Q         string
	Sort      string // updated | created | title | feedback
	Dir       string // asc | desc
}

// PageRow is one row in the library list. JSON tags drive the client-side
// filter API (/api/pages); the HTML renderer uses the struct directly. Dates
// are full timestamps so the client can sort by either; the views shorten them
// for display.
type PageRow struct {
	Slug         string   `json:"slug"`
	Title        string   `json:"title"`
	Desc         string   `json:"desc"`
	Workspace    string   `json:"workspace"`
	Format       string   `json:"format"`
	Status       string   `json:"status"`
	Tags         []string `json:"tags"`
	Created      string   `json:"created"`
	Updated      string   `json:"updated"`
	FeedbackOpen int      `json:"feedbackOpen"`
}

func e(tagName string) string { return esc(tagName) }

// jsJSON renders a Go value as an inline script JSON literal. Encoding/json
// escapes quotes and newlines; < is escaped so a value containing "</script>"
// cannot break out of the script tag.
func jsJSON(v any) string {
	b, _ := json.Marshal(v)
	return strings.ReplaceAll(string(b), "<", "\\u003c")
}

// Library renders the full Harbor library page (its own shell: topbar + sidebar
// of workspaces/tags + status segment + hairline list). Self-contained — inline
// CSS + JS — so it does not depend on the Harbor lesson shell.
func Library(data LibraryData) string {
	data.Filter.Sort, data.Filter.Dir = db.NormalizePageSort(data.Filter.Sort, data.Filter.Dir)
	var b strings.Builder
	b.WriteString(libraryHead(data))
	b.WriteString(libraryShell(data))
	b.WriteString(libraryScript(data))
	return b.String()
}

func libraryHead(data LibraryData) string {
	title := "harbor — Library"
	return `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + esc(title) + `</title>` + appInstallHead +
		`<script>(function(){try{var t=localStorage.getItem('harbor_theme');if(!t||t==='system'){t=window.matchMedia('(prefers-color-scheme:dark)').matches?'dark':'light'}document.documentElement.dataset.theme=t}catch(e){document.documentElement.dataset.theme='light'}})();</script>` +
		libraryCSS() + `</head><body>`
}

func libraryShell(data LibraryData) string {
	var b strings.Builder
	b.WriteString(`<div class="app">`)
	b.WriteString(librarySidebar(data))
	b.WriteString(`<main class="main">`)
	b.WriteString(libraryTopbar(data))
	b.WriteString(libraryContent(data))
	b.WriteString(`</main></div>`)
	return b.String()
}

func librarySidebar(data LibraryData) string {
	var b strings.Builder
	b.WriteString(`<aside class="side"><div class="brand">` + logo() + ` harbor</div><nav class="nav">`)

	// All pages
	allActive := data.Filter.Workspace == "" && data.Filter.Tag == ""
	addLink := func(href, label string, count int, active bool, icon string, data string) {
		cls := "link"
		if active {
			cls += " active"
		}
		fmt.Fprintf(&b, `<a class="%s" href="%s" %s><span class="ic">%s</span>%s<span class="cnt">%d</span></a>`,
			cls, esc(href), data, icon, esc(label), count)
	}

	f := data.Filter
	allHref := libraryHref(f, f.Status, "", "")
	addLink(allHref, "All pages", data.AllCount, allActive, iconList(), `data-all="1"`)

	if len(data.Workspaces) > 0 {
		b.WriteString(`<div class="secwrap"><div class="sec" data-sec="ws" role="button" tabindex="0" aria-expanded="true">Workspaces` + chevron() + `</div><div class="secitems"><div>`)
		for _, w := range data.Workspaces {
			active := f.Workspace == w.Name
			addLink(libraryHref(f, f.Status, w.Name, ""), w.Name, w.Count, active, iconFolder(), `data-ws="`+e(w.Name)+`"`)
		}
		b.WriteString(`</div></div></div>`)
	}
	if len(data.Tags) > 0 {
		b.WriteString(`<div class="secwrap"><div class="sec" data-sec="tags" role="button" tabindex="0" aria-expanded="true">Tags` + chevron() + `</div><div class="secitems"><div>`)
		for _, t := range data.Tags {
			active := f.Tag == t.Name
			addLink(libraryHref(f, f.Status, "", t.Name), t.Name, t.Count, active, iconTag(), `data-tag="`+e(t.Name)+`"`)
		}
		b.WriteString(`</div></div></div>`)
	}

	b.WriteString(`</nav></aside>`)
	return b.String()
}

func libraryTopbar(data LibraryData) string {
	searchVal := ""
	if data.Filter.Q != "" {
		searchVal = ` value="` + e(data.Filter.Q) + `"`
	}
	sortKey, sortDir := data.Filter.Sort, data.Filter.Dir
	// Home is the root of the shell, so it carries no breadcrumb — the page
	// title ("All pages") is the single location label and lives here in the
	// topbar (with the count beside it), not duplicated in the body. The status
	// filter is a pill switch next to the title, then Sort/Type controls; the
	// search box rides right.
	return `<div class="topbar"><h1 class="title">All pages<span class="count">` + fmt.Sprintf("%d", data.Total) + ` pages</span></h1>` +
		libraryStatusSeg(data.Filter.Status, data.StatusCounts, data.Filter) +
		libraryTools(data, sortKey, sortDir) +
		`<div class="search"><input id="q" type="search" placeholder="Search pages…" aria-label="Search pages" aria-keyshortcuts="/"` + searchVal + `><kbd aria-hidden="true" title="Press / to focus search">/</kbd></div><button id="theme-toggle" type="button" class="theme-toggle" title="Toggle theme" aria-label="Toggle theme">
<svg class="moon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>
<svg class="sun" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="5"/><path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42"/></svg>
</button></div>`
}

func libraryContent(data LibraryData) string {
	var b strings.Builder
	b.WriteString(`<div class="body">`)
	b.WriteString(`<div id="list" class="list">`)
	if data.Total == 0 {
		b.WriteString(libraryEmpty())
	} else {
		b.WriteString(libraryRows(data.Pages, data.HrefQuery, data.Filter.Sort))
	}
	b.WriteString(`</div></div>`)
	return b.String()
}

type libraryOption struct {
	Value string
	Label string
}

var libraryFormatLabels = map[string]string{
	"":                         "All types",
	extract.ArtifactHTML:       "HTML",
	extract.ArtifactMarkdown:   "Markdown",
	extract.ArtifactPDF:        "PDF",
	extract.ArtifactText:       "Text",
	extract.ArtifactSVG:        "SVG",
	extract.ArtifactImage:      "Image",
	extract.ArtifactExcalidraw: "Excalidraw",
}

// queryEscape matches the browser's URLSearchParams serializer byte for byte.
// Go's QueryEscape leaves ~ and escapes *, while the form encoding leaves * and
// escapes ~; without this, server hrefs and client hrefs would differ for a
// query containing either character.
func queryEscape(v string) string {
	s := url.QueryEscape(v)
	s = strings.ReplaceAll(s, "~", "%7E")
	return strings.ReplaceAll(s, "%2A", "*")
}

// LibraryQueryString builds the canonical "?…" query suffix for a library
// filter: active-only params in a fixed order, sort/dir omitted only at the
// default. The server's link builder, page-view prev/next, and the browser's
// hrefFor() all produce this shape, so a URL means the same on both sides.
func LibraryQueryString(f LibraryFilter) string {
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+queryEscape(v))
		}
	}
	add("status", f.Status)
	add("workspace", f.Workspace)
	add("tag", f.Tag)
	add("format", f.Format)
	add("q", f.Q)
	sort, dir := db.NormalizePageSort(f.Sort, f.Dir)
	if sort != db.PageSortUpdated || dir != db.PageSortDesc {
		add("sort", sort)
		add("dir", dir)
	}
	if len(parts) == 0 {
		return ""
	}
	return "?" + strings.Join(parts, "&")
}

// libraryHref builds a / link carrying every active filter except the
// sidebar/status dimension being replaced.
func libraryHref(f LibraryFilter, status, workspace, tag string) string {
	g := f
	g.Status, g.Workspace, g.Tag = status, workspace, tag
	return "/" + LibraryQueryString(g)
}

func libraryStatusSeg(active string, counts map[string]int, f LibraryFilter) string {
	items := []struct {
		val   string
		label string
	}{
		{"", "All"}, {draft, "Draft"}, {pub, "Published"}, {arch, "Archived"},
	}
	var b strings.Builder
	b.WriteString(`<div class="status-seg"><span class="seg-thumb" aria-hidden="true"></span>`)
	for _, it := range items {
		cls := ""
		if active == it.val {
			cls = " class=\"active\""
		}
		n := counts[it.val]
		fmt.Fprintf(&b, `<a%s href="%s" data-status="%s">%s<span class="seg-count">%d</span></a>`,
			cls, esc(libraryHref(f, it.val, f.Workspace, f.Tag)), it.val, it.label, n)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func libraryTools(data LibraryData, sortKey, sortDir string) string {
	sortName := db.PageSortOptions[0].Label
	for _, o := range db.PageSortOptions {
		if o.Key == sortKey {
			sortName = o.Label
			break
		}
	}
	dirWord := "descending"
	if sortDir == "asc" {
		dirWord = "ascending"
	}
	typeLabel := libraryFormatLabels[data.Filter.Format]
	typeActive := data.Filter.Format != ""
	typeAria := "Filter by file type: " + typeLabel
	if typeActive {
		typeAria += " (filter active)"
	}

	var sortItems strings.Builder
	for _, o := range db.PageSortOptions {
		checked := "false"
		if o.Key == sortKey {
			checked = "true"
		}
		fmt.Fprintf(&sortItems, `<button type="button" class="menu-item" role="menuitemradio" data-sort="%s" aria-checked="%s">%s</button>`,
			o.Key, checked, esc(o.Label))
	}
	var dirItems strings.Builder
	for _, o := range []libraryOption{{db.PageSortAsc, "Ascending ↑"}, {db.PageSortDesc, "Descending ↓"}} {
		checked := "false"
		if o.Value == sortDir {
			checked = "true"
		}
		fmt.Fprintf(&dirItems, `<button type="button" class="menu-item" role="menuitemradio" data-sort-dir="%s" aria-checked="%s">%s</button>`,
			o.Value, checked, esc(o.Label))
	}

	var typeItems strings.Builder
	typeItem := func(format, label string) {
		checked := "false"
		if format == data.Filter.Format {
			checked = "true"
		}
		fmt.Fprintf(&typeItems, `<button type="button" class="menu-item" role="menuitemradio" data-format="%s" aria-checked="%s">%s<span class="menu-count">%d</span></button>`,
			esc(format), checked, esc(label), data.FormatCounts[format])
	}
	typeItem("", libraryFormatLabels[""])
	for _, f := range extract.AllArtifactFormats {
		typeItem(f, libraryFormatLabels[f])
	}

	dotHidden := ""
	if !typeActive {
		dotHidden = " hidden"
	}
	return `<div class="tools" role="group" aria-label="List controls">
<div class="menu-wrap">
<button type="button" class="tool-btn" id="sort-btn" aria-haspopup="menu" aria-expanded="false" aria-label="Sort pages: ` + esc(sortName+" "+dirWord) + `" title="Sort pages — ` + esc(sortName+" "+dirWord) + `">
` + sortToolIcon(sortDir == "asc") + `
<span class="tool-val" id="sort-label">` + esc(sortName) + `</span>
` + toolChevron() + `
</button>
<div class="menu-panel" id="sort-menu" role="menu" aria-label="Sort pages" hidden>
<div class="menu-sec">Sort by</div>` + sortItems.String() + `
<div class="menu-sep" role="separator"></div>
<div class="menu-sec">Direction</div>` + dirItems.String() + `
</div>
</div>
<div class="menu-wrap">
<button type="button" class="tool-btn" id="type-btn" aria-haspopup="menu" aria-expanded="false" aria-label="` + esc(typeAria) + `" title="Filter by file type — ` + esc(typeLabel) + `">
` + funnelToolIcon() + `
<span class="tool-val" id="type-label">` + esc(typeLabel) + `</span>
<span class="tool-dot" id="type-dot" aria-hidden="true"` + dotHidden + `></span>
` + toolChevron() + `
</button>
<div class="menu-panel" id="type-menu" role="menu" aria-label="Filter by file type" hidden>
<div class="menu-sec">File type</div>` + typeItems.String() + `
</div>
</div>
</div>`
}

func toolChevron() string {
	return `<svg class="tool-chev" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>`
}

func sortToolIcon(asc bool) string {
	paths := `<path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="m21 8-4-4-4 4"/><path d="M17 4v16"/>`
	if asc {
		paths = `<path d="m21 16-4 4-4-4"/><path d="M17 20V4"/><path d="m3 8 4-4 4 4"/><path d="M7 4v16"/>`
	}
	return `<svg id="sort-icon" class="tool-ic" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + paths + `</svg>`
}

func funnelToolIcon() string {
	return `<svg class="tool-ic" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 20a1 1 0 0 0 .553.895l2 1A1 1 0 0 0 14 21v-7a2 2 0 0 1 .517-1.341L21.74 4.67A1 1 0 0 0 21 3H3a1 1 0 0 0-.742 1.67l7.225 7.989A2 2 0 0 1 10 14z"/></svg>`
}

const (
	draft = "draft"
	pub   = "published"
	arch  = "archived"
)

func libraryRows(rows []PageRow, hrefQuery, sortKey string) string {
	var b strings.Builder
	if len(rows) == 0 {
		return libraryEmpty()
	}
	for _, r := range rows {
		date := shortDate(r.Updated)
		if sortKey == db.PageSortCreated {
			date = shortDate(r.Created)
		}
		dateTitle := "Created " + shortDate(r.Created) + " · Updated " + shortDate(r.Updated)
		b.WriteString(`<a class="row" href="/page/` + e(r.Slug) + hrefQuery + `">`)
		b.WriteString(`<div class="grow">`)
		b.WriteString(`<div class="t"><span class="name">` + esc(r.Title) + `</span>`)
		if r.FeedbackOpen > 0 {
			fmt.Fprintf(&b, `<span class="fb"><i></i>%d open</span>`, r.FeedbackOpen)
		}
		b.WriteString(`</div>`)
		if r.Desc != "" {
			b.WriteString(`<div class="desc">` + esc(r.Desc) + `</div>`)
		}
		b.WriteString(`<div class="meta">`)
		b.WriteString(`<span class="tag">` + e(r.Workspace) + `</span>`)
		for _, t := range r.Tags {
			b.WriteString(`<span class="tag">` + e(t) + `</span>`)
		}
		b.WriteString(`</div></div>`)
		b.WriteString(`<div class="right"><span class="updated" title="` + esc(dateTitle) + `">` + esc(date) + `</span><span class="badge fmt">` + esc(r.Format) + `</span><span class="badge ` + statusClass(r.Status) + `">` + esc(r.Status) + `</span></div>`)
		b.WriteString(`</a>`)
	}
	return b.String()
}

// chevron is the collapsible-section affordance; CSS rotates it closed/open.
func chevron() string {
	return `<svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M6 9l6 6 6-6"/></svg>`
}

func statusClass(s string) string {
	switch s {
	case pub:
		return "pub"
	case arch:
		return "arch"
	default:
		return "draft"
	}
}

// emptyLibraryCopy is the single source of truth for the empty-library state —
// the server-rendered first paint and the client-side filter swap must never
// drift apart (they did: the copy still said "HTML pages" after artifacts
// shipped). Rendered as HTML; the JS side embeds it verbatim via %s.
const emptyLibraryCopy = `Harbor gathers the artifacts your agent builds — dashboards, reports,
diagrams, drawings. When the agent makes something worth keeping, it lands here
automatically for you to browse and review — nothing for you to do.`

func libraryEmpty() string {
	return `<div class="empty"><h2>No pages yet</h2>
<p>` + emptyLibraryCopy + `</p></div>`
}

func libraryScript(data LibraryData) string {
	// The list is filtered and sorted in the browser; text search is the
	// exception. Search belongs to the server: the index is FTS5 over page
	// text, so a query can reach a word that appears only in a page's body, and
	// one search box through one engine is the only way first paint and this
	// script can agree. Everything else (status, sidebar, file type, sort)
	// narrows or reorders the rows already in hand, so it stays instant.
	// Filters and sort stay in the URL via history.pushState, so back/forward
	// and deep links keep working; sort is remembered when no URL sort is given.
	sortLabels := map[string]string{}
	sortNatural := map[string]string{}
	for _, o := range db.PageSortOptions {
		sortLabels[o.Key] = o.Label
		sortNatural[o.Key] = o.Dir
	}
	meta := map[string]any{
		"live":         map[string]string{"topic": "home", "mode": "library"},
		"emptyCopy":    emptyLibraryCopy,
		"sortLabels":   sortLabels,
		"sortNatural":  sortNatural,
		"formatLabels": libraryFormatLabels,
		"defaultSort":  db.PageSortUpdated,
		"defaultDir":   db.PageSortDesc,
	}

	return `<script>window.__harbor=` + jsJSON(meta) + `;</script>` + `<script>
(function(){
  var input=document.getElementById('q');
  var listEl=document.getElementById('list');
  var countEl=document.querySelector('.topbar .title .count');
  var ready=false;
  var ALL=[];
  // SEARCH holds the rows the server returned for SEARCH.q. A response that a
  // newer keystroke overtook is dropped, so the list cannot settle on an older
  // query's rows.
  var SEARCH={q:'',rows:[],err:false};
  var seq=0;

  var H=window.__harbor;
  var SORT_LABELS=H.sortLabels;
  var SORT_NATURAL=H.sortNatural;
  var FORMAT_LABELS=H.formatLabels;
  var DEFAULT_SORT=H.defaultSort;
  var DEFAULT_DIR=H.defaultDir;
  function params(){ return new URLSearchParams(location.search); }
  function naturalDir(k){ return SORT_NATURAL[k]||DEFAULT_DIR; }
  function normSort(key,dir){
    if(!SORT_LABELS[key]) key=DEFAULT_SORT;
    if(dir!=='asc'&&dir!=='desc') dir=naturalDir(key);
    return {sort:key,dir:dir};
  }
  function savedSort(){
    try{
      var raw=localStorage.getItem('harbor_sort');
      if(!raw) return null;
      var parts=String(raw).split(':');
      return normSort(parts[0],parts[1]);
    }catch(_){ return null; }
  }
  function sortFromParams(p){
    return (p.get('sort')||p.get('dir'))
      ? normSort(p.get('sort')||'',p.get('dir')||'')
      : (savedSort()||{sort:DEFAULT_SORT,dir:DEFAULT_DIR});
  }
  function formatFromParams(p){
    var f=p.get('format')||'';
    return Object.prototype.hasOwnProperty.call(FORMAT_LABELS,f)?f:'';
  }
  function stateFromParams(p){
    var s=sortFromParams(p);
    return { q:p.get('q')||'', status:p.get('status')||'', workspace:p.get('workspace')||'', tag:p.get('tag')||'', format:formatFromParams(p), sort:s.sort, dir:s.dir };
  }
  var state=stateFromParams(params());

  function esc(s){ return String(s==null?'':s).replace(/[&<>"']/g,function(c){return{'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c];}); }
  function statusClass(s){ s=s||'draft'; if(s==='published')return 'pub'; if(s==='archived')return 'arch'; return 'draft'; }
  function shortDate(ts){ return String(ts||'').slice(0,10); }
  function rowFormat(r){ return r.format||'html'; }
  function hrefFor(status, workspace, tag){
    var p=new URLSearchParams();
    if(status)p.set('status',status);
    if(workspace)p.set('workspace',workspace);
    if(tag)p.set('tag',tag);
    if(state.format)p.set('format',state.format);
    if(state.q)p.set('q',state.q);
    if(state.sort!==DEFAULT_SORT||state.dir!==DEFAULT_DIR){ p.set('sort',state.sort); p.set('dir',state.dir); }
    var s=p.toString();
    return '/'+(s?'?'+s:'');
  }
  function qs(){ var u=hrefFor(state.status,state.workspace,state.tag); var i=u.indexOf('?'); return i>=0?u.slice(i+1):''; }
  function push(){ history.pushState({}, '', hrefFor(state.status,state.workspace,state.tag)); }
  function replaceURL(){ history.replaceState({}, '', hrefFor(state.status,state.workspace,state.tag)); }
  function saveSort(){ try{ localStorage.setItem('harbor_sort',state.sort+':'+state.dir); }catch(_){} }

  // SQLite's NOCASE collation folds ASCII A-Z only; match it exactly so first
  // paint and client sorting agree even on accented titles. Comparisons walk
  // code points (UTF-8 byte order) rather than UTF-16 units.
  function asciiLower(s){ return String(s==null?'':s).replace(/[A-Z]/g,function(c){return String.fromCharCode(c.charCodeAt(0)+32);}); }
  function cmpStr(a,b){
    a=String(a==null?'':a); b=String(b==null?'':b);
    for(var i=0,j=0;i<a.length&&j<b.length;){
      var ca=a.codePointAt(i), cb=b.codePointAt(j);
      if(ca!==cb) return ca<cb?-1:1;
      i+=ca>0xFFFF?2:1; j+=cb>0xFFFF?2:1;
    }
    return i<a.length?1:(j<b.length?-1:0);
  }
  function cmpRows(a,b){
    var c=0;
    if(state.sort==='title') c=cmpStr(asciiLower(a.title),asciiLower(b.title));
    else if(state.sort==='created') c=cmpStr(a.created,b.created);
    else if(state.sort==='feedback') c=(a.feedbackOpen||0)-(b.feedbackOpen||0);
    else c=cmpStr(a.updated,b.updated);
    if(c) return state.dir==='asc'?c:-c;
    if(state.sort==='feedback'){
      var u=cmpStr(a.updated,b.updated);
      if(u) return -u;
    }
    return cmpStr(a.slug,b.slug);
  }

  function baseRows(){ return state.q.trim()?SEARCH.rows:ALL; }
  // Facet counts: each dimension ignores its own active value and respects the
  // other active filters, so each count is the number of pages choosing that
  // option would yield. baseRows() already carries the server's search match.
  function matches(r, skip){
    skip=skip||{};
    if(!skip.status && state.status && r.status!==state.status) return false;
    if(!skip.workspace && state.workspace && r.workspace!==state.workspace) return false;
    if(!skip.tag && state.tag && (!r.tags||r.tags.indexOf(state.tag)===-1)) return false;
    if(!skip.format && state.format && rowFormat(r)!==state.format) return false;
    return true;
  }
  function statusCounts(){
    var out={'':0,draft:0,published:0,archived:0};
    var rows=baseRows();
    for(var i=0;i<rows.length;i++){
      var r=rows[i];
      if(!matches(r,{status:true})) continue;
      out['']++;
      if(Object.prototype.hasOwnProperty.call(out,r.status)) out[r.status]++;
    }
    return out;
  }
  function formatCounts(){
    var out={'':0};
    for(var k in FORMAT_LABELS) if(k) out[k]=0;
    var rows=baseRows();
    for(var i=0;i<rows.length;i++){
      var r=rows[i];
      if(!matches(r,{format:true})) continue;
      out['']++;
      var f=rowFormat(r);
      out[f]=(out[f]||0)+1;
    }
    return out;
  }
  function workspaceCounts(){
    var out={};
    var rows=baseRows();
    for(var i=0;i<rows.length;i++){
      var r=rows[i];
      if(!matches(r,{workspace:true})) continue;
      out[r.workspace]=(out[r.workspace]||0)+1;
    }
    return out;
  }
  function tagCounts(){
    var out={};
    var rows=baseRows();
    for(var i=0;i<rows.length;i++){
      var r=rows[i];
      if(!matches(r,{tag:true})) continue;
      var tags=r.tags||[];
      for(var j=0;j<tags.length;j++) out[tags[j]]=(out[tags[j]]||0)+1;
    }
    return out;
  }
  function allCount(){
    var n=0;
    var rows=baseRows();
    for(var i=0;i<rows.length;i++) if(matches(rows[i],{workspace:true,tag:true})) n++;
    return n;
  }

  function filtered(){
    return baseRows().filter(function(p){
      return matches(p);
    }).sort(cmpRows);
  }

  function rowHTML(r){
    var created=shortDate(r.created), updated=shortDate(r.updated);
    var date=state.sort==='created'?created:updated;
    var dateTitle='Created '+created+' · Updated '+updated;
    return '<a class="row" href="/page/'+esc(r.slug)+(qs()?'?'+esc(qs()):'')+'">'
      +'<div class="grow"><div class="t"><span class="name">'+esc(r.title)+'</span>'
      +(r.feedbackOpen>0?'<span class="fb"><i></i>'+r.feedbackOpen+' open</span>':'')
      +'</div>'
      +(r.desc?'<div class="desc">'+esc(r.desc)+'</div>':'')
      +'<div class="meta"><span class="tag">'+esc(r.workspace)+'</span>'
      +(r.tags||[]).map(function(t){return '<span class="tag">'+esc(t)+'</span>';}).join('')
      +'</div></div>'
      +'<div class="right"><span class="updated" title="'+esc(dateTitle)+'">'+esc(date)+'</span>'
      +'<span class="badge fmt">'+esc(rowFormat(r))+'</span>'
      +'<span class="badge '+statusClass(r.status)+'">'+esc(r.status)+'</span></div></a>';
  }
  function emptyHTML(){
    if(state.q.trim()&&SEARCH.err)
      return '<div class="empty"><h2>Search is unavailable</h2><p>The library index could not be read just now. Clear the search to keep browsing.</p><button type="button" class="clear" id="clear-filters">Clear search</button></div>';
    if(ALL.length===0)
      return '<div class="empty"><h2>No pages yet</h2><p>'+H.emptyCopy+'</p></div>';
    var clearLabel=state.q.trim()&&!state.status&&!state.workspace&&!state.tag&&!state.format?'Clear search':'Clear all filters';
    return '<div class="empty"><h2>No pages match these filters</h2><p>Try a different status, workspace, tag, file type, or search query.</p><button type="button" class="clear" id="clear-filters">'+clearLabel+'</button></div>';
  }

  function render(){
    if(!ready){ return; }
    var rows=filtered();
    countEl.textContent=rows.length+' pages';
    if(!rows.length){ listEl.innerHTML=emptyHTML(); bindClear(); }
    else { listEl.innerHTML=rows.map(rowHTML).join(''); }
    // Brief fade-in so filter/search/clear don't teleport the whole list.
    listEl.classList.remove('swap'); void listEl.offsetWidth; listEl.classList.add('swap');
  }
  function bindClear(){
    var b=document.getElementById('clear-filters');
    if(b) b.addEventListener('click',function(){ state.q='';state.status='';state.workspace='';state.tag='';state.format=''; input.value=''; loadRows(); push(); });
  }

  function syncControls(){
    var sortLabel=SORT_LABELS[state.sort]||'Updated';
    var sortEl=document.getElementById('sort-label');
    if(sortEl) sortEl.textContent=sortLabel;
    var sortIcon=document.getElementById('sort-icon');
    if(sortIcon) sortIcon.innerHTML=state.dir==='asc'
      ? '<path d="m21 16-4 4-4-4"/><path d="M17 20V4"/><path d="m3 8 4-4 4 4"/><path d="M7 4v16"/>'
      : '<path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="m21 8-4-4-4 4"/><path d="M17 4v16"/>';
    var dirWord=state.dir==='asc'?'ascending':'descending';
    var sortBtn=document.getElementById('sort-btn');
    if(sortBtn){
      sortBtn.setAttribute('aria-label','Sort pages: '+sortLabel+' '+dirWord);
      sortBtn.title='Sort pages — '+sortLabel+' '+dirWord;
    }
    var typeLabel=FORMAT_LABELS[state.format]||'All types';
    var typeLabelEl=document.getElementById('type-label');
    if(typeLabelEl) typeLabelEl.textContent=typeLabel;
    var typeActive=!!state.format;
    var typeBtn=document.getElementById('type-btn');
    var dot=document.getElementById('type-dot');
    if(dot) dot.hidden=!typeActive;
    if(typeBtn){
      typeBtn.classList.toggle('is-filtered',typeActive);
      typeBtn.setAttribute('aria-label','Filter by file type: '+typeLabel+(typeActive?' (filter active)':''));
      typeBtn.title='Filter by file type — '+typeLabel;
    }
    var sortMenu=document.getElementById('sort-menu');
    if(sortMenu){
      var sBtns=sortMenu.querySelectorAll('[data-sort]');
      for(var i=0;i<sBtns.length;i++) sBtns[i].setAttribute('aria-checked',String(sBtns[i].getAttribute('data-sort')===state.sort));
      var dBtns=sortMenu.querySelectorAll('[data-sort-dir]');
      for(var j=0;j<dBtns.length;j++) dBtns[j].setAttribute('aria-checked',String(dBtns[j].getAttribute('data-sort-dir')===state.dir));
    }
    var typeMenu=document.getElementById('type-menu');
    if(typeMenu){
      var tBtns=typeMenu.querySelectorAll('[data-format]');
      for(var k=0;k<tBtns.length;k++) tBtns[k].setAttribute('aria-checked',String((tBtns[k].getAttribute('data-format')||'')===state.format));
    }
    if(input.value!==state.q) input.value=state.q;
  }

  function syncCounts(){
    var sc=statusCounts();
    var segLinks=document.querySelectorAll('.status-seg a');
    for(var i=0;i<segLinks.length;i++){
      var a=segLinks[i];
      var cnt=a.querySelector('.seg-count');
      if(cnt) cnt.textContent=sc[a.getAttribute('data-status')||'']||0;
    }
    var fc=formatCounts();
    var typeBtns=document.querySelectorAll('#type-menu [data-format]');
    for(var j=0;j<typeBtns.length;j++){
      var b=typeBtns[j];
      var span=b.querySelector('.menu-count');
      if(!span){ span=document.createElement('span'); span.className='menu-count'; b.appendChild(span); }
      span.textContent=fc[b.getAttribute('data-format')||'']||0;
    }
    var wc=workspaceCounts(), tc=tagCounts(), ac=allCount();
    var links=document.querySelectorAll('.nav .link');
    for(var k=0;k<links.length;k++){
      var l=links[k];
      var c=l.querySelector('.cnt');
      if(!c) continue;
      if(l.hasAttribute('data-all')) c.textContent=ac;
      else if(l.hasAttribute('data-ws')) c.textContent=wc[l.getAttribute('data-ws')]||0;
      else if(l.hasAttribute('data-tag')) c.textContent=tc[l.getAttribute('data-tag')]||0;
    }
  }

  function updateActive(){
    var all=document.querySelectorAll('.status-seg a');
    for(var i=0;i<all.length;i++){
      var st=all[i].getAttribute('data-status')||'';
      all[i].classList.toggle('active',st===state.status);
      all[i].setAttribute('href',hrefFor(st,state.workspace,state.tag));
    }
    var links=document.querySelectorAll('.nav .link');
    for(var j=0;j<links.length;j++){
      var a=links[j];
      if(a.hasAttribute('data-all')){
        a.classList.toggle('active',!state.workspace&&!state.tag);
        a.setAttribute('href',hrefFor(state.status,'',''));
      } else if(a.hasAttribute('data-ws')){
        var ws=a.getAttribute('data-ws');
        a.classList.toggle('active',ws===state.workspace&&!state.tag);
        a.setAttribute('href',hrefFor(state.status,ws,''));
      } else if(a.hasAttribute('data-tag')){
        var tg=a.getAttribute('data-tag');
        a.classList.toggle('active',tg===state.tag&&!state.workspace);
        a.setAttribute('href',hrefFor(state.status,'',tg));
      }
    }
  }

  function apply(){
    input.value=state.q;
    syncControls();
    updateActive();
    syncCounts();
    render();
    moveThumb();
  }

  // fetchRows asks the server's index for one query and paints when it lands.
  // Until then the previous rows stay up rather than flashing an empty list.
  function fetchRows(q){
    var mine=++seq;
    fetch('/api/pages?q='+encodeURIComponent(q),{headers:{'Accept':'application/json'}})
      .then(function(r){ if(!r.ok) throw new Error('search '+r.status); return r.json(); })
      .then(function(list){
        if(mine!==seq||state.q!==q) return;
        SEARCH={q:q,rows:Array.isArray(list)?list:[],err:false};
        apply();
      })
      .catch(function(){
        if(mine!==seq||state.q!==q) return;
        SEARCH={q:q,rows:[],err:true};
        apply();
      });
  }

  // loadRows makes the list reflect the search box: the server's rows when
  // something is typed, the whole library when it is empty.
  function loadRows(){
    var q=state.q.trim();
    if(!q){ SEARCH={q:'',rows:[],err:false}; apply(); return; }
    fetchRows(q);
  }
  // Sliding active thumb for the status pills: the selected pill's highlight
  // glides to the active tab via a composited transform (interruptible, no
  // width/layout animation). Enabled after the first paint so the initial
  // position doesn't animate on load.
  var segEl=document.querySelector('.status-seg');
  var thumb=segEl&&segEl.querySelector('.seg-thumb');
  var segPad=3;
  function moveThumb(){
    if(!segEl||!thumb) return;
    var a=segEl.querySelector('a.active')||segEl.querySelector('a');
    if(!a) return;
    thumb.style.width=Math.round(a.getBoundingClientRect().width)+'px';
    thumb.style.transform='translateX('+Math.round(a.offsetLeft-segPad)+'px)';
  }
  if(segEl){ moveThumb(); segEl.classList.add('thumb-ready'); }
  window.addEventListener('resize',function(){ if(segEl) moveThumb(); });
  // Collapsible sidebar sections (pattern from learn-tool): click label to
  // fold/unfold; state persists per browser; a section containing the ACTIVE
  // filter always expands — hiding where you are is worse than any tidiness.
  document.querySelectorAll('.sec[data-sec]').forEach(function(sec){
    var wrap=sec.closest('.secwrap');
    function setCollapsed(v){ wrap.classList.toggle('collapsed',v); sec.setAttribute('aria-expanded',String(!v)); }
    var saved=null; try{ saved=localStorage.getItem('harbor_sec_'+sec.dataset.sec); }catch(_){}
    if(saved==='closed' && !wrap.querySelector('.link.active')) setCollapsed(true);
    function toggle(){
      setCollapsed(!wrap.classList.contains('collapsed'));
      try{ localStorage.setItem('harbor_sec_'+sec.dataset.sec, wrap.classList.contains('collapsed')?'closed':'open'); }catch(_){}
    }
    sec.addEventListener('click',toggle);
    sec.addEventListener('keydown',function(ev){ if(ev.key==='Enter'||ev.key===' '){ ev.preventDefault(); toggle(); } });
  });

  // Sort and file-type menus: one open at a time; outside click / Escape close;
  // opening moves focus to the checked option.
  var menuPairs=[['sort-btn','sort-menu'],['type-btn','type-menu']];
  function openMenuButton(){ return document.querySelector('.tool-btn[aria-expanded="true"]'); }
  function closeMenus(){
    menuPairs.forEach(function(pair){
      var b=document.getElementById(pair[0]), m=document.getElementById(pair[1]);
      if(b) b.setAttribute('aria-expanded','false');
      if(m) m.hidden=true;
    });
  }
  menuPairs.forEach(function(pair){
    var btn=document.getElementById(pair[0]), panel=document.getElementById(pair[1]);
    if(!btn||!panel) return;
    btn.addEventListener('click',function(ev){
      ev.stopPropagation();
      var opening=panel.hidden;
      closeMenus();
      panel.hidden=!opening;
      btn.setAttribute('aria-expanded',opening?'true':'false');
      if(opening){
        var first=panel.querySelector('.menu-item[aria-checked="true"]')||panel.querySelector('.menu-item');
        if(first) first.focus();
      }
    });
    panel.addEventListener('click',function(ev){ ev.stopPropagation(); });
  });
  document.addEventListener('click',closeMenus);
  document.addEventListener('keydown',function(ev){
    if(ev.key!=='Escape') return;
    var openBtn=openMenuButton();
    if(!openBtn && !document.querySelector('.menu-panel:not([hidden])')) return;
    closeMenus();
    if(openBtn) openBtn.focus();
  });

  var sortMenuItems=document.querySelectorAll('#sort-menu [data-sort]');
  for(var si=0;si<sortMenuItems.length;si++){
    sortMenuItems[si].addEventListener('click',function(){
      var key=this.getAttribute('data-sort')||'updated';
      if(state.sort!==key){ state.sort=key; state.dir=naturalDir(key); }
      saveSort(); closeMenus(); apply(); push();
    });
  }
  var dirMenuItems=document.querySelectorAll('#sort-menu [data-sort-dir]');
  for(var di=0;di<dirMenuItems.length;di++){
    dirMenuItems[di].addEventListener('click',function(){
      state.dir=this.getAttribute('data-sort-dir')==='asc'?'asc':'desc';
      saveSort(); closeMenus(); apply(); push();
    });
  }
  var typeMenuItems=document.querySelectorAll('#type-menu [data-format]');
  for(var ti=0;ti<typeMenuItems.length;ti++){
    typeMenuItems[ti].addEventListener('click',function(){
      var f=this.getAttribute('data-format')||'';
      state.format=(f && !FORMAT_LABELS[f])?'':f;
      closeMenus(); apply(); push();
    });
  }

  // Status pills (topbar switch) — client-side.
  var pills=document.querySelectorAll('.status-seg a');
  for(var i=0;i<pills.length;i++){
    pills[i].addEventListener('click',function(e){
      if(!ready) return; // degrade to native navigation until data arrives
      e.preventDefault();
      state.status=this.getAttribute('data-status')||'';
      apply(); push();
    });
  }
  // Sidebar workspace / tag links — client-side.
  var links=document.querySelectorAll('.nav .link');
  for(var j=0;j<links.length;j++){
    links[j].addEventListener('click',function(e){
      if(!ready) return;
      e.preventDefault();
      if(this.hasAttribute('data-ws')){ state.workspace=this.getAttribute('data-ws'); state.tag=''; }
      else if(this.hasAttribute('data-tag')){ state.tag=this.getAttribute('data-tag'); state.workspace=''; }
      else { state.workspace=''; state.tag=''; }
      apply(); push();
    });
  }
  document.addEventListener('keydown',function(ev){
    if(ev.key!=='/'||ev.defaultPrevented||ev.isComposing||ev.ctrlKey||ev.metaKey||ev.altKey) return;
    var target=ev.target;
    if(target instanceof HTMLElement && (target.isContentEditable||target.closest('input,textarea,select,[role="textbox"]'))) return;
    ev.preventDefault();
    input.focus();
  });

  // Search — live, through the server's index on a short debounce.
  var debounce;
  input.addEventListener('input',function(){
    clearTimeout(debounce);
    debounce=setTimeout(function(){ state.q=input.value; push(); loadRows(); },120);
  });
  // Back / forward re-applies the prior URL (no reload).
  window.addEventListener('popstate',function(){
    state=stateFromParams(params());
    loadRows();
  });

  // Reflect a remembered sort (or a normalized URL) before the first fetch.
  replaceURL();

  // The whole library, fetched once; the search box asks for its own rows.
  fetch('/api/pages').then(function(r){ if(!r.ok) throw new Error('list '+r.status); return r.json(); }).then(function(list){
    ALL=Array.isArray(list)?list:[];
    ready=true;
    loadRows();
  }).catch(function(){ /* keep the server-rendered list; links still navigate */ });

  // Theme toggle (mirrors harbor): flips [data-theme] on <html> and persists
  // under harbor_theme so the choice is shared with the harbor frame pages.
  function setTheme(t){ document.documentElement.dataset.theme=t; try{localStorage.setItem('harbor_theme',t);}catch(e){} }
  var themeBtn=document.getElementById('theme-toggle');
  if(themeBtn) themeBtn.addEventListener('click',function(){
    // Crossfade the palette flip instead of snapping (occasional action, big
    // visual delta). Class is removed on the next frame after the transition;
    // prefers-reduced-motion users keep the instant swap (global rule).
    document.body.classList.add('theme-swap');
    setTheme(document.documentElement.dataset.theme==='dark'?'light':'dark');
    setTimeout(function(){ document.body.classList.remove('theme-swap'); },220);
  });

  // Live-sync hook: refetch the rows the current filters need and re-apply.
  window.__harborReload=function(){ fetch('/api/pages').then(function(r){ if(!r.ok) throw new Error('list '+r.status); return r.json(); }).then(function(list){ ALL=Array.isArray(list)?list:[]; ready=true; loadRows(); }).catch(function(){}); };
})();
</script>` + `<script>` + harborLiveSyncJS + `</script>` + `</body></html>`
}

func logo() string {
	return `<svg width="22" height="22" viewBox="0 0 24 24" fill="none"><path d="M7 9l5 5 5-5M7 14l5 5 5-5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`
}

func libraryCSS() string {
	return `<style>` + ThemeTokens() + `
:root{--chip:rgba(0,0,0,.05);--r:8px;--rs:6px}
[data-theme="dark"]{--chip:rgba(255,255,255,.09)}
*{box-sizing:border-box}
body{margin:0;font-family:Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:var(--bg);
color:var(--text);font-size:15px;line-height:1.6;-webkit-font-smoothing:antialiased}
a{text-decoration:none;color:inherit}
.app{display:grid;grid-template-columns:232px 1fr;height:100vh;overflow:hidden}
.side{background:var(--surface);border-right:1px solid var(--border);padding:16px 12px;height:100vh;overflow:hidden;display:flex;flex-direction:column}
.brand{display:flex;align-items:center;gap:9px;color:var(--strong);font-weight:700;font-size:15px;padding:4px 8px 16px}
.brand svg{color:var(--acc)}
.nav{display:flex;flex-direction:column;gap:2px;flex:1;min-height:0;overflow-y:auto}
.sec{display:flex;align-items:center;gap:5px;padding:14px 8px 6px;font-size:11px;letter-spacing:.04em;color:var(--muted);font-weight:600;cursor:pointer;user-select:none;border-radius:var(--rs);transition:color .1s}
.sec:hover{color:var(--text)}
.sec .chev{width:11px;height:11px;flex:none;transition:transform .18s var(--ease);opacity:.8}
.secwrap:not(.collapsed) .sec .chev{transform:rotate(180deg)}
/* Collapse via grid-template-rows: animates to auto height with zero JS measuring */
.secitems{display:grid;grid-template-rows:1fr;transition:grid-template-rows .22s var(--ease)}
.secwrap.collapsed .secitems{grid-template-rows:0fr}
.secitems>div{min-height:0;overflow:hidden}
@media (prefers-reduced-motion:reduce){.secitems,.sec .chev{transition:none!important}}
/* Custom scrollbars: slim, themed, transparent track. One skin for every
   scrolling region, so the sidebar and the list body cannot drift apart.
   The standard properties are what Chromium and Firefox honour. The webkit
   block is the fallback for browsers that lack scrollbar-color, and is
   skipped everywhere else, where those pseudo-elements are ignored anyway. */
:is(.nav,.body){scrollbar-width:thin;scrollbar-color:var(--border) transparent}
@supports not (scrollbar-color:auto){
:is(.nav,.body)::-webkit-scrollbar{width:8px}
:is(.nav,.body)::-webkit-scrollbar-track{background:transparent}
:is(.nav,.body)::-webkit-scrollbar-thumb{background:var(--border);border-radius:4px}
:is(.nav,.body)::-webkit-scrollbar-thumb:hover{background:var(--muted)}
}
.link{display:flex;align-items:center;gap:9px;padding:7px 8px;border-radius:var(--rs);color:var(--text);font-size:14px;transition:background .1s,color .1s,transform 120ms var(--ease)}
.link:hover{background:var(--surface2)}
.link.active{background:var(--acc-soft);color:var(--acc);font-weight:600}
.link:active{transform:scale(.97)}
.link .ic{width:16px;height:16px;color:var(--muted);flex:none;display:inline-flex;align-items:center;justify-content:center}
.link .cnt{margin-left:auto;font-size:11px;color:var(--muted);background:var(--chip);border-radius:999px;padding:0 7px}
.main{min-width:0;height:100vh;display:flex;flex-direction:column;overflow:hidden}
.topbar{flex:none;display:flex;align-items:center;gap:12px;height:52px;padding:0 24px;background:var(--surface);border-bottom:1px solid var(--border)}
.topbar .title{display:flex;align-items:baseline;gap:8px;font-size:15px;font-weight:700;color:var(--strong);white-space:nowrap;margin:0}
.topbar .title .count{color:var(--muted);font:400 12.5px var(--font)}
.search{display:flex;align-items:center;flex:0 1 340px;min-width:140px;max-width:340px;background:var(--bg);border:1px solid var(--border);border-radius:var(--rs)}
.search input{flex:1;min-width:0;padding:5px 12px;border:0;border-radius:inherit;
background:transparent;font:400 14px var(--font);color:var(--text);outline:none}
.search:focus-within{outline:2px solid var(--acc);outline-offset:1px}
.search kbd{flex:none;margin-right:5px;min-width:19px;padding:3px 5px;text-align:center;
border:1px solid var(--border);border-radius:4px;color:var(--muted);font:600 12px/1 var(--font)}
.search:focus-within kbd{display:none}
:focus-visible{outline:2px solid var(--acc);outline-offset:1px}
.link:focus-visible,.row:focus-visible,.status-seg a:focus-visible,.tool-btn:focus-visible,.menu-item:focus-visible,.clear:focus-visible,.theme-toggle:focus-visible{border-radius:var(--rs)}
.theme-toggle{flex:none;position:relative;width:32px;height:32px;border:1px solid var(--border);
background:var(--surface);color:var(--muted);border-radius:var(--rs);cursor:pointer;transition:color .12s,transform 120ms var(--ease)}
.theme-toggle:hover{color:var(--strong)}
.theme-toggle:active{transform:scale(.97)}
.theme-toggle svg{position:absolute;inset:0;margin:auto;pointer-events:none;transition:opacity .15s ease-out,transform .15s ease-out}
[data-theme="dark"] .theme-toggle .sun{opacity:1;transform:rotate(0)}
[data-theme="light"] .theme-toggle .moon{opacity:1;transform:rotate(0)}
[data-theme="dark"] .theme-toggle .moon{opacity:0;transform:scale(.4) rotate(-90deg)}
[data-theme="light"] .theme-toggle .sun{opacity:0;transform:scale(.4) rotate(90deg)}
.body{flex:1;min-height:0;overflow-y:auto;padding:22px 24px 60px}
.status-seg{position:relative;flex:none;display:flex;align-items:center;gap:2px;margin-left:24px;background:var(--bg);
border:1px solid var(--border);border-radius:999px;padding:3px}
.seg-thumb{position:absolute;top:3px;bottom:3px;left:3px;width:0;border-radius:999px;background:var(--surface);
box-shadow:0 1px 2px rgba(0,0,0,.08);will-change:transform}
.status-seg.thumb-ready .seg-thumb{transition:transform .18s var(--ease-in-out)}
.status-seg a{position:relative;z-index:1;font:600 12.5px var(--font);color:var(--muted);padding:5px 14px;border-radius:999px;white-space:nowrap;transition:color .12s,transform 120ms var(--ease)}
.status-seg a:hover{color:var(--strong)}
.status-seg a:active{transform:scale(.97)}
.status-seg a.active{color:var(--acc)}
.status-seg a .seg-count{margin-left:5px;font-size:10.5px;font-weight:600;color:var(--muted);font-variant-numeric:tabular-nums;opacity:.8}
.status-seg a:hover .seg-count{color:var(--text);opacity:1}
.status-seg a.active .seg-count{color:var(--acc);opacity:.8}
.tools{flex:none;display:flex;align-items:center;gap:8px;margin-left:auto}
.menu-wrap{position:relative;flex:none}
.tool-btn{display:inline-flex;align-items:center;gap:6px;height:32px;padding:0 11px 0 12px;border:1px solid var(--border);border-radius:999px;background:var(--bg);color:var(--strong);font:600 12.5px var(--font);cursor:pointer;white-space:nowrap;transition:background .12s,border-color .12s,box-shadow .12s,transform 120ms var(--ease)}
.tool-btn:hover{background:var(--surface2)}
.tool-btn:active{transform:scale(.97)}
.tool-btn[aria-expanded="true"]{background:var(--surface);box-shadow:0 1px 2px rgba(0,0,0,.08)}
.tool-ic{flex:none;color:var(--muted);transition:color .12s}
.tool-chev{flex:none;color:var(--muted);opacity:.75;transition:transform .16s var(--ease),color .12s}
.tool-btn:hover .tool-ic,.tool-btn:hover .tool-chev{color:var(--text)}
.tool-btn[aria-expanded="true"] .tool-ic,.tool-btn[aria-expanded="true"] .tool-chev{color:var(--acc);opacity:1}
.tool-btn[aria-expanded="true"] .tool-chev{transform:rotate(180deg)}
.tool-val{color:var(--strong);font-weight:600}
.tool-dot{flex:none;width:5px;height:5px;margin-left:-1px;border-radius:999px;background:var(--acc)}
.tool-dot[hidden]{display:none}
.menu-panel{position:absolute;top:calc(100% + 9px);left:0;z-index:30;min-width:196px;padding:6px;background:var(--surface);border:1px solid var(--border);border-radius:var(--r);box-shadow:0 10px 28px rgba(0,0,0,.14);animation:menupop .12s var(--ease)}
#type-menu{left:auto;right:0}
.menu-panel[hidden]{display:none}
@keyframes menupop{from{opacity:0;transform:translateY(-4px) scale(.98)}to{opacity:1;transform:none}}
.menu-sec{padding:5px 8px 4px;font:600 10.5px var(--font);letter-spacing:.05em;text-transform:uppercase;color:var(--muted)}
.menu-item{display:flex;align-items:center;width:100%;padding:6px 9px;border:0;border-radius:var(--rs);background:transparent;color:var(--text);font:500 13px var(--font);text-align:left;cursor:pointer}
.menu-item:hover{background:var(--surface2)}
.menu-item[aria-checked="true"]{background:var(--acc-soft);color:var(--acc);font-weight:600}
.menu-item[aria-checked="true"]::after{content:"✓";margin-left:auto;font-size:11px}
.menu-item .menu-count{margin-left:auto;padding-left:14px;font:600 11px var(--font);color:var(--muted);font-variant-numeric:tabular-nums}
#type-menu .menu-item[aria-checked="true"]::after{margin-left:6px}
.menu-item[aria-checked="true"] .menu-count{color:var(--acc);opacity:.8}
.menu-sep{height:1px;margin:5px 4px;background:var(--hair)}
.list{margin-top:4px}
@keyframes listfade{from{opacity:0}to{opacity:1}}
.list.swap{animation:listfade 130ms var(--ease)}
.row{display:flex;align-items:center;gap:14px;padding:14px 12px;border-bottom:1px solid var(--hair);border-radius:var(--rs);cursor:pointer;transition:background .1s,transform 120ms var(--ease)}
.row:hover{background:var(--surface2)}
.row:active{transform:scale(.985)}
.row .grow{min-width:0;flex:1}
.row .t{display:flex;align-items:center;gap:9px}
.row .name{font-weight:600;color:var(--strong);font-size:14.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.row .desc{color:var(--muted);font-size:13px;margin-top:2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.row .meta{display:flex;align-items:center;gap:7px;margin-top:5px;flex-wrap:wrap}
.tag{font-size:11.5px;color:var(--muted);background:var(--surface);border:1px solid var(--hair);border-radius:4px;padding:0 6px}
.row .right{display:flex;align-items:center;gap:12px;flex:none}
.badge{font:600 11px var(--font);padding:2px 8px;border-radius:999px}
.badge.fmt{color:var(--muted);background:var(--surface2);border:1px solid var(--hair)}
.badge.pub{color:var(--ok);background:var(--ok-soft)}
.badge.draft{color:var(--warn);background:var(--warn-soft)}
.badge.arch{color:var(--arch);background:var(--arch-soft)}
.fb{display:inline-flex;align-items:center;gap:5px;color:var(--warn);font:600 11px var(--font)}
.fb i{width:7px;height:7px;border-radius:999px;background:var(--warn)}
.updated{color:var(--muted);font-size:12px;white-space:nowrap}
.empty{text-align:center;padding:68px 20px 54px;border:1px dashed var(--border);border-radius:var(--r);background:var(--surface);margin-top:6px}
.empty h2{margin:0 0 6px;font-size:16px;color:var(--strong)}
.empty p{margin:0 auto 18px;color:var(--muted);font-size:13.5px;max-width:400px}
.empty code{background:var(--bg);border:1px solid var(--hair);border-radius:var(--rs);padding:9px 14px;display:inline-block;
font:500 12.5px ui-monospace,SFMono-Regular,Menlo,monospace;color:var(--text)}
.clear{display:inline-block;font:600 12.5px var(--font);color:var(--acc);background:var(--surface);
border:1px solid var(--border);border-radius:var(--rs);padding:7px 14px;cursor:pointer;transition:color .1s,transform 120ms var(--ease)}
.clear:hover{color:var(--strong)}
.clear:active{transform:scale(.97)}
body.theme-swap, body.theme-swap *{transition:background-color .18s var(--ease),color .18s var(--ease),border-color .18s var(--ease)!important}
/* Narrow desktops/tablets: wrap the topbar instead of letting the new pills
   push search and theme past the right edge. The title keeps the left rail and
   the tools/search wrap onto as many lines as the viewport needs. */
@media(max-width:1200px){
.topbar{height:auto;min-height:52px;flex-wrap:wrap;padding:9px 16px;gap:8px 10px}
.topbar .title{margin-right:auto}
.status-seg{margin-left:0}
.tools{margin-left:0}
.search{flex:1 1 160px;max-width:340px}
}
@media(prefers-reduced-motion:reduce){*{transition:none}.list.swap,.menu-panel{animation:none}.link:active,.row:active,.status-seg a:active,.theme-toggle:active,.tool-btn:active,.clear:active{transform:none}}
</style>`
}
