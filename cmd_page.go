package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var pageCmd = &cobra.Command{
	Use:     "page",
	Aliases: []string{"pages"},
	Short:   "Manage pages (records)",
	Long:    "List, show, create, and manipulate pages within collections.",
	Run: func(cmd *cobra.Command, args []string) {
		// Default to "page list" when called without subcommand
		pageListCmd.Run(cmd, args)
	},
}

var pageListCmd = &cobra.Command{
	Use:   "list",
	Short: "List pages in a collection",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		col := requireCollection()
		limitFlag, _ := cmd.Flags().GetInt("limit")

		toolArgs := map[string]interface{}{
			"workspace":  ws,
			"collection": col,
		}
		if limitFlag > 0 {
			toolArgs["limit"] = limitFlag
		}

		text, err := callTool(bridgePort, "list_records", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var result struct {
			Records []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"records"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Pages"))
		fmt.Println()

		var rows [][]string
		for _, r := range result.Records {
			name := r.Name
			if name == "" {
				name = styleCount.Render("(untitled)")
			}
			rows = append(rows, []string{name, r.GUID})
		}
		printTable([]string{"Title", "GUID"}, rows)
		fmt.Printf("\n  %s\n\n", styleCount.Render(fmt.Sprintf("%d pages", len(result.Records))))
	},
}

var pageShowCmd = &cobra.Command{
	Use:   "show <guid|name>",
	Short: "Show page content",
	Long:  "Show page content as markdown (default) or structured JSON (with --json).",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
		}
		if jsonOutput {
			toolArgs["format"] = "structured"
		}

		text, err := callTool(bridgePort, "get_record", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		fmt.Println(text)
	},
}

var pageCreateCmd = &cobra.Command{
	Use:   "create <title>",
	Short: "Create a new page",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		col := requireCollection()
		title := joinArgs(args)

		text, err := callTool(bridgePort, "create_record", map[string]interface{}{
			"workspace":  ws,
			"collection": col,
			"title":      title,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var result struct {
			GUID string `json:"guid"`
		}
		if json.Unmarshal([]byte(text), &result) == nil {
			printOK(fmt.Sprintf("Created page %s %s", styleName.Render(title), styleGUID.Render(result.GUID)))
		} else {
			printOK(text)
		}
		fmt.Println()
	},
}

var pageInsertCmd = &cobra.Command{
	Use:   "insert <page-guid>",
	Short: "Insert a lineitem into a page",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		typeFlag, _ := cmd.Flags().GetString("type")
		contentFlag, _ := cmd.Flags().GetString("content")
		afterFlag, _ := cmd.Flags().GetString("after")
		parentFlag, _ := cmd.Flags().GetString("parent")
		bannerStyleFlag, _ := cmd.Flags().GetString("banner-style")
		headingSizeFlag, _ := cmd.Flags().GetInt("heading-size")

		if typeFlag == "" {
			typeFlag = "text"
		}

		if typeFlag == "block" && contentFlag != "" {
			printError("--content cannot be used with --type block. A block is a container; add child lineitems using its GUID as --parent.")
			exitCLI()
		}
		if typeFlag == "hr" && contentFlag != "" {
			printError("--content cannot be used with --type hr. A horizontal rule has no content.")
			exitCLI()
		}

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
			"type":      typeFlag,
		}
		if contentFlag != "" {
			toolArgs["content"] = contentFlag
		}
		if afterFlag != "" {
			toolArgs["after"] = afterFlag
		}
		if parentFlag != "" {
			toolArgs["parent"] = parentFlag
		}
		if bannerStyleFlag != "" {
			toolArgs["banner_style"] = bannerStyleFlag
		}
		if headingSizeFlag > 0 {
			toolArgs["heading_size"] = headingSizeFlag
		}

		text, err := callTool(bridgePort, "create_line_item", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var result struct {
			GUID string `json:"guid"`
		}
		if json.Unmarshal([]byte(text), &result) == nil {
			printOK(fmt.Sprintf("Inserted %s lineitem %s", typeFlag, styleGUID.Render(result.GUID)))
		} else {
			printOK(text)
		}
		fmt.Println()
	},
}

var pageAddCmd = &cobra.Command{
	Use:   "add <page-guid> [markdown...]",
	Short: "Append markdown content to a page",
	Long: `Append markdown content to a page. Content can be provided as arguments
or piped via stdin.

Examples:
  thymer page add abc123 "# New Section" "Some text"
  echo "# Hello" | thymer page add abc123`,
	Args: cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		pageGUID := args[0]

		var markdown string
		if len(args) > 1 {
			markdown = strings.Join(args[1:], "\n")
		} else {
			// Try reading from stdin
			stat, _ := os.Stdin.Stat()
			if (stat.Mode() & os.ModeCharDevice) == 0 {
				data, err := io.ReadAll(os.Stdin)
				if err != nil {
					printError("Failed to read stdin: " + err.Error())
					exitCLI()
				}
				markdown = string(data)
			}
		}

		if markdown == "" {
			printError("No content provided. Pass as arguments or pipe via stdin.")
			exitCLI()
		}

		text, err := callTool(bridgePort, "insert_markdown", map[string]interface{}{
			"workspace": ws,
			"record":    pageGUID,
			"markdown":  markdown,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK("Content appended")
		fmt.Println()
	},
}

var pageNavigateCmd = &cobra.Command{
	Use:   "navigate <guid>",
	Short: "Navigate to page in Thymer UI",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		_, err := callTool(bridgePort, "navigate_to_record", map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(fmt.Sprintf(`{"navigated":true,"guid":"%s"}`, args[0]))
			return
		}

		printOK(fmt.Sprintf("Navigated to %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

var pageMoveCmd = &cobra.Command{
	Use:   "move <guid>... --to <collection>",
	Short: "Move pages to a different collection",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		toCollection, _ := cmd.Flags().GetString("to")
		if toCollection == "" {
			printError("--to is required (target collection name or GUID)")
			exitCLI()
		}

		var errors []string
		var moved []string

		for _, guid := range args {
			guid = strings.TrimSpace(guid)
			if guid == "" {
				continue
			}

			text, err := callTool(bridgePort, "move_record_to_collection", map[string]interface{}{
				"workspace":     ws,
				"record":        guid,
				"to_collection": toCollection,
			})
			if err != nil {
				errors = append(errors, fmt.Sprintf("%s: %v", guid, err))
				continue
			}

			var result struct {
				RecordGUID string `json:"record_guid"`
			}
			if json.Unmarshal([]byte(text), &result) == nil {
				moved = append(moved, result.RecordGUID)
			} else {
				moved = append(moved, guid)
			}
		}

		if jsonOutput {
			out, _ := json.MarshalIndent(map[string]interface{}{
				"moved":  moved,
				"errors": errors,
			}, "", "  ")
			fmt.Println(string(out))
			return
		}

		for _, guid := range moved {
			printOK(fmt.Sprintf("Moved %s → %s", styleGUID.Render(guid), toCollection))
		}
		for _, e := range errors {
			printError(e)
		}

		if len(moved) > 0 {
			fmt.Println()
			fmt.Printf("  %s\n", styleCount.Render(fmt.Sprintf("%d page(s) moved", len(moved))))
		}
		if len(errors) > 0 {
			exitCLI()
		}
	},
}

var pageTrashCmd = &cobra.Command{
	Use:   "trash <guid>",
	Short: "Trash a page",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "trash_record", map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Trashed %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

var pageUntrashCmd = &cobra.Command{
	Use:   "untrash <guid>",
	Short: "Restore a trashed page",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "untrash_record", map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Restored %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

func init() {
	pageListCmd.Flags().Int("limit", 0, "Maximum pages to return")

	pageInsertCmd.Flags().String("type", "text", "Lineitem type: text, heading, task, hr, ascii-banner, ulist (bullet), olist (numbered), quote, block...")
	pageInsertCmd.Flags().String("content", "", "Content text")
	pageInsertCmd.Flags().String("after", "", "Insert after this lineitem GUID")
	pageInsertCmd.Flags().String("parent", "", "Nest under this lineitem GUID")
	pageInsertCmd.Flags().String("banner-style", "", "For ascii-banner: flames (default) or outline")
	pageInsertCmd.Flags().Int("heading-size", 0, "For heading: size 1-6 (1=H1 largest, 6=H6 smallest)")

	pageMoveCmd.Flags().String("to", "", "Target collection name or GUID (required)")

	pageCmd.AddCommand(pageListCmd)
	pageCmd.AddCommand(pageShowCmd)
	pageCmd.AddCommand(pageCreateCmd)
	pageCmd.AddCommand(pageInsertCmd)
	pageCmd.AddCommand(pageAddCmd)
	pageCmd.AddCommand(pageNavigateCmd)
	pageCmd.AddCommand(pageMoveCmd)
	pageCmd.AddCommand(pageTrashCmd)
	pageCmd.AddCommand(pageUntrashCmd)
	rootCmd.AddCommand(pageCmd)
}
