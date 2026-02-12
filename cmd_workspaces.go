package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

var workspaceCmd = &cobra.Command{
	Use:     "workspace",
	Aliases: []string{"workspaces", "ws"},
	Short:   "Manage workspaces",
	Long:    "List and inspect workspaces across all connected organizations.",
}

var workspaceListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available workspaces",
	Run: func(cmd *cobra.Command, args []string) {
		text, err := callTool(bridgePort, "list_workspaces", map[string]interface{}{})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var result struct {
			Workspaces []struct {
				GUID         string `json:"guid"`
				Name         string `json:"name"`
				MCPAccess    string `json:"mcp_access"`
				Organization string `json:"organization"`
			} `json:"workspaces"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Workspaces"))
		fmt.Println()

		// Show organization column when there are workspaces from multiple orgs
		orgSet := make(map[string]bool)
		for _, ws := range result.Workspaces {
			if ws.Organization != "" {
				orgSet[ws.Organization] = true
			}
		}
		multiOrg := len(orgSet) > 1

		var rows [][]string
		for _, ws := range result.Workspaces {
			access := ws.MCPAccess
			if access == "" {
				access = "off"
			}
			if multiOrg {
				rows = append(rows, []string{ws.Name, ws.GUID, ws.Organization, access})
			} else {
				rows = append(rows, []string{ws.Name, ws.GUID, access})
			}
		}
		if multiOrg {
			printTable([]string{"Name", "GUID", "Organization", "MCP Access"}, rows)
		} else {
			printTable([]string{"Name", "GUID", "MCP Access"}, rows)
		}
		fmt.Println()
	},
}

var workspaceShowCmd = &cobra.Command{
	Use:   "show [guid|name]",
	Short: "Show workspace details including users",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		var ws string
		if len(args) > 0 {
			ws = args[0]
		} else {
			ws = resolveWorkspace()
		}

		text, err := callTool(bridgePort, "get_workspace_info", map[string]interface{}{
			"workspace": ws,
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
			Name  string `json:"name"`
			GUID  string `json:"guid"`
			Users []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"users"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Printf("  %s  %s\n", styleName.Render(result.Name), styleGUID.Render(result.GUID))
		fmt.Println()

		// Also show users
		usersText, err := callTool(bridgePort, "list_users", map[string]interface{}{
			"workspace": ws,
		})
		if err == nil {
			var usersResult struct {
				Users []struct {
					GUID string `json:"guid"`
					Name string `json:"name"`
				} `json:"users"`
			}
			if json.Unmarshal([]byte(usersText), &usersResult) == nil && len(usersResult.Users) > 0 {
				fmt.Println(styleHeader.Render("  Users"))
				fmt.Println()
				var rows [][]string
				for _, u := range usersResult.Users {
					rows = append(rows, []string{u.Name, u.GUID})
				}
				printTable([]string{"Name", "GUID"}, rows)
				fmt.Println()
			}
		}
	},
}

func init() {
	workspaceCmd.AddCommand(workspaceListCmd)
	workspaceCmd.AddCommand(workspaceShowCmd)
	rootCmd.AddCommand(workspaceCmd)

	// Hidden backward-compat: `thymer workspaces` as an alias for `thymer workspace list`
	// is handled by the alias on workspaceCmd itself
}
