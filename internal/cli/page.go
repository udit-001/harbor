package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/artifacts"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/extract"
	"github.com/udit-001/harbor/internal/pages"
	"github.com/udit-001/harbor/internal/serverid"
)

// Managed-store layout and the stage→commit invariant live in
// internal/artifacts. The order those file steps run in, against the database,
// lives in internal/pages — the one module both `page add` and `page update`
// write through.

var pageCmd = &cobra.Command{
	Use:   "page",
	Short: "Manage library pages",
	Args:  cobra.NoArgs,
	RunE:  runShowHelp,
	Long: `Manage harbor pages — the standalone artifacts the agent produces and imports.

A page holds one artifact: an HTML page, Markdown, plain text, PDF, SVG, image,
or Excalidraw drawing. Importing copies the source into the managed store, safe
from temp-file wipes and out of project folders. A page carries searchable
provenance (description/context), belongs to exactly one workspace, and has a
status (draft/published/archived).

Example:
  harbor page add dashboard.html --workspace income-tracker \
      --tag finance --description "monthly totals chart" \
      --context "built from /api/reports; prototype v2"`,
}

func pageWriteError(err error) error {
	var noText *extract.NoTextError
	if errors.As(err, &noText) {
		return fmt.Errorf("%s — refusing to write a page with an empty body\n  The bytes do not match --format %s, or they carry no text under it; a page with an empty body cannot be found by search.\n  fix: pass the format the bytes are actually in (%s), or drop --format to let Harbor infer or keep the current format",
			noText.Error(), noText.Format, formatChoices())
	}
	var taken *db.SlugTakenError
	if errors.As(err, &taken) {
		where := "already exists"
		if taken.Workspace != "" {
			where = fmt.Sprintf("already exists in workspace %q", taken.Workspace)
		}
		return fmt.Errorf("page %q %s\n  update that page:  harbor page update %s --file <path>\n  or keep this title and import with a distinct slug:  harbor page add <source> --slug <new-slug>",
			taken.Slug, where, taken.Slug)
	}
	return err
}

var pageAddCmd = &cobra.Command{
	Use:   "add <source>",
	Short: "Import an artifact into the managed store",
	Long: `Import a page: copy <source> (any supported artifact format) into the managed
store under its workspace, record its provenance (origin path, description,
context, tags), and index its body text. The format is inferred from the file
extension; pass --format when inference chooses the wrong one.

The workspace must already exist — page add fails fast rather than auto-creating
a typo workspace. It resolves through --workspace, the folder binding, the
current workspace, or the only workspace.

The title is display text. The slug is the library-wide handle used in URLs and
commands. If the title's derived slug is already taken, pass --slug with a
distinct handle instead of changing the title.

A --format that differs from the format Harbor infers is refused when it
extracts no text from the file's bytes: the page would import with an empty
body and no searchable content. Images are the exception; they carry no text.
Omit --format when the extension already names the right format.

Examples:
  harbor page add dashboard.html --workspace income-tracker --description "totals chart"
  harbor page add report.html --workspace finance --title "Q3 Report" --tag report --tag finance
  harbor page add overview.html --workspace finance --slug finance-overview
  harbor page add diagram.png --description "system overview"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		source := args[0]

		// Workspace resolution: explicit --workspace wins; otherwise the
		// folder binding (walk up from cwd), then current, then single.
		// resolveWorkspace's error teaches the fix when nothing resolves.
		workspaceName, _ := cmd.Flags().GetString("workspace")
		wsStore, err := resolveWorkspace(s, workspaceName)
		if err != nil {
			return err
		}
		wsRow := wsStore.Workspace()
		workspaceName = wsRow.Name // resolved: flag, binding, current, or single

		title, _ := cmd.Flags().GetString("title")
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
		}
		slug, _ := cmd.Flags().GetString("slug")

		formatFlag, _ := cmd.Flags().GetString("format")
		if formatFlag != "" && !extract.ValidArtifactFormat(formatFlag) {
			return fmt.Errorf("invalid --format %q\n  Valid: %s", formatFlag, formatChoices())
		}
		format := extract.ArtifactFormat(source, formatFlag)
		if !extract.ValidArtifactFormat(format) {
			return formatInferenceError(source)
		}

		data, err := os.ReadFile(source)
		if err != nil {
			return formatError("failed to read source file", err)
		}

		description, _ := cmd.Flags().GetString("description")
		context, _ := cmd.Flags().GetString("context")
		var tags []string
		if cmd.Flags().Changed("tag") {
			tags, _ = cmd.Flags().GetStringArray("tag")
		}

		page, err := pages.NewWriter(s, serverid.DataDir()).Create(pages.Create{
			Workspace:   wsRow,
			Slug:        slug,
			Title:       title,
			Description: description,
			Context:     context,
			Source:      source,
			Format:      format,
			Data:        data,
			Tags:        tags,
		})
		if err != nil {
			return pageWriteError(err)
		}
		notifyPage(workspaceName, page.Slug)
		managedPath := artifacts.Path(serverid.DataDir(), workspaceName, page.Slug, page.Format)

		if jsonEnabled(cmd) {
			return printPageJSON(s, page)
		}
		fmt.Println()
		fmt.Printf("  ✓ Page imported: %s\n", page.Slug)
		fmt.Printf("    Where: %s\n", managedPath)
		if description == "" {
			fmt.Println()
			fmt.Println("  ⚠ No description set — pages without a description are hard to find later.")
			fmt.Println("    Run:  harbor page update " + page.Slug + " --description \"what it shows\"")
			fmt.Println()
		}
		fmt.Println()
		return nil
	},
}

var pageListCmd = &cobra.Command{
	Use:   "list",
	Short: "List library pages",
	Long: `List library pages. Filter with --workspace, --tag, --status, --format,
or --search; order with --sort and --dir.

Examples:
  harbor page list --format markdown --sort created --json
  harbor page list --workspace income-tracker --status published
  harbor page list --search "totals chart"`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		status, _ := cmd.Flags().GetString("status")
		if err := validatePageStatus(status); err != nil {
			return err
		}
		workspace, _ := cmd.Flags().GetString("workspace")
		tag, _ := cmd.Flags().GetString("tag")
		search, _ := cmd.Flags().GetString("search")
		format, _ := cmd.Flags().GetString("format")
		sortFlag, _ := cmd.Flags().GetString("sort")
		dirFlag, _ := cmd.Flags().GetString("dir")
		if err := validatePageListFlags(format, sortFlag, dirFlag); err != nil {
			return err
		}
		sortKey, dir := db.NormalizePageSort(sortFlag, dirFlag)

		pages, err := s.ListPages(db.PageFilter{
			Status: status, WorkspaceSlug: workspace, TagName: tag,
			Format: format, Query: search, Sort: sortKey, Dir: dir,
		})
		if err != nil {
			return formatError("failed to list pages", err)
		}

		if jsonEnabled(cmd) {
			return printPagesJSON(s, pages)
		}
		return printPagesTable(s, pages, sortKey)
	},
}

var pageReadCmd = &cobra.Command{
	Use:   "read <slug>",
	Short: "Show a page's record",
	Long: `Read one page's metadata, tags, and origin by its stable slug.

Examples:
  harbor page read monthly-totals`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		slug := args[0]
		page, err := s.PageBySlug(slug)
		if err != nil {
			return err
		}
		tags, err := s.TagsForPage(slug)
		if err != nil {
			return formatError("failed to read page tags", err)
		}

		if jsonEnabled(cmd) {
			return printPageJSON(s, page, tags...)
		}
		printPageDetail(s, page, tags)
		return nil
	},
}

var pageUpdateCmd = &cobra.Command{
	Use:   "update <slug>",
	Short: "Update a page in place",
	Long: `Update a page by stable slug (find-then-update). The slug never changes,
and tags, comments, and change history stay attached. Use --title to rename,
--description/--context to refresh provenance, --status to change readiness
(draft/published/archived), and repeat --tag to replace the full tag set.

Pass --file <path> to replace the page's content. The page's format is inferred
from the file; pass --format to override inference or to change the format of
the stored bytes without a new file. The new file is copied into the managed
store, its body text is re-indexed, and the old managed file is removed after
the update commits. A --format that changes the format and extracts no text
from the bytes is refused, so reclassification cannot empty the page's
searchable body. Images are the exception; they carry no text.

Examples:
  harbor page update monthly-totals --description "revised chart"
  harbor page update monthly-totals --status published
  harbor page update monthly-totals --tag finance --tag chart
  harbor page update monthly-totals --file /tmp/revised.md
  harbor page update monthly-totals --file /tmp/data --format markdown
  harbor page update monthly-totals --format markdown
  harbor page update monthly-totals --file /tmp/new.html --status published`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		slug := args[0]

		page, err := s.PageBySlug(slug)
		if err != nil {
			return err
		}

		var title, description, context, status *string
		if v, _ := cmd.Flags().GetString("title"); v != "" {
			title = &v
		}
		if v, _ := cmd.Flags().GetString("description"); v != "" {
			description = &v
		}
		if v, _ := cmd.Flags().GetString("context"); v != "" {
			context = &v
		}
		if v, _ := cmd.Flags().GetString("status"); v != "" {
			if err := validatePageStatus(v); err != nil {
				return err
			}
			status = &v
		}
		var tags *[]string
		if cmd.Flags().Changed("tag") {
			ts, _ := cmd.Flags().GetStringArray("tag")
			tags = &ts
		}

		filePath, _ := cmd.Flags().GetString("file")
		formatFlag, _ := cmd.Flags().GetString("format")
		if formatFlag != "" && !extract.ValidArtifactFormat(formatFlag) {
			return fmt.Errorf("invalid --format %q\n  Valid: %s", formatFlag, formatChoices())
		}

		if filePath == "" && formatFlag == "" && title == nil && description == nil && context == nil && status == nil && tags == nil {
			return fmt.Errorf("nothing to update — pass --title, --description, --context, --status, --tag, --file, or --format\n  harbor page update %q --description ...", slug)
		}

		// The managed file is the content harbor serves; resolve its workspace
		// before touching the store so failures surface loudly.
		ws, err := s.GetWorkspace(page.WorkspaceID)
		if err != nil {
			return formatError("failed to resolve page workspace", err)
		}

		// Content is the one thing that makes an edit reach the human; the
		// writer stages it, indexes it, and publishes it last.
		var content *pages.Content
		var format *string
		if filePath != "" {
			data, rerr := os.ReadFile(filePath)
			if rerr != nil {
				return formatError("failed to read --file", rerr)
			}
			if strings.TrimSpace(string(data)) == "" {
				return fmt.Errorf("--file %q is empty or blank — refusing to blank the page", filePath)
			}
			resolved := extract.ArtifactFormat(filePath, formatFlag)
			if !extract.ValidArtifactFormat(resolved) {
				return formatInferenceError(filePath)
			}
			format = &resolved
			content = &pages.Content{Source: filePath, Data: data}
		} else if formatFlag != "" {
			format = &formatFlag
		}

		updated, err := pages.NewWriter(s, serverid.DataDir()).Update(pages.Update{
			Slug:        slug,
			Title:       title,
			Description: description,
			Context:     context,
			Status:      status,
			Format:      format,
			Tags:        tags,
			Content:     content,
		})
		if err != nil {
			return pageWriteError(err)
		}
		notifyPage(ws.Name, updated.Slug)

		if jsonEnabled(cmd) {
			return printPageJSON(s, updated)
		}
		fmt.Println()
		fmt.Printf("  ✓ Page updated: %s\n", updated.Slug)
		fmt.Println()
		return nil
	},
}

var pageDeleteCmd = &cobra.Command{
	Use:   "delete <slug>",
	Short: "Remove a page permanently",
	Long: `Permanently delete a page, its tag associations, and its managed artifact file.

Examples:
  harbor page delete monthly-totals`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		slug := args[0]

		page, err := s.PageBySlug(slug)
		if err != nil {
			return err
		}
		ws, err := s.GetWorkspace(page.WorkspaceID)
		if err != nil {
			return formatError("failed to resolve page workspace", err)
		}

		if err := s.DeletePage(slug); err != nil {
			return formatError("failed to delete page", err)
		}
		_ = os.Remove(artifacts.Path(serverid.DataDir(), ws.Name, slug, page.Format)) // best-effort file cleanup
		notifyPage(ws.Name, slug)

		if jsonEnabled(cmd) {
			printJSON(map[string]any{"slug": slug, "deleted": true})
			return nil
		}
		fmt.Println()
		fmt.Printf("  ✓ Page deleted: %s\n", slug)
		fmt.Println()
		return nil
	},
}

// formatChoices renders the closed artifact-format vocabulary. Flag help,
// validation errors, and format inference failures share it so the accepted
// list cannot drift from extract.
func formatChoices() string {
	return strings.Join(extract.AllArtifactFormats, ", ")
}

func formatInferenceError(source string) error {
	return fmt.Errorf("cannot determine format of %q\n  Supported: %s\n  Pass --format <format>", source, formatChoices())
}

// pageSortChoices renders the accepted --sort keys. A key whose label differs
// from its name carries the label so "feedback" reads as its meaning.
func pageSortChoices() string {
	parts := make([]string, len(db.PageSortOptions))
	for i, o := range db.PageSortOptions {
		parts[i] = o.Key
		if !strings.EqualFold(o.Label, o.Key) {
			parts[i] += " (" + o.Label + ")"
		}
	}
	return strings.Join(parts, ", ")
}

// pageSortDirDefault names the omitted --dir outcome from the options'
// natural directions.
func pageSortDirDefault() string {
	var asc []string
	for _, o := range db.PageSortOptions {
		if o.Dir == db.PageSortAsc {
			asc = append(asc, o.Key)
		}
	}
	if len(asc) == 0 {
		return db.PageSortDesc
	}
	return strings.Join(asc, ", ") + " asc, others desc"
}

func pageStatusChoices() string {
	return strings.Join(db.AllPageStatuses, ", ")
}

func validatePageStatus(status string) error {
	if status != "" && !db.ValidPageStatus(status) {
		return fmt.Errorf("invalid --status %q\n  Valid: %s", status, pageStatusChoices())
	}
	return nil
}

// validatePageListFlags rejects values outside the domain vocabulary at the
// CLI boundary. Unlike the dashboard URL, which normalizes unknown values for
// old links, the caller here is an agent: a typo must not silently become "all
// formats" or the default order.
func validatePageListFlags(format, sortKey, dir string) error {
	if format != "" && !extract.ValidArtifactFormat(format) {
		return fmt.Errorf("invalid --format %q\n  Valid: %s", format, formatChoices())
	}
	return validatePageSortDir(sortKey, dir)
}

func validatePageSortDir(sortKey, dir string) error {
	if sortKey != "" {
		ok := false
		for _, o := range db.PageSortOptions {
			if o.Key == sortKey {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("invalid --sort %q\n  Valid: %s", sortKey, pageSortChoices())
		}
	}
	if dir != "" && dir != db.PageSortAsc && dir != db.PageSortDesc {
		return fmt.Errorf("invalid --dir %q\n  Valid: %s, %s", dir, db.PageSortAsc, db.PageSortDesc)
	}
	return nil
}

func init() {
	rootCmd.AddCommand(pageCmd)
	pageCmd.AddCommand(pageAddCmd)
	pageCmd.AddCommand(pageListCmd)
	pageCmd.AddCommand(pageReadCmd)
	pageCmd.AddCommand(pageUpdateCmd)
	pageCmd.AddCommand(pageDeleteCmd)
	addWorkspaceFlag(pageAddCmd, "Workspace name (default: folder binding, current, or only workspace)")
	pageAddCmd.Flags().String("format", "", "Artifact format override: "+formatChoices()+" (default: inferred from the source file)")
	pageAddCmd.Flags().String("title", "", "Page title, display text (default: the source filename)")
	pageAddCmd.Flags().String("slug", "", "Page handle, unique across the library (default: slugified title)")
	pageAddCmd.Flags().String("description", "", "What the page shows (reader summary)")
	pageAddCmd.Flags().String("context", "", "Where it came from / why it exists (provenance)")
	pageAddCmd.Flags().StringArray("tag", nil, "Attach a tag (repeatable; tags must already exist)")
	pageListCmd.Flags().String("status", "", "Filter by status: "+pageStatusChoices())
	addWorkspaceFlag(pageListCmd, "Filter by workspace name")
	pageListCmd.Flags().String("tag", "", "Filter by tag name")
	pageListCmd.Flags().String("format", "", "Filter by artifact format: "+formatChoices())
	pageListCmd.Flags().String("sort", "", "Sort by: "+pageSortChoices()+"; default: "+db.PageSortUpdated)
	pageListCmd.Flags().String("dir", "", "Sort direction: "+db.PageSortAsc+", "+db.PageSortDesc+" (default: "+pageSortDirDefault()+")")
	pageListCmd.Flags().String("search", "", "Full-text search across title, description, context, body, and tag descriptions")
	pageUpdateCmd.Flags().String("title", "", "Replace the page title (slug stays stable)")
	pageUpdateCmd.Flags().String("description", "", "Replace the page description")
	pageUpdateCmd.Flags().String("context", "", "Replace the page context")
	pageUpdateCmd.Flags().String("status", "", "Set status: "+pageStatusChoices())
	pageUpdateCmd.Flags().StringArray("tag", nil, "Replace the full tag set (repeatable)")
	pageUpdateCmd.Flags().String("file", "", "Replace the page content; the file may change the page's format")
	pageUpdateCmd.Flags().String("format", "", "Artifact format for the result: "+formatChoices()+" (default: inferred from --file, else the current format)")
}

func printPagesJSON(s *db.Store, pages []db.Page) error {
	open, err := s.OpenCommentCounts()
	if err != nil {
		return formatError("failed to read open comments", err)
	}
	out := make([]map[string]any, 0, len(pages))
	for _, p := range pages {
		tags, err := s.TagsForPage(p.Slug)
		if err != nil {
			return formatError("failed to read page tags", err)
		}
		ws, _ := s.GetWorkspace(p.WorkspaceID)
		out = append(out, pageMap(p, ws.Name, tags, open[p.Slug]))
	}
	printJSON(out)
	return nil
}

func printPageJSON(s *db.Store, page db.Page, tags ...db.Tag) error {
	ws, _ := s.GetWorkspace(page.WorkspaceID)
	if len(tags) == 0 {
		var err error
		tags, err = s.TagsForPage(page.Slug)
		if err != nil {
			return formatError("failed to read page tags", err)
		}
	}
	open, err := s.OpenCommentCounts()
	if err != nil {
		return formatError("failed to read open comments", err)
	}
	printJSON(pageMap(page, ws.Name, tags, open[page.Slug]))
	return nil
}

func pageMap(p db.Page, workspace string, tags []db.Tag, openComments int) map[string]any {
	return map[string]any{
		"slug":         p.Slug,
		"managedPath":  artifacts.Path(serverid.DataDir(), workspace, p.Slug, p.Format),
		"title":        p.Title,
		"workspace":    workspace,
		"format":       p.Format,
		"status":       p.Status,
		"tags":         tagNames(tags),
		"description":  p.Description,
		"context":      p.Context,
		"originPath":   p.OriginPath,
		"updatedAt":    p.UpdatedAt,
		"createdAt":    p.CreatedAt,
		"openComments": openComments,
	}
}

func printPagesTable(s *db.Store, pages []db.Page, sortKey string) error {
	if len(pages) == 0 {
		fmt.Println()
		fmt.Println("  No pages found. Import one with:")
		fmt.Println()
		fmt.Println("    harbor page add <file> --workspace <name> --description \"what it shows\"")
		fmt.Println()
		return nil
	}
	showOpen := sortKey == db.PageSortFeedback
	var open map[string]int
	if showOpen {
		var err error
		open, err = s.OpenCommentCounts()
		if err != nil {
			return formatError("failed to read open comments", err)
		}
	}
	dateHeader := "UPDATED"
	if sortKey == db.PageSortCreated {
		dateHeader = "CREATED"
	}
	header := []string{"SLUG", "TITLE", "WORKSPACE", "FORMAT", "STATUS", "TAGS"}
	if showOpen {
		header = append(header, "OPEN")
	}
	header = append(header, dateHeader)

	rows := make([][]string, 0, len(pages))
	for _, p := range pages {
		tags, err := s.TagsForPage(p.Slug)
		if err != nil {
			return formatError("failed to read page tags", err)
		}
		ws, _ := s.GetWorkspace(p.WorkspaceID)
		row := []string{
			p.Slug,
			strings.ReplaceAll(p.Title, "\n", " "),
			ws.Name,
			p.Format,
			p.Status,
			"[" + strings.Join(tagNames(tags), ", ") + "]",
		}
		if showOpen {
			row = append(row, strconv.Itoa(open[p.Slug]))
		}
		date := p.UpdatedAt
		if sortKey == db.PageSortCreated {
			date = p.CreatedAt
		}
		rows = append(rows, append(row, formatDateShort(date)))
	}
	fmt.Println()
	fmt.Print(formatTable(header, rows))
	fmt.Println()
	return nil
}

func printPageDetail(s *db.Store, page db.Page, tags []db.Tag) {
	ws, _ := s.GetWorkspace(page.WorkspaceID)
	names := tagNames(tags)
	fmt.Println()
	fmt.Printf("  %s  [%s]  (%s)  [%s]\n", page.Title, page.Status, ws.Name, page.Format)
	if len(names) > 0 {
		fmt.Printf("  tags: %s\n", strings.Join(names, ", "))
	}
	fmt.Printf("  slug: %s\n", page.Slug)
	if page.Description != "" {
		fmt.Printf("  description: %s\n", page.Description)
	}
	if page.Context != "" {
		fmt.Printf("  context: %s\n", page.Context)
	}
	if page.OriginPath != "" {
		fmt.Printf("  origin: %s\n", page.OriginPath)
	}
	fmt.Printf("  updated: %s\n", formatDateShort(page.UpdatedAt))
	fmt.Println()
	if page.BodyText != "" {
		excerpt := page.BodyText
		if len(excerpt) > 600 {
			excerpt = excerpt[:600] + "…"
		}
		lines := strings.Split(excerpt, "\n")
		for _, ln := range lines {
			if strings.TrimSpace(ln) != "" {
				fmt.Println("  " + strings.TrimSpace(ln))
			}
		}
		fmt.Println()
	}
}
