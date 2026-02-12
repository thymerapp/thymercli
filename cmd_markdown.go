package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

var mdmirrorCmd = &cobra.Command{
	Use:   "mdmirror",
	Short: "Trigger markdown mirror update and show local directory path",
	Long: `Triggers an immediate markdown mirror update and prints the local directory
path where workspace files are stored.

Requires thymercli to be running with --markdown-mirror.`,
	Run: func(cmd *cobra.Command, args []string) {
		text, err := callTool(bridgePort, "fetch_markdown_files", map[string]interface{}{})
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

func init() {
	rootCmd.AddCommand(mdmirrorCmd)
}
