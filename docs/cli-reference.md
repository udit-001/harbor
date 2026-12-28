# Harbor CLI reference

Command syntax, flags, and examples are grouped by task below. Use `harbor <command> --help` to inspect the installed version. Most commands accept `--json` for machine-readable output. For agent workflows (save an artifact, resolve comments, share assets), see the [bundled Harbor skill](../internal/skills/harbor/SKILL.md). For builds or releases, see [Project setup](project-setup.md).

## Start, install, or navigate the dashboard

```bash
harbor init                                  # Create config and database if needed
harbor init --force                          # Recreate the database; discards existing records
harbor start                                 # Start in the background
harbor start --port 9090 --no-open           # Override the port and print the URL
harbor start --foreground                   # Keep the server attached to the terminal (-f)
harbor start --foreground --dev-css          # Serve rebuilt CSS from disk; run from the repo root
harbor stop                                  # Stop this library's dashboard server
harbor dev                                   # Hot-reload Go and CSS from the repo root
harbor dev --port 9090 --no-open
harbor nav /page/<slug>                       # Navigate the open dashboard
```

Open the URL printed by `harbor start`. If this library's server is already running, `start` reuses it. `--no-open` prints the URL without opening a browser; `--foreground` keeps the server attached to the terminal. `harbor init` preserves an existing database; `--force` recreates it, and refuses while a server still has it open.

**Install:** Open the Library in Chrome and use the browser's **Install Harbor** option. Keep the same host and port: the installed app belongs to that browser origin. Harbor defaults to port `9090` and uses a fixed port rather than picking another one when it is busy. Set it with `harbor config set port <port>` or override it for a start with `--port`. The app still needs `harbor start`; if it opens to the stopped screen, it reloads when Harbor returns at the same URL.

**Navigate:** `harbor nav /page/<slug>` sends an event to the open dashboard. The URL must be a path on the dashboard; anything else is refused before it reaches a tab. Exit `1` means Harbor is not running, could not be reached, or refused the path; exit `2` means there were no subscribers. For Library search, press `/` to focus the search box.

## Resolve or repair a workspace

Workspace-scoped commands such as `page add` resolve an explicit `--workspace` first, then the nearest bound folder, the current workspace, and finally the only workspace if there is one. A binding applies to its folder and descendants; the deepest match wins. Folder identity follows the platform: on a case-insensitive filesystem (Windows and default macOS volumes), paths that differ only by letter case are the same folder.

```bash
harbor workspace list
harbor workspace stats                              # Page counts by workspace
harbor workspace create "Research"                  # Set current and bind the project folder
harbor workspace create "Design" --dir ./design      # Place workspace files at a custom path
harbor workspace create "Finance" --topic "Q3" --description "Quarterly reports"
harbor workspace bind research                      # Bind the current folder
harbor workspace bind research --dir ./experiment   # Bind a specific folder
harbor workspace bindings                           # * marks the governing binding
harbor workspace unbind                             # Remove this folder's own binding
harbor workspace unbind --dir ./experiment          # Remove a specific binding
harbor workspace use research                       # Set the fallback workspace
harbor workspace current                            # Show current workspace and governing binding
harbor workspace rename "Finance Reports" -w finance
harbor workspace delete <name>                      # Delete the workspace; prompts
harbor workspace delete <name> --force              # Skip the prompt
```

**Ownership:** `create` records whether it made the folder. `delete` removes the row, the managed artifacts under `<data-dir>/store/<name>`, and the folder only when Harbor created it. A `--dir` folder that already existed is used as-is and left on disk with every file in it. `create` stores the folder as an absolute path, so a relative `--dir ./design` stays correct when a later command runs from elsewhere.

**Confirmation:** `delete` prompts unless `--force` is given. `--json` changes the output format only; it does not confirm for you. With no terminal to prompt on (a script, a pipe), `delete` exits `1` and asks for `--force` instead of cancelling silently.

**Moved project:** Bind the new folder, remove the old mapping with `harbor workspace unbind --dir <old-path>`, then run `harbor workspace bindings` from the new folder. `unbind` acts on that folder itself, not on a parent binding (and on case-insensitive filesystems, letter case does not distinguish folders).

## Import, revise, or download a page

A page holds one artifact: HTML, Markdown, plain text, PDF, SVG, an image, or an Excalidraw drawing. Import into an existing workspace; Harbor copies the file and indexes the text it can extract. Use `--format` when inference chooses the wrong format. A `--format` that disagrees with the format Harbor would infer is refused when extraction yields no text from the file's bytes, instead of importing a page with an empty, unsearchable body; a file imported under its inferred format may have no text, and images are never refused because they carry no words. The title is display text. The slug is the library-wide handle used in URLs and commands. If another page already uses the title's slug, keep the title and pass `--slug <handle>`. Create tags before applying them; `harbor tag create <name> --description <purpose>` records what the tag groups.

```bash
harbor page add notes.md --description "Experiment results"
harbor page add diagram.png --workspace design
harbor page add report.html --workspace finance --title "Q3 Report" \
    --description "Quarterly totals" --context "Prototype v2" --tag finance
harbor page add overview.html --workspace finance --title "Overview" --slug finance-overview
harbor page add results.log --format text
harbor page list
harbor page list --workspace finance --status published
harbor page list --tag finance --search "quarterly totals"
harbor page list --format markdown --sort created --json
harbor page read <slug>
harbor page read <slug> --json
harbor page update <slug> --description "Revised totals"
harbor page update <slug> --status published
harbor page update <slug> --tag finance --tag chart
harbor page update <slug> --file revised.md      # May change the page's format
harbor page update <slug> --file data --format markdown
harbor page update <slug> --format text             # Reclassify the stored bytes
harbor page delete <slug>                            # Remove the page and its managed file
```

**Served copy:** `page read --json` reports `managedPath`. Revise the working file, then push it with `page update --file`. The page's format follows the file; pass `--format` to override inference or to change the format of the stored bytes without a new file. The update runs in place, so the slug, tags, comments, and change history stay attached. Harbor replaces the served copy, refreshes its search index, and removes the old managed file after the new one commits. A `--format` change that extracts no text from the stored bytes is refused, so reclassification cannot empty a page's searchable body. Without `--file` or `--format`, `page update` changes metadata only. `page update --tag` replaces the full tag set; repeat it for each tag to keep. Set status to `draft`, `published`, or `archived` with `--status`.

**Download:** Open the page and click **Download artifact** beside **Pop out**. It saves the original stored bytes with a usable filename, without comments, walkthrough records, or workspace assets. Use it for an attachment; **Pop out** opens the raw file at a local URL. HTML or SVG that references separate assets may look different away from Harbor.

## Tags

```bash
harbor tag list
harbor tag create finance --description "Quarterly reports and budget work"
harbor tag update finance --name finance-reports    # Rename; pages and description stay
harbor tag update finance --description "Reporting and financial planning"
harbor tag delete finance                           # Detach the tag from all pages
```

**Rename:** `--name` renames the tag in place. Attached pages and the description stay as they are, and one call can carry both a rename and a new description. `tag update` needs at least one of the two flags; `--description ""` clears the payload only when you pass it explicitly.

## Search and index maintenance

Full-text search covers page metadata, extracted body text, and tags. Results rank by relevance (FTS5 BM25) by default. Narrow with workspace, status, or tag; override the order with `--sort` and `--dir` (same values as `page list`).

```bash
harbor search "quarterly totals"
harbor search "chart" --workspace finance --status published
harbor search "chart" --tag finance
harbor search "chart" --sort updated                 # Newest-updated first
harbor search --rebuild-index                        # Re-derive text for pages that are behind
harbor search --rebuild-index --force                # Re-derive text for the whole library
```

Page text is derived from the stored file, so an improved extractor is not stuck at the pages imported since. Each page records the derivation that produced its text; search re-derives the ones that are behind before it answers, and the server does the same at startup. A page whose file cannot be read keeps the text it had and is reported, so a rebuild is always safe to run.

## Read feedback or record a walkthrough

The browser writes feedback to the database; the artifact file stays unchanged. HTML supports text and element anchors, SVG and Excalidraw support element anchors, and every format supports whole-page feedback.

```bash
harbor comments list                                # Open comments by default
harbor comments list --page <slug>
harbor comments list --status in-progress
harbor comments list --status done
harbor comments watch                               # Follow new open comments
harbor comments update <id> --status in-progress
harbor comments update <id> --status done
```

**Walkthrough:** Put `data-cf-change="<id>"` on the edited HTML element before pushing the served copy. `--change-id` and `--title` are required; `--description` and `--comment` are optional. The dashboard skips entries whose markers are missing. For the edit, record, and close sequence, follow [Resolve page comments](../internal/skills/harbor/SKILL.md#resolve-page-comments).

```bash
harbor change add <slug> --change-id cf-1 --title "Widen the chart" \
    --description "Expanded the chart to full width" --comment 3
harbor change list <slug>
```

## Share a workspace asset

```bash
harbor asset create report.css --body-file ./report.css
harbor asset list
harbor asset list --workspace finance
harbor asset create report.css --workspace finance --body-file ./report.css
```

Reference the file as `assets/report.css`, relative to the artifact. Harbor serves it from the page's own workspace, regardless of your current workspace. `asset list` reports the actual directory; edit assets there directly. Imported pages use the managed store instead of the workspace's asset directory.

## Configuration and storage

```bash
harbor config read                       # Show config path, data directory, database, and port
harbor config set data_dir ~/my-harbor
harbor config set port 8080
```

The default data directory is `~/.harbor`. A data directory is one library: its own `harbor.db`, its own `server.pid`, and its own server process. SQLite metadata and search live in `<data-dir>/harbor.db`; the served file lives at `<data-dir>/store/<workspace>/<slug>.<format>` (for example, `notes.markdown`). The workspace directory holds its own `assets/` files. Harbor keeps `harbor.toml` in `~/.config/harbor/` on Linux (or `$XDG_CONFIG_HOME/harbor/`), and each library records its running server in `<data-dir>/server.pid`, so `HARBOR_DATA_DIR` selects both the database and the server. `harbor stop` probes that record before signalling: a PID that is not this library's Harbor server is left alone.

## Migrations

```bash
harbor migrate status
harbor migrate up                        # Apply pending migrations
harbor migrate down                      # Roll back the most recent migration
harbor migrate up-to <version>
harbor migrate down-to <version>
```

## Agent skills

```bash
harbor skills check
harbor skills install                    # Choose from detected agent families
harbor skills install --all               # Install for all detected families
harbor skills install --project           # Install at project level
harbor skills install --agents-only       # Target .agents/skills only
harbor skills install --claude-only       # Target .claude/skills only
harbor skills uninstall                   # Choose installs to remove
harbor skills uninstall --all             # Remove all discovered installs
harbor skills uninstall --all --force     # Remove all without prompting
```

**Non-interactive:** a prompt refused for lack of a terminal exits `1` and names the flags to pass. Use `skills install --all` (or `--agents-only` / `--claude-only`, plus `--project` for the project copy) and `skills uninstall --all --force`. `--force` skips only the removal confirmation; `--all` selects what to remove. Any file write or removal failure exits `1` and names the family and path.

## Build and upgrade

```bash
harbor tailwind download                 # Install the CSS build tool at .bin/tailwindcss
harbor tailwind download --force          # Re-download even if already present
harbor tailwind download --version v4.3.1 # Request a specific Tailwind version
harbor build                             # Rebuild CSS, generate templ if installed, compile Go
harbor build --no-css                     # Compile Go using committed generated files
harbor version
harbor upgrade                            # Install the latest version with go install
harbor upgrade --no-skills                # Skip the skill-upgrade prompt
harbor upgrade --force                    # Reinstall even if already up to date
```

Run build commands from the repository root. See [Project setup](project-setup.md) for prerequisites, regeneration, and testing.
