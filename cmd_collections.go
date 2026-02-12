package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

var collectionCmd = &cobra.Command{
	Use:     "collection",
	Aliases: []string{"collections", "cols"},
	Short:   "Manage collections",
	Long:    "List, inspect, create, and delete collections in a workspace.",
	Run: func(cmd *cobra.Command, args []string) {
		// Default to "collection list" when called without subcommand
		collectionListCmd.Run(cmd, args)
	},
}

var collectionListCmd = &cobra.Command{
	Use:   "list",
	Short: "List collections in workspace",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "list_collections", map[string]interface{}{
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
			Collections []struct {
				GUID        string `json:"guid"`
				Name        string `json:"name"`
				RecordCount int    `json:"record_count"`
				Type        string `json:"type"`
			} `json:"collections"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Collections"))
		fmt.Println()

		var rows [][]string
		for _, c := range result.Collections {
			t := c.Type
			if t == "" {
				t = "collection"
			}
			rows = append(rows, []string{c.Name, c.GUID, t})
		}
		printTable([]string{"Name", "GUID", "Type"}, rows)
		fmt.Println()
	},
}

var collectionShowCmd = &cobra.Command{
	Use:   "show <guid|name>",
	Short: "Show collection details, views, and property schema",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		// Get collection info
		text, err := callTool(bridgePort, "get_collection", map[string]interface{}{
			"workspace":  ws,
			"collection": args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var coll struct {
			GUID string `json:"guid"`
			Name string `json:"name"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(text), &coll); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Printf("  %s  %s\n", styleName.Render(coll.Name), styleGUID.Render(coll.GUID))
		t := coll.Type
		if t == "" {
			t = "collection"
		}
		fmt.Printf("  %s %s\n", styleLabel.Render("Type:"), t)
		fmt.Println()

		// Show views
		viewsText, err := callTool(bridgePort, "list_collection_views", map[string]interface{}{
			"workspace":  ws,
			"collection": args[0],
		})
		if err == nil {
			var viewsResult struct {
				Views []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
					Type string `json:"type"`
				} `json:"views"`
			}
			if json.Unmarshal([]byte(viewsText), &viewsResult) == nil && len(viewsResult.Views) > 0 {
				fmt.Println(styleHeader.Render("  Views"))
				fmt.Println()
				var rows [][]string
				for _, v := range viewsResult.Views {
					rows = append(rows, []string{v.Name, v.Type, v.ID})
				}
				printTable([]string{"Name", "Type", "ID"}, rows)
				fmt.Println()
			}
		}

		// Show property schema
		schemaText, err := callTool(bridgePort, "get_collection_schema", map[string]interface{}{
			"workspace":  ws,
			"collection": args[0],
		})
		if err == nil {
			var schema struct {
				Properties []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
					Type string `json:"type"`
				} `json:"properties"`
			}
			if json.Unmarshal([]byte(schemaText), &schema) == nil && len(schema.Properties) > 0 {
				fmt.Println(styleHeader.Render("  Properties"))
				fmt.Println()
				var rows [][]string
				for _, p := range schema.Properties {
					rows = append(rows, []string{p.Name, p.Type, p.ID})
				}
				printTable([]string{"Name", "Type", "ID"}, rows)
				fmt.Println()
			}
		}
	},
}

var collectionCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new collection",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		name := joinArgs(args)

		text, err := callTool(bridgePort, "create_collection", map[string]interface{}{
			"workspace": ws,
			"name":      name,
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
			printOK(fmt.Sprintf("Created collection %s %s", styleName.Render(name), styleGUID.Render(result.GUID)))
		} else {
			printOK(text)
		}
		fmt.Println()
	},
}

var collectionTrashCmd = &cobra.Command{
	Use:   "trash <guid|name>",
	Short: "Trash a collection",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		// We need to look up the collection GUID. The trash tool expects a GUID.
		// We use get_collection to resolve name->GUID, then trash_record on the collection root
		text, err := callTool(bridgePort, "get_collection", map[string]interface{}{
			"workspace":  ws,
			"collection": args[0],
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		var coll struct {
			GUID string `json:"guid"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal([]byte(text), &coll); err != nil {
			printError("Failed to find collection: " + args[0])
			exitCLI()
		}

		_, err = callTool(bridgePort, "trash_record", map[string]interface{}{
			"workspace": ws,
			"record":    coll.GUID,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(fmt.Sprintf(`{"trashed":true,"guid":"%s"}`, coll.GUID))
			return
		}

		printOK(fmt.Sprintf("Trashed collection %s", styleName.Render(coll.Name)))
		fmt.Println()
	},
}

var collectionNavigateCmd = &cobra.Command{
	Use:   "navigate <guid|name>",
	Short: "Navigate to collection in Thymer UI",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		viewFlag, _ := cmd.Flags().GetString("view")

		toolArgs := map[string]interface{}{
			"workspace":  ws,
			"collection": args[0],
		}
		if viewFlag != "" {
			toolArgs["view"] = viewFlag
		}

		_, err := callTool(bridgePort, "navigate_to_collection", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(fmt.Sprintf(`{"navigated":true,"collection":"%s"}`, args[0]))
			return
		}

		printOK(fmt.Sprintf("Navigated to collection %s", styleName.Render(args[0])))
		fmt.Println()
	},
}

func init() {
	collectionNavigateCmd.Flags().String("view", "", "Navigate to a specific view (GUID or name)")

	collectionCmd.AddCommand(collectionListCmd)
	collectionCmd.AddCommand(collectionShowCmd)
	collectionCmd.AddCommand(collectionCreateCmd)
	collectionCmd.AddCommand(collectionTrashCmd)
	collectionCmd.AddCommand(collectionNavigateCmd)
	rootCmd.AddCommand(collectionCmd)
}
