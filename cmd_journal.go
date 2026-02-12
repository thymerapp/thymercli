package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var journalCmd = &cobra.Command{
	Use:   "journal [date]",
	Short: "Show or manage journal pages",
	Long: `Show a journal page's content. Defaults to today's date.
Date format: YYYY-MM-DD (e.g. 2025-06-15)

By default, displays the journal as simplified markdown.
Use --json to get the full structured data including line item GUIDs,
types, meta properties, and file attachment blob GUIDs.

Use 'journal add' to append content.
Use 'journal navigate' to open in the Thymer UI.`,
	Args: cobra.MaximumNArgs(1),
	Run:  journalShowRun,
}

func journalShowRun(cmd *cobra.Command, args []string) {
	ws := resolveWorkspace()

	date := time.Now().Format("2006-01-02")
	if len(args) > 0 {
		date = args[0]
	}

	userFlag, _ := cmd.Flags().GetString("user")

	toolArgs := map[string]interface{}{
		"workspace": ws,
		"date":      date,
	}
	if userFlag != "" {
		toolArgs["user"] = userFlag
	}

	if jsonOutput {
		toolArgs["format"] = "structured"
		text, err := callTool(bridgePort, "get_journal_page", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}
		printJSON(text)
		return
	}

	// Markdown format for human-readable CLI output
	toolArgs["format"] = "markdown"
	text, err := callTool(bridgePort, "get_journal_page", toolArgs)
	if err != nil {
		printError(err.Error())
		exitCLI()
	}

	var result struct {
		GUID            string `json:"guid"`
		Name            string `json:"name"`
		Date            string `json:"date"`
		ContentMarkdown string `json:"content_markdown"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		fmt.Println(text)
		return
	}

	fmt.Println()
	title := result.Name
	if title == "" {
		title = date
	}
	fmt.Println(styleHeader.Render("  " + title))
	fmt.Println(styleGUID.Render("  " + result.GUID))
	fmt.Println()

	if result.ContentMarkdown != "" {
		lines := strings.Split(result.ContentMarkdown, "\n")
		for _, line := range lines {
			fmt.Println("  " + line)
		}
		fmt.Println()
	}
}

var journalAddCmd = &cobra.Command{
	Use:   "add [date] <markdown>",
	Short: "Append content to a journal page",
	Long: `Append markdown content to a journal page. Date defaults to today.
Content can be provided as arguments or piped via stdin.

Examples:
  thymer journal add "Met with client about Q3 plans"
  thymer journal add 2025-06-15 "# Meeting Notes"
  echo "Some notes" | thymer journal add`,
	Args: cobra.ArbitraryArgs,
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		date := time.Now().Format("2006-01-02")
		var textContent string

		// If first arg looks like a date, treat it as date
		if len(args) > 0 && looksLikeDate(args[0]) {
			date = args[0]
			if len(args) > 1 {
				textContent = strings.Join(args[1:], " ")
			}
		} else if len(args) > 0 {
			textContent = strings.Join(args, " ")
		}

		// Try stdin if no content from args
		if textContent == "" {
			stat, _ := os.Stdin.Stat()
			if (stat.Mode() & os.ModeCharDevice) == 0 {
				data, err := io.ReadAll(os.Stdin)
				if err != nil {
					printError("Failed to read stdin: " + err.Error())
					exitCLI()
				}
				textContent = string(data)
			}
		}

		if textContent == "" {
			printError("No content provided. Pass as arguments or pipe via stdin.")
			exitCLI()
		}

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"date":      date,
			"markdown":  textContent,
		}

		text, err := callTool(bridgePort, "add_to_journal", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Added to journal for %s", date))
		fmt.Println()
	},
}

var journalNavigateCmd = &cobra.Command{
	Use:   "navigate [date]",
	Short: "Navigate to journal page in Thymer UI",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		date := time.Now().Format("2006-01-02")
		if len(args) > 0 {
			date = args[0]
		}

		_, err := callTool(bridgePort, "navigate_to_journal", map[string]interface{}{
			"workspace": ws,
			"date":      date,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(fmt.Sprintf(`{"navigated":true,"date":"%s"}`, date))
			return
		}

		printOK(fmt.Sprintf("Navigated to journal %s", date))
		fmt.Println()
	},
}

func looksLikeDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	return s[4] == '-' && s[7] == '-'
}

func init() {
	journalCmd.Flags().String("user", "", "User GUID or name")
	journalCmd.AddCommand(journalAddCmd)
	journalCmd.AddCommand(journalNavigateCmd)
	rootCmd.AddCommand(journalCmd)
}
