# Harbor CLI reference

Use `harbor <command> --help` for flags and accepted values. Most commands accept `--json`. For agent workflows (save an artifact, resolve comments, share assets), see the [bundled Harbor skill](../internal/skills/harbor/SKILL.md). For builds or releases, see [Project setup](project-setup.md).

## Start, install, or navigate the dashboard

```bash
harbor init
harbor start
harbor stop
```

Open the URL printed by `harbor start`. If Harbor is already running, `start` reuses it. `--no-open` prints the URL without opening a browser; `--foreground` keeps the server attached to the terminal. `harbor init` preserves an existing database; `--force` recreates it.

**Install:** Open the Library in Chrome and use the browser's **Install Harbor** option. Keep the same host and port: the installed app belongs to that browser origin. Harbor defaults to port `9090` and uses a fixed port rather than picking another one when it is busy. Set it with `harbor config set port <port>` or override it for a start with `--port`. The app still needs `harbor start`; if it opens to the stopped screen, it reloads when Harbor returns at the same URL.

**Navigate:** `harbor nav /page/<slug>` sends an event to the open dashboard. Exit `1` means Harbor is not running or could not be reached; exit `2` means there were no subscribers. For Library search, press `/` to focus the search box.

## Resolve or repair a workspace

Workspace-scoped commands such as `page add` resolve an explicit `--workspace` first, then the nearest bound folder, the current workspace, and finally the only workspace if there is one. A binding applies to its folder and descendants; the deepest match wins.

| Task | Command |
| --- | --- |
| Create a workspace and bind the current project folder | `harbor workspace create <name>` |
| Bind the current folder to an existing workspace | `harbor workspace bind <name>` |
| Inspect the governing binding (`*`) | `harbor workspace bindings` |
| Set the fallback workspace | `harbor workspace use <name>` |
| Remove the current folder's own binding | `harbor workspace unbind` |

**Moved project:** Bind the new folder, remove the old mapping with `harbor workspace unbind --dir <old-path>`, then run `harbor workspace bindings` from the new folder. `unbind` acts on the exact path, so it won't remove a binding inherited from a parent.

## Import, revise, or download a page

A page holds one artifact: HTML, Markdown, plain text, PDF, SVG, an image, or an Excalidraw drawing. Import into an existing workspace; Harbor copies the file and indexes the text it can extract. Use `--format` when inference chooses the wrong format. Create tags before applying them; `harbor tag create <name> --description <purpose>` records what the tag groups.

```bash
harbor page add notes.md --description "Experiment results"
harbor page read <slug> --json
harbor page update <slug> --file revised.md
```

**Served copy:** `page read --json` reports `managedPath`. Revise the working file, then push it with `page update --file`. The replacement must match the page's format; Harbor replaces the served copy and refreshes its search index. Without `--file`, `page update` changes metadata only. `page update --tag` replaces the full tag set; repeat it for each tag to keep. Set status to `draft`, `published`, or `archived` with `--status`.

**Download:** Open the page and click **Download artifact** beside **Pop out**. It saves the original stored bytes with a usable filename, without comments, walkthrough records, or workspace assets. Use it for an attachment; **Pop out** opens the raw file at a local URL. HTML or SVG that references separate assets may look different away from Harbor.

## Find a page or repair its index

Use `harbor search "<query>"` for full-text search across page metadata, extracted body text, and tags. Use `harbor page list --help` for inventory filters. If body text is missing, run `harbor search --rebuild-index`; add `--force` to clear and rebuild existing body text too.

## Read feedback or record a walkthrough

Use `harbor comments list --page <slug>` for the open queue on one page or omit `--page` for all open comments. Use `--status` for other states and `harbor comments watch` to follow new comments. The browser writes feedback to the database; the artifact file stays unchanged. HTML supports text and element anchors, SVG and Excalidraw support element anchors, and every format supports whole-page feedback.

**Walkthrough:** Put `data-cf-change="<id>"` on the edited HTML element before pushing the served copy. Record the entry with `harbor change add <slug> --change-id <id> --title "<what changed>" --comment <comment-id>`. The dashboard skips entries whose markers are missing. For the edit, record, and close sequence, follow [Resolve page comments](../internal/skills/harbor/SKILL.md#resolve-page-comments).

## Share a workspace asset

```bash
harbor asset create report.css --body-file ./report.css
harbor asset list
```

Reference the file as `assets/report.css`, relative to the artifact. Harbor serves it from the page's own workspace, regardless of your current workspace. `asset list` reports the actual directory; edit assets there directly. Imported pages use the managed store instead of the workspace's asset directory.

## Inspect configuration or maintain data

| Task | Start here |
| --- | --- |
| Locate the config, database, or port | `harbor config read` |
| Change the data directory or port | `harbor config set --help` |
| Inspect or manage database migrations | `harbor migrate --help` |
| Check, install, or uninstall bundled agent skills | `harbor skills --help` |
| Check or upgrade the installed binary | `harbor version` / `harbor upgrade --help` |
