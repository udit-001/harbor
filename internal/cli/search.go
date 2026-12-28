package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
	"github.com/udit-001/harbor/internal/pages"
	"github.com/udit-001/harbor/internal/serverid"
)

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Search library pages",
	Long: `Full-text search across library pages: title, description, context, body
text, and the names/descriptions of attached tags.

Search is broad — it indexes everything a page "was for" — so a future agent
session can find a page by describing it. Narrow results with --workspace,
--status, or --tag.

Results rank by relevance (FTS5 BM25) by default. Override the order with
--sort and --dir, which accept the same values as "harbor page list".

Page text is derived from the stored file, and search re-derives any page whose
text came from an older derivation before it answers, so an improved extractor
reaches pages that already exist. --rebuild-index runs that repair on demand;
--force re-derives the whole library. Neither throws text away: a page whose
file cannot be read keeps the text it had.

Examples:
  harbor search "income tracker dashboard"
  harbor search "chart" --workspace income-tracker --status published
  harbor search "chart" --sort updated
  harbor search "chart" --sort title --dir desc
  harbor search --rebuild-index
  harbor search --rebuild-index --force`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)

		rebuild, _ := cmd.Flags().GetBool("rebuild-index")
		if rebuild {
			return runRebuildIndex(cmd, s)
		}
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return fmt.Errorf("a search query is required (or pass --rebuild-index to rebuild)\n  harbor search \"<query>\"")
		}

		status, _ := cmd.Flags().GetString("status")
		if err := validatePageStatus(status); err != nil {
			return err
		}
		sortFlag, _ := cmd.Flags().GetString("sort")
		dirFlag, _ := cmd.Flags().GetString("dir")
		if err := validatePageSortDir(sortFlag, dirFlag); err != nil {
			return err
		}
		if sortFlag == "" && dirFlag != "" {
			return fmt.Errorf("--dir requires --sort when searching (default order is relevance)")
		}

		// The index this command reads is derived text. If it was produced by an
		// older derivation, re-derive what is behind before answering, so a
		// search never reports missing pages that a repair would find.
		if repair, err := pages.NewWriter(s, serverid.DataDir()).RepairIndex(); err != nil {
			return formatError("failed to reindex pages", err)
		} else if repair.Reindexed() > 0 {
			fmt.Fprintf(os.Stderr, "  reindexed %d page(s)\n", repair.Reindexed())
		}

		filter := db.PageFilter{Query: args[0], Sort: db.PageSortRelevance}
		filter.Status = status
		filter.WorkspaceSlug, _ = cmd.Flags().GetString("workspace")
		filter.TagName, _ = cmd.Flags().GetString("tag")
		if sortFlag != "" {
			filter.Sort, filter.Dir = db.NormalizePageSort(sortFlag, dirFlag)
		}

		pages, err := s.ListPages(filter)
		if err != nil {
			return formatError("search failed", err)
		}

		if jsonEnabled(cmd) {
			return printPagesJSON(s, pages)
		}

		if len(pages) == 0 {
			fmt.Println()
			fmt.Printf("  No results for %q.\n", args[0])
			fmt.Println()
			return nil
		}

		fmt.Println()
		fmt.Printf("  Results for %q:\n\n", args[0])

		rows := make([][]string, 0, len(pages))
		for _, p := range pages {
			ws, _ := s.GetWorkspace(p.WorkspaceID)
			rows = append(rows, []string{p.Slug, truncate(p.Title, 40), ws.Name, p.Status})
		}
		fmt.Println(formatTable([]string{"Slug", "Title", "Workspace", "Status"}, rows))
		fmt.Println()
		return nil
	},
}

// runRebuildIndex repairs pages whose index text came from an older
// derivation. --force moves every page behind the current derivation first, so
// the whole library is re-derived; nothing is thrown away, a page whose file
// cannot be re-read keeps its text.
func runRebuildIndex(cmd *cobra.Command, s *db.Store) error {
	force, _ := cmd.Flags().GetBool("force")
	if force {
		if err := s.MarkAllPagesBehindIndex(); err != nil {
			return formatError("failed to mark pages for reindex", err)
		}
	}

	repair, err := pages.NewWriter(s, serverid.DataDir()).RepairIndex()
	if err != nil {
		return formatError("failed to reindex pages", err)
	}

	if jsonEnabled(cmd) {
		type result struct {
			Slug      string `json:"slug"`
			Indexed   bool   `json:"indexed"`
			Reason    string `json:"reason,omitempty"`
			BodyChars int    `json:"bodyChars,omitempty"`
		}
		results := make([]result, 0, len(repair.Pages))
		for _, p := range repair.Pages {
			r := result{Slug: p.Slug, Indexed: p.Err == nil, BodyChars: p.Chars}
			if p.Err != nil {
				r.Reason = "reindex failed"
				if errors.Is(p.Err, fs.ErrNotExist) {
					r.Reason = "no managed file"
				}
			}
			results = append(results, r)
		}
		printJSON(map[string]any{"indexed": repair.Reindexed(), "skipped": repair.Skipped(), "pages": results})
		return nil
	}

	fmt.Println()
	fmt.Printf("  Reindexed %d page(s); skipped %d.\n", repair.Reindexed(), repair.Skipped())
	for _, p := range repair.Pages {
		if p.Err != nil {
			fmt.Printf("    %s: %v\n", p.Slug, p.Err)
		}
	}
	fmt.Println()
	return nil
}

func init() {
	rootCmd.AddCommand(searchCmd)
	searchCmd.Flags().Bool("rebuild-index", false, "Re-derive page text that came from an older extraction")
	searchCmd.Flags().Bool("force", false, "With --rebuild-index: re-derive the whole library")
	searchCmd.Flags().String("status", "", "Filter by status: "+pageStatusChoices())
	searchCmd.Flags().String("workspace", "", "Filter by workspace name")
	searchCmd.Flags().String("tag", "", "Filter by tag name")
	searchCmd.Flags().String("sort", "", "Override relevance ranking with: "+pageSortChoices())
	searchCmd.Flags().String("dir", "", "Sort direction with --sort: "+db.PageSortAsc+", "+db.PageSortDesc+" (default: "+pageSortDirDefault()+")")
}
