# Harbor project setup

For an installed Harbor binary, see the [CLI reference](cli-reference.md). Run the commands below from the repository root. Use the Go version declared in [`go.mod`](../go.mod).

## Build or run from source

```bash
go build -o bin/harbor ./cmd/harbor
./bin/harbor start --foreground --no-open
```

This uses the committed stylesheet and generated Go templates. Verify the printed URL opens the Library. Use `Ctrl+C` to stop the foreground server.

**Isolate a test run:** Use a scratch data directory (`HARBOR_DATA_DIR`), a separate config directory (`XDG_CONFIG_HOME` on Linux), and an unused `--port`. The config directory holds the PID file; a separate data directory alone can still make `start` reuse your daily daemon.

If you're updating an already installed daemon, build first, stop it with `harbor stop`, replace the binary on `PATH`, then start it again. Check `harbor version` and the URL printed by `harbor start`; compiling `bin/harbor` alone doesn't replace the installed binary or the running process.

## Regenerate changed inputs

| Changed input | Action |
| --- | --- |
| Tailwind styles or utility classes | Run `make tailwind-download` once, then `make css`. Commit the regenerated `internal/web/app.css`. |
| `internal/render/*.templ` | Install the templ CLI version in [`go.mod`](../go.mod), then run `templ generate`. Commit the affected `*_templ.go` files. |
| Go only | Run `go build -o bin/harbor ./cmd/harbor`. |

`harbor build` regenerates CSS, runs templ if available, then builds `bin/harbor`. `harbor build --no-css` skips both generation steps. See the [`Makefile`](../Makefile) for build targets and [the repository guide](../AGENTS.md) for rendering conventions and migration rules.

## Verify the affected behavior

```bash
make test
```

**Page-view JavaScript:** Run `node --test --test-reporter=tap internal/render/pageview-core.test.js` when changing the comment decision core.

**Browser install or restart:** Use a temporary Chrome profile and test library. Open the printed Library URL, verify Chrome offers installation, and wait for the service worker to control the page. Stop Harbor and revisit that URL: the stopped screen should appear. Restart on the same origin: the Library should reload at the original URL. Open an artifact and verify its preview loads and its download matches the stored file.

## Release

Validate the release config with `goreleaser check`. To test packaging without publishing, run `goreleaser release --snapshot --clean`. For an approved release, push the new `v*` tag; [the release workflow](../.github/workflows/release.yml) runs GoReleaser. Targets, packages, and checksum signing are defined in [`.goreleaser.yaml`](../.goreleaser.yaml).
