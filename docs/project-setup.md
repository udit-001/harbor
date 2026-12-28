# Harbor project setup

For an installed Harbor binary, see the [CLI reference](cli-reference.md). Use [Go](https://go.dev/dl/) at the version declared in [`go.mod`](../go.mod).

## Clone, build, and run

```bash
git clone https://github.com/udit-001/harbor.git
cd harbor
go build -o bin/harbor ./cmd/harbor
./bin/harbor start --foreground --no-open
```

The Go-only build uses the committed stylesheet and generated Go templates. Verify the printed URL opens the Library. Use `Ctrl+C` to stop the foreground server. Run the remaining commands from the repository root.

**Isolate a test run:** Use a scratch data directory (`HARBOR_DATA_DIR`), a separate config directory (`XDG_CONFIG_HOME` on Linux), and an unused `--port`. A data directory is a library with its own pidfile, so a scratch `HARBOR_DATA_DIR` isolates its server too.

If you're updating an already installed daemon, build first, stop it with `harbor stop`, replace the binary on `PATH`, then start it again. Check `harbor version` and the URL printed by `harbor start`; compiling `bin/harbor` alone doesn't replace the installed binary or the running process.

## Regenerate CSS or templates

**CSS:** Harbor uses the standalone Tailwind CLI, without npm. Download it once per checkout, then rebuild from `web/input.css` and the Go sources scanned for utilities.

```bash
make tailwind-download             # Or: harbor tailwind download
make css                           # Writes web/app.css and copies it to internal/web/app.css
```

Commit `internal/web/app.css`; the binary embeds it and the server serves it at `/css/app.css`. For live development, `harbor dev --no-open` watches Go and CSS. `make dev` instead builds CSS and runs Harbor in the foreground without a watcher.

**Templates:** After editing `internal/render/*.templ`, install the generator version matching the templ dependency and regenerate the affected `*_templ.go` files. Commit the source and generated files together.

```bash
go install github.com/a-h/templ/cmd/templ@v0.3.1020
templ generate
```

**Build targets:** Use the command that matches what changed. The [`Makefile`](../Makefile) defines the `make` targets.

```bash
make build                         # CSS and Go; uses existing generated templates
make install                       # make build, then copy to ~/go/bin/harbor
harbor build                       # CSS, templ if installed, then Go to bin/harbor
harbor build --no-css              # Go only; skip both generation steps
```

## Find the code to change

| Change | Start here |
| --- | --- |
| Commands, configuration, or daemon lifecycle | `cmd/harbor/` is the entry point. `internal/cli/` owns Cobra commands, `internal/config/` owns config and PID-file paths, and `internal/server/server.go` owns the loopback listener. |
| Import, indexing, or stored artifacts | `internal/extract/` owns format detection and text extraction. `internal/pages/` owns the page write, including in-place format changes. `internal/artifacts/` owns managed-file paths and staging. `internal/db/` owns SQLite metadata, workspace bindings, page filters and sorting, facet counts, and full-text search. |
| HTTP routes and live updates | `internal/server/mux.go` registers routes; test handlers through `server.NewMux`. `internal/server/events.go` brokers live updates and navigation. |
| Dashboard, previews, or PWA | `internal/render/library.go` and `pageview.go` build the main screens; `frame.templ` and `views.templ` cover the templ screens. `internal/web/` embeds CSS, icons, the manifest, and the service worker. |
| Agent skill or schema | `internal/skills/harbor/SKILL.md` is the bundled workflow. `internal/migrate/` contains goose SQL migrations; add a new migration for schema changes and leave applied migrations intact. |

**Artifact boundary:** CLI commands manage the stored file. The dashboard serves or renders it and writes comments to SQLite without editing the artifact. A download is the stored file, not the rendered view or a bundle. See [AGENTS.md](../AGENTS.md) for format families and rendering conventions.

## Verify the affected behavior

```bash
make test                          # go test ./...; integration tests use real SQLite
make vet                           # go vet ./...
make check                         # vet and tests
```

**Page-view JavaScript:** Run `node --test --test-reporter=tap internal/render/pageview-core.test.js` when changing the comment decision core.

**Browser install or restart:** Use a temporary Chrome profile and test library. Open the printed Library URL, verify Chrome offers installation, and wait for the service worker to control the page. Stop Harbor and revisit that URL: the stopped screen should appear. Restart on the same origin: the Library should reload at the original URL. Open an artifact and verify its preview loads and its download matches the stored file.

## Release

```bash
goreleaser check
goreleaser release --snapshot --clean   # Build packages locally without publishing
```

For an approved release, set `tag` to the agreed version (for example, `v0.3.0`), then create and push only that tag:

```bash
git tag "$tag"
git push origin "$tag"
```

The [release workflow](../.github/workflows/release.yml) runs GoReleaser. [`.goreleaser.yaml`](../.goreleaser.yaml) defines Linux, macOS, and Windows builds for amd64 and arm64, archives, Linux packages, and keyless Cosign signing of the checksum file.
