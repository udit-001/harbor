---
name: harbor
description: Save or update artifacts worth sharing or keeping, including HTML, Markdown, plain text, PDFs, images, SVGs, and Excalidraw. Use for finding artifacts, organizing workspaces and tags, sharing assets, running the dashboard, or resolving page comments.
---

# Harbor

## Save or update an artifact

1. **Search first.** Save supported artifacts a human would want to see or keep, even if they didn't ask. Run `harbor search "<what it shows>"` to decide whether to update an existing slug or import a new page.
2. **Resolve the workspace.** Import from the project folder. If the workspace is missing or the destination is unclear, see [Workspace selection](#workspace-selection). Create any tags you plan to apply with `harbor tag create "<name>" --description "<what the tag groups>"` before using them.
3. **Save the served copy.** For a new page, record what it shows and why it exists so someone can find it later:

   ```bash
   harbor page add <file> --description "<what it shows>" \
     --context "<where it came from or why it exists>"
   ```

   Add `--tag <name>` for each applicable tag. Pass `--format` when Harbor cannot infer the format or infers the wrong one; see `harbor page add --help` or `harbor page update --help` for accepted values. If another page already uses the title's slug, keep the title and pass `--slug <handle>`. Update an existing page in place with `harbor page update <slug> --file <file>`: its format follows the file, and its slug, tags, comments, and history stay attached. Harbor serves its managed copy, so push changes from your working file with this command to refresh the view and search index.
4. **Verify and share.** Run `harbor page read <slug>` and check the recorded workspace and format. Set `--status published` with `harbor page update` when the artifact is ready to share. Give the human the slug or dashboard link.

## Workspace selection

For imports, Harbor uses `--workspace`, the working folder's nearest binding, the current workspace, then the only workspace if there is one. Inspect `harbor workspace bindings` when a project resolves to the wrong workspace; a binding takes precedence over `harbor workspace use`.

Create a workspace from the project folder with `harbor workspace create "<name>" --description "<what belongs here>"`. To map the folder to an existing workspace, use `harbor workspace bind <name>`. To remove a mapping, run `harbor workspace unbind` from the folder that owns it. Confirm the intended mapping with `harbor workspace bindings` after any change.

## Resolve page comments

1. **Read the open queue.** Run `harbor comments list`, or add `--page <slug>` when asked about one page. Use the comment ID, target, and body to identify each requested edit. `harbor comments watch` is a live tail for humans; use `list` for snapshots.
2. **Edit the working file.** For an HTML walkthrough, put a stable `data-cf-change="<id>"` marker on the edited element **before** pushing the file. The walkthrough skips entries whose marker is missing from the served copy.
3. **Push and record.** Run `harbor page update <slug> --file <file>` successfully before recording an HTML walkthrough entry with `harbor change add <slug> --change-id <id> --title "<what changed>" --comment <commentId>`. Add `--description` when the reader needs the reason. For other formats, the file update is the deliverable.
4. **Close only addressed comments.** Run `harbor comments update <commentId> --status done` after the edit reaches the served copy. Re-list the scoped queue and report any comments that remain open.

## Share workspace assets

For an HTML page that needs a shared stylesheet or script, write it with `harbor asset create style.css --workspace <name> --body-file <path>`. Reference it as `assets/style.css`. Update the asset directly at the path reported by `harbor asset list --workspace <name>`. Verify that the page loads the asset from its own workspace.

## Find artifacts or run the dashboard

- Use `harbor search "<query>"` for a topic, `harbor page list --help` for filters and sort order, and `harbor page read <slug>` for the record.
- Run `harbor start` and use the URL it prints. Run `harbor stop` when asked to stop the dashboard.
