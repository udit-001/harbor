# Harbor

A local library for the dashboards, reports, diagrams, and drawings your coding
agent builds. Import HTML, Markdown, PDFs, SVGs, images, and Excalidraw files
once, search them full-text, and open them in a dashboard on your machine.

```bash
go install github.com/udit-001/harbor/cmd/harbor@latest

harbor init                            # config + database in ~/.harbor
harbor workspace create "Payroll App"  # group related pages
harbor page add dashboard.html \
  --workspace "Payroll App" \
  --description "monthly totals chart" \
  --tag finance
harbor start                           # dashboard on :9090
```

## Features

- **Keep.** store HTML, Markdown, plain text, PDF, SVG, image, and Excalidraw
  files byte-for-byte in a managed library.
- **Find.** full-text search over titles, descriptions, tags, and extracted
  body text; narrow by workspace, status, or tag, or sort by updated or title.
- **Read.** view each page in a container or full-screen layout, with light
  and dark themes and a browser-installed app.
- **Comment.** select text or an element in a page and leave anchored feedback;
  read it back with `harbor comments list` or `harbor comments watch`.
- **Review.** record a what-changed walkthrough with `harbor change add` and
  replay it on the page.
- **Organize.** group pages into workspaces bound to project folders, tag
  across workspaces, and serve workspace assets beside each page.
- **Wire up your agent.** `harbor skills install` adds the bundled Harbor skill
  to Claude Code and other agent setups.

## Dashboard

`harbor start` serves the dashboard locally:

- **Library.** search box, workspace and tag sidebar, status filters, file-type
  filter, and sort; filters stay in the URL.
- **Page view.** container or full-screen mode, prev/next within the current
  set, pop-out, and download of the stored file.
- **Comments and walkthrough.** anchored feedback and recorded change steps
  overlay the page in the same view.
- **Theme.** light and dark, persisted per browser.

## Commands

```
harbor page        # add / list / read / update / delete pages
harbor workspace   # create / list / rename / delete workspaces, bind folders
harbor comments    # list / watch / update anchored feedback
harbor change      # record and list what-changed walkthrough entries
harbor tag         # create / update / list / delete tags
harbor asset       # create and list workspace assets
harbor search      # full-text search across pages
harbor config      # read / set configuration
harbor start|stop  # run the web dashboard
harbor nav         # point the open dashboard at a URL
harbor skills      # install / uninstall the agent skill
harbor upgrade     # self-update
```

Full reference: [docs/cli-reference.md](docs/cli-reference.md)

## Data

Everything stays on your machine. SQLite at `~/.harbor/harbor.db`, stored pages
under `~/.harbor/store/`, workspace assets in their workspace folders. No
account and nothing uploaded.

## Contributing

Setup, architecture, and the release ritual live in
[docs/project-setup.md](docs/project-setup.md).
