package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/udit-001/harbor/internal/db"
)

var tagCmd = &cobra.Command{
	Use:   "tag",
	Short: "Manage page tags",
	Args:  cobra.NoArgs,
	RunE:  runShowHelp,
	Long: `Manage the library's tags. A tag is a name plus a description — the
description is the semantic payload (it powers tag-based search and lets an
agent tell one tag from another), so give every tag a real description.

Create a tag before attaching it to a page.

Examples:
  harbor tag list
  harbor tag create "finance" --description "Quarterly reports and budget work"
  harbor tag update "finance" --name "finance-reports"
  harbor tag update "finance" --description "Reporting and financial planning"
  harbor tag delete "finance"`,
}

var tagListCmd = &cobra.Command{
	Use:   "list",
	Short: "List library tags",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		tags, err := s.ListTags()
		if err != nil {
			return formatError("failed to list tags", err)
		}
		if jsonEnabled(cmd) {
			return printTagsJSON(tags)
		}
		return printTagsTable(tags)
	},
}

var tagCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a tag",
	Long: `Create a new tag with a semantic description. Fails if the tag already
exists — change an existing tag's description with 'tag update'.

The description is the tag's semantic payload: it powers tag search and lets an
agent tell one tag from another.

Examples:
  harbor tag create "finance" --description "Quarterly reports and budget work"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		name := args[0]
		desc, _ := cmd.Flags().GetString("description")

		tag, err := s.CreateTag(name, desc)
		if err != nil {
			return formatError("failed to create tag", err)
		}
		if jsonEnabled(cmd) {
			printJSON(tag)
			return nil
		}
		fmt.Println()
		fmt.Printf("  ✓ Tag created: %s\n", name)
		fmt.Println()
		return nil
	},
}

var tagUpdateCmd = &cobra.Command{
	Use:   "update <name>",
	Short: "Rename a tag or change its description",
	Long: `Update an existing tag: --name renames it (pages stay attached and the
description is preserved), --description replaces the semantic payload. Pass at
least one of them.

Examples:
  harbor tag update "ml" --name "ml-career"
  harbor tag update "ml" --description "revised career goal"
  harbor tag update "ml" --name "ml-career" --description "revised career goal"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		name := args[0]

		var newName, desc *string
		if cmd.Flags().Changed("name") {
			v, _ := cmd.Flags().GetString("name")
			newName = &v
		}
		if cmd.Flags().Changed("description") {
			v, _ := cmd.Flags().GetString("description")
			desc = &v
		}
		if newName == nil && desc == nil {
			return fmt.Errorf("nothing to update: pass --name, --description, or both")
		}

		tag, err := s.UpdateTag(name, newName, desc)
		if err != nil {
			return formatError("failed to update tag", err)
		}
		if jsonEnabled(cmd) {
			printJSON(map[string]any{"name": tag.Name, "description": tag.Description})
			return nil
		}
		fmt.Println()
		if tag.Name != name {
			fmt.Printf("  ✓ Tag renamed: %s → %s\n", name, tag.Name)
		} else {
			fmt.Printf("  ✓ Tag updated: %s\n", tag.Name)
		}
		fmt.Println()
		return nil
	},
}

var tagDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a tag",
	Long: `Permanently delete a tag and detach it from all pages.

Example:
  harbor tag delete "ml"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mustStore(cmd)
		if err := s.DeleteTag(args[0]); err != nil {
			return formatError("failed to delete tag", err)
		}
		if jsonEnabled(cmd) {
			printJSON(map[string]any{"name": args[0]})
			return nil
		}
		fmt.Println()
		fmt.Printf("  ✓ Tag deleted: %s\n", args[0])
		fmt.Println()
		return nil
	},
}

func init() {
	rootCmd.AddCommand(tagCmd)
	tagCmd.AddCommand(tagListCmd)
	tagCmd.AddCommand(tagCreateCmd)
	tagCmd.AddCommand(tagUpdateCmd)
	tagCmd.AddCommand(tagDeleteCmd)
	tagCreateCmd.Flags().String("description", "", "Semantic description of the tag")
	tagUpdateCmd.Flags().String("name", "", "New name for the tag (rename; the description is preserved)")
	tagUpdateCmd.Flags().String("description", "", "Replace the semantic description (pass \"\" to clear it)")
}

func printTagsJSON(tags []db.Tag) error {
	out := make([]map[string]any, 0, len(tags))
	for _, t := range tags {
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
		})
	}
	printJSON(out)
	return nil
}

func printTagsTable(tags []db.Tag) error {
	if len(tags) == 0 {
		fmt.Println()
		fmt.Println("  No tags yet. Create one with:")
		fmt.Println()
		fmt.Println("    harbor tag create \"<name>\" --description \"<reason>\"")
		fmt.Println()
		return nil
	}
	rows := make([][]string, 0, len(tags))
	for _, t := range tags {
		rows = append(rows, []string{t.Name, t.Description})
	}
	fmt.Println()
	fmt.Print(formatTable([]string{"NAME", "DESCRIPTION"}, rows))
	fmt.Println()
	return nil
}

// tagNames flattens a tag slice to its names, for display and JSON.
func tagNames(tags []db.Tag) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		out = append(out, t.Name)
	}
	return out
}
