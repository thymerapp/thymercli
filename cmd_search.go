package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Search line items across a workspace",
	Long: `Full-text search across all line items and pages. Results are grouped by page.
Supports text search and query syntax like @task, @done, @today, @due, @heading, etc.

Examples:
  thymer search "meeting notes"
  thymer search "@task @done"
  thymer search "@task project"`,
	Args: cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		query := strings.Join(args, " ")
		limitFlag, _ := cmd.Flags().GetInt("limit")

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"query":     query,
		}
		if limitFlag > 0 {
			toolArgs["limit"] = limitFlag
		}

		text, err := callTool(bridgePort, "search", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		type searchItem struct {
			GUID string `json:"guid"`
			Type string `json:"type"`
			Text string `json:"text"`
		}
		type searchPage struct {
			RecordGUID     string       `json:"record_guid"`
			RecordName     string       `json:"record_name"`
			CollectionGUID *string      `json:"collection_guid"`
			Items          []searchItem `json:"items"`
		}
		var result struct {
			Query        string       `json:"query"`
			TotalItems   int          `json:"total_items"`
			TotalRecords int          `json:"total_records"`
			Pages        []searchPage `json:"pages"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render(fmt.Sprintf("  Search: %q", query)))
		fmt.Println()

		if len(result.Pages) == 0 && result.TotalRecords == 0 {
			fmt.Println(styleCount.Render("  No results found"))
			fmt.Println()
			return
		}

		totalItems := 0
		for _, page := range result.Pages {
			fmt.Printf("  %s  %s\n", styleName.Render(page.RecordName), styleGUID.Render(page.RecordGUID))
			var rows [][]string
			for _, item := range page.Items {
				text := item.Text
				if len(text) > 80 {
					text = text[:77] + "..."
				}
				rows = append(rows, []string{item.GUID, item.Type, text})
			}
			printTable([]string{"GUID", "Type", "Text"}, rows)
			fmt.Println()
			totalItems += len(page.Items)
		}

		fmt.Printf("  %s\n\n", styleCount.Render(fmt.Sprintf("%d items across %d pages", totalItems, len(result.Pages))))
	},
}

func init() {
	searchCmd.Flags().Int("limit", 50, "Maximum results to return")
	rootCmd.AddCommand(searchCmd)
}
