# Harbor

CLI + read-only web dashboard for organizing and finding the artifacts your
agent builds — HTML pages, markdown, PDFs, SVGs, images, excalidraw drawings.

## Commands

- `harbor tailwind download` — download the Tailwind CLI binary to `.bin/tailwindcss`
- `harbor build` — rebuild CSS + Go binary into `bin/harbor`
- `make test` — `go test ./...` (real SQLite temp files, no mocks)
- `harbor start` / `harbor stop` / `harbor dev` — run / stop / hot-reload the web dashboard
- `harbor page`, `harbor workspace`, `harbor search`, `harbor tag`, `harbor comments`,
  `harbor change`, `harbor nav`, `harbor asset` — CLI surface (see `docs/cli-reference.md`)

## Layout

- `cmd/harbor/` — the `main` package (module root has none). Install via
  `go install github.com/udit-001/harbor/cmd/harbor@latest`.
- `internal/cli/` — Cobra commands, one file each.
- `internal/server/` — `NewMux(store, dataDir, devCSS)` HTTP handler (the testable
  seam). It returns the route table wrapped in `guard`, which refuses a request
  whose Host is not loopback (DNS rebinding) or whose Origin / Sec-Fetch-Site is
  not the dashboard's own (cross-site writes). A cross-site page load still
  opens, so a Harbor link works when someone pastes it into Slack. The wrapper
  sits outside the routes, so a route added later is guarded too.
- `internal/render/` — all HTML output.
- `internal/db/` — SQLite via sqlx; `internal/migrate/` is goose-managed `*.sql`.
  `Store.Tx` hands a store bound to one transaction; grouped writes go through it.
  `search.go` owns the **search index** read side: `PageFilter.Query` is the only
  way search text enters a query, `pageWhere` is the one predicate every page
  list and facet count shares, and a query is split into words before anything
  sees it, so no character a reader types can arrive as FTS5 syntax or a LIKE
  wildcard. `sort.go` owns the **sort vocabulary** (`PageSortOptions`, the one
  `pageOrder`), and `facets.go` owns the scoped `CountPageFacets` counts.
- `internal/pages/` — the **page write**. `Create`, `Update`, and `Reindex` are the
  only ways to write a page: they extract, stage, commit row plus tags in one
  transaction, then rename the file into place last. Don't stage or commit a page
  file from a caller. `Create` resolves the one library-wide slug, from `Slug`
  when supplied or from the title, before staging; `db.CreatePage` stores that
  handle and never re-derives it. The title is display text. `Update` changes a
  page's format in place and keeps its row,
  slug, tags, comments, and history: stage under the new `<slug>.<format>`, publish
  the new file, then remove the old-format file. Every write stamps
  `extract.IndexRev` on the row, and `RepairIndex` re-derives the text of pages
  stamped with an older one, so a change to extraction reaches the library that
  already exists. Reindexing is a repair: it never touches `updated_at`.
- `internal/workspaces/` — the **workspace lifecycle**. `Create` and `Delete` are the
  only ways to make or remove a workspace folder: they resolve the absolute path,
  record whether Harbor created the folder (`workspaces.created_by_harbor`), and
  tear down only what that record says is Harbor's. Never `os.RemoveAll` a path a
  caller supplied; `db.AddWorkspace` inserts a row for tests and does no
  filesystem work.
- `internal/serverid/` — the **server identity**. `DataDir` is the one resolution of
  the library (env, config file, default); the pidfile is `<data-dir>/server.pid`,
  so one library has one server. `Stop` probes `/api/ready` and signals only the
  PID that answers as that server. Nothing else writes a pidfile or signals a
  server PID.
- `internal/{config,extract,folders,markdown,skills,urls,version,web}` — supporting packages.
  `extract` owns the **format vocabulary** (`ArtifactFormat`, `ArtifactBodyText`,
  `ValidArtifactFormat`) — resolve and extract through it; nothing upstream
  re-derives a file kind from its extension. `ArtifactBodyText` is also the **only**
  producer of a page's index text: one case per format, one exit through
  `Sanitize`, and `IndexRev` bumped whenever its output changes. It refuses
  (`*NoTextError`) a format that differs from the bytes' established format (the
  inferred format, or the page's current format) and yields no text from
  non-empty bytes, so a wrong `--format` cannot write an empty page; a matching
  format or an image may have an empty body. `urls` owns the
  **URL policy** — `DashboardPath` for navigate events, `LinkHref` for markdown
  links, one scheme allowlist behind both, so a `javascript:` destination never
  reaches a browser. `folders` owns the **folder identity** — route folder
  comparisons through `Same` and `Contains`: they resolve and clean paths, and
  fold letter case on case-insensitive platforms.

## Artifacts

A page is one artifact: the stored file IS the artifact, rendering is a view
derived on read. Seven formats across three **view families**:

| Family | Formats | Serving |
|---|---|---|
| native | html · pdf · image | `/raw` serves the bytes; browser renders |
| derived view | markdown · text | `/view` derives a render (goldmark / styled `<pre>`) from the source |
| hosted viewer | excalidraw · svg | `/view` hosts an interactive viewer (vendored excalidraw bundle / SVG zoom-pan stage) |

Managed store filename is `<slug>.<format>` — stage and commit under that name.
The pageview iframe src follows the family; pop-out always targets `/raw`.
The SVG viewer injects the drawing as live DOM into a zoom/pan stage (fit /
100% / ± zoom / drag-pan), so element comments and tour markers still work on
it; `<base href>` pins the drawing's relative refs to `/raw`. Excalidraw and
svg anchor whole-page comments through the shell drawer plus DOM/viewer
bridges respectively.

## Rendering

Two distinct families in `internal/render/`:

- **Library home + page view** (the primary surface) are *self-contained string
  builders* with inline CSS + JS — `library.go` (the `/` Library shell) and
  `pageview.go` (the `/page/{slug}` view + raw iframe). No templ, no Tailwind.
- **Workspace / doc pages** use `templ` components (`frame.templ`, `views.templ`)
  compiled to committed `*_templ.go`. Their CSS comes from the Tailwind-built
  `internal/web/app.css` (`//go:embed`'d). `*.templ` → run `templ generate`.

### Library filtering and sorting

The library filters and sorts in the browser over the rows from `/api/pages`.
Search is the exception: a query goes to `/api/pages?q=`, so the server's FTS
index returns matching rows, and the browser filters and orders them. Counts are
scoped facets: each dimension ignores its own active value and respects the
others, on first paint (`db.CountPageFacets`) and in the browser.

First paint and the browser must agree. Both use the one `pageWhere` predicate,
the one sort vocabulary in `db.PageSortOptions`, and the scoped facet rule.
Server hrefs come from `render.LibraryQueryString`; the browser's `hrefFor`
mirrors its encoding. Filters and sort stay in the URL via `history.pushState`;
`popstate` rebuilds state from query params (parse them into the state object.
Assigning a `URLSearchParams` directly breaks `state.q`). Sort is also remembered
in `localStorage['harbor_sort']` when the URL carries no sort.

### Page view modes (container / full)

`/page/{slug}` renders the page in a seamless iframe. Container keeps the header
sticky and visible; **full** fills the viewport with a floating header that
slides in from the top on a ~60px top "peek" band and dismisses on scroll /
interaction / pointer-down inside the iframe (wired via capture listeners on the
iframe's `contentWindow`). View mode persists per slug in
`localStorage['harbor_view_<slug>']`.

### Theming

Light/dark is driven by `data-theme` on `<html>` and `localStorage['harbor_theme']`
(set in `<head>` before paint). All three surfaces (library, page view, frame)
define a `[data-theme="dark"]` block overriding the same CSS variables
(`--bg`, `--surface`, … Nord palette). Keep the names consistent across surfaces.

## Conventions & gotchas

- Run `harbor stop && harbor build && harbor start` after rebuilding; `harbor build`
  writes `bin/harbor` (gitignored). The PATH binary is `~/go/bin/harbor` — after a
  rebuild, `cp bin/harbor ~/go/bin/` so the running server picks up new code.
- **`--font` is a real CSS variable** in `internal/render/library.go` /
  `pageview.go` `:root` — if dropped, `font: <weight> <size> var(--font)`
  shorthands become invalid and every "small" label collapses to inherited 15px,
  making the whole shell look oversized.
- `internal/migrate/*.sql` are goose v3 migrations with **checksum verification**:
  never edit an already-applied migration (even a comment) — it breaks existing DBs.
- **Timestamps hold one format**: `2006-01-02 15:04:05.000` UTC, from `db.nowTimestamp`,
  and every insert passes both columns so the older seconds-format schema DEFAULT
  never fires. `ORDER BY` on a TEXT column is a byte comparison, so a second shape
  in the same column sorts wrong, not late — which is why "newest first" listed a
  page updated at 19:01:27 above one created at 19:01:28.
- `scripts/gen-winres.sh` regenerates Windows PE metadata into
  `cmd/harbor/*.syso` (committed) from `winres/winres.json` + `winres/harbor.ico`.
- **Tests never touch the real user dirs.** `os.UserHomeDir` and `os.UserConfigDir`
  read a different variable per platform (`%USERPROFILE%` / `%AppData%` on Windows,
  `$HOME` on macOS, `XDG_CONFIG_HOME` / `$HOME/.config` elsewhere), so a test that
  sandboxes only the Unix names rewrites the developer's own `harbor.toml` when
  `go test` runs on Windows or macOS. Call `testenv.Sandbox(t)`; `TestMain` in
  `internal/{config,cli,serverid}` isolates those packages even when a test forgets.
- Pre-commit hook in `.githooks/pre-commit` runs `gofmt` on staged `.go`; CI runs
  `test -z "$(gofmt -l .)"`. Install with `git config core.hooksPath .githooks`.
- **Never commit browser screenshots.** Playwright artifacts land in
  `.playwright-mcp/` (gitignored); manual debug shots saved to the repo root
  must be added to `.gitignore`.

## Releases

`git tag v0.x.x && git push --tags` triggers `.github/workflows/release.yml`.
`.goreleaser.yaml` cross-compiles linux/darwin/windows × amd64/arm64 and produces
archives, `checksums.txt`, and Linux packages. Cosign keyless signing of
`checksums.txt` is enabled. Local dry-run: `goreleaser release --snapshot --clean`.

## Repo

`github.com/udit-001/harbor`