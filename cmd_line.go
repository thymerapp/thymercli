package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

var lineCmd = &cobra.Command{
	Use:     "line",
	Aliases: []string{"lineitem", "lines"},
	Short:   "Manage lineitems (content inside pages)",
	Long:    "Edit, move, and manipulate lineitems — the content blocks inside pages (text, headings, tasks, etc.).",
}

var lineEditCmd = &cobra.Command{
	Use:   "edit <guid>",
	Short: "Edit lineitem content",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		contentFlag, _ := cmd.Flags().GetString("content")
		bannerStyleFlag, _ := cmd.Flags().GetString("banner-style")
		headingSizeFlag, _ := cmd.Flags().GetInt("heading-size")

		if contentFlag == "" && bannerStyleFlag == "" && headingSizeFlag == 0 {
			printError("--content, --banner-style, or --heading-size is required")
			exitCLI()
		}

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"line_item": args[0],
		}
		if contentFlag != "" {
			toolArgs["content"] = contentFlag
		}
		if bannerStyleFlag != "" {
			toolArgs["banner_style"] = bannerStyleFlag
		}
		if headingSizeFlag > 0 {
			toolArgs["heading_size"] = headingSizeFlag
		}

		text, err := callTool(bridgePort, "update_line_item", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Updated lineitem %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

var lineDeleteCmd = &cobra.Command{
	Use:   "delete <guid>",
	Short: "Delete a lineitem",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "trash_line_item", map[string]interface{}{
			"workspace": ws,
			"line_item": args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Deleted lineitem %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

var lineMoveCmd = &cobra.Command{
	Use:   "move <guid>",
	Short: "Move a lineitem",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		afterFlag, _ := cmd.Flags().GetString("after")
		parentFlag, _ := cmd.Flags().GetString("parent")

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"line_item": args[0],
		}
		if afterFlag != "" {
			toolArgs["after"] = afterFlag
		}
		if parentFlag != "" {
			toolArgs["new_parent"] = parentFlag
		}

		text, err := callTool(bridgePort, "move_line_item", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Moved lineitem %s", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

var lineFlagCmd = &cobra.Command{
	Use:   "flag <guid> <flag>",
	Short: "Set task flag",
	Long: `Set a task flag on a lineitem.

Available flags: done, started, blocked, important, discuss, alert, starred, or none (to clear).`,
	Args: cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "set_task_status", map[string]interface{}{
			"workspace": ws,
			"line_item": args[0],
			"status":    args[1],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Set %s → %s", styleGUID.Render(args[0]), styleName.Render(args[1])))
		fmt.Println()
	},
}

var lineDoneCmd = &cobra.Command{
	Use:   "done <guid>",
	Short: "Mark a task as done",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "set_task_status", map[string]interface{}{
			"workspace": ws,
			"line_item": args[0],
			"status":    "done",
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Marked %s as done", styleGUID.Render(args[0])))
		fmt.Println()
	},
}

func init() {
	lineEditCmd.Flags().String("content", "", "New content text")
	lineEditCmd.Flags().String("banner-style", "", "For ascii-banner: flames (default) or outline")
	lineEditCmd.Flags().Int("heading-size", 0, "For heading: size 1-6 (1=H1 largest, 6=H6 smallest)")

	lineMoveCmd.Flags().String("after", "", "Place after this lineitem GUID")
	lineMoveCmd.Flags().String("parent", "", "Reparent under this lineitem GUID")

	lineCmd.AddCommand(lineEditCmd)
	lineCmd.AddCommand(lineDeleteCmd)
	lineCmd.AddCommand(lineMoveCmd)
	lineCmd.AddCommand(lineFlagCmd)
	lineCmd.AddCommand(lineDoneCmd)
	rootCmd.AddCommand(lineCmd)

	// "task done" as a top-level alias for "line done"
	taskCmd := &cobra.Command{
		Use:   "task",
		Short: "Task shortcuts",
	}
	taskCmd.AddCommand(&cobra.Command{
		Use:   "done <guid>",
		Short: "Mark a task as done (alias for line done)",
		Args:  cobra.ExactArgs(1),
		Run:   lineDoneCmd.Run,
	})
	taskCmd.AddCommand(&cobra.Command{
		Use:   "flag <guid> <flag>",
		Short: "Set task flag (alias for line flag)",
		Long:  lineFlagCmd.Long,
		Args:  cobra.ExactArgs(2),
		Run:   lineFlagCmd.Run,
	})
	rootCmd.AddCommand(taskCmd)
}
