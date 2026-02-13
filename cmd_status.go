package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show cli server status and connected organizations",
	Run: func(cmd *cobra.Command, args []string) {
		text, err := callTool(bridgePort, "list_connected_organizations", map[string]interface{}{})
		if err != nil {
			printError(err.Error())
			fmt.Println()
			fmt.Println(styleCount.Render("  Is thymercli running? Start it with: thymercli"))
			fmt.Println()
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var orgs []struct {
			Hostname string `json:"hostname"`
			FullURL  string `json:"fullUrl"`
			OrgID    string `json:"orgId"`
		}

		if err := json.Unmarshal([]byte(text), &orgs); err != nil {
			// Might be the "no organizations connected" text message
			fmt.Println()
			fmt.Println(styleWarn.Render("  " + text))
			fmt.Println()
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Thymer CLI Server Status"))
		fmt.Println()
		printOK(fmt.Sprintf("Running on port %d", bridgePort))
		fmt.Println()

		if len(orgs) == 0 {
			fmt.Println(styleWarn.Render("  No organizations connected"))
			fmt.Println(styleCount.Render("  Open Thymer in your browser and enable MCP in Settings"))
		} else {
			var rows [][]string
			for _, org := range orgs {
				rows = append(rows, []string{org.Hostname, org.FullURL, org.OrgID})
			}
			printTable([]string{"Hostname", "URL", "Org ID"}, rows)
		}
		fmt.Println()
	},
}

func init() {
	rootCmd.AddCommand(statusCmd)
}
