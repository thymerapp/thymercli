package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var propertyCmd = &cobra.Command{
	Use:     "property",
	Aliases: []string{"properties", "props"},
	Short:   "Manage collection properties and page values",
	Long:    "List property definitions in a collection, and get/set property values on individual pages.",
}

var propertyListCmd = &cobra.Command{
	Use:   "list",
	Short: "List property definitions in a collection",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		col := requireCollection()

		text, err := callTool(bridgePort, "get_collection_schema", map[string]interface{}{
			"workspace":  ws,
			"collection": col,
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
			Properties []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Properties"))
		fmt.Println()

		var rows [][]string
		for _, p := range result.Properties {
			rows = append(rows, []string{p.Name, p.Type, p.ID})
		}
		printTable([]string{"Name", "Type", "ID"}, rows)
		fmt.Println()
	},
}

var propertyGetCmd = &cobra.Command{
	Use:   "get <page-guid> [property-name]",
	Short: "Get property values for a page",
	Long:  "Get all property values for a page, or a single property if specified.",
	Args:  cobra.RangeArgs(1, 2),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		toolArgs := map[string]interface{}{
			"workspace": ws,
			"record":    args[0],
		}
		if len(args) > 1 {
			toolArgs["property"] = args[1]
		}

		text, err := callTool(bridgePort, "get_record_properties", toolArgs)
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		var result struct {
			Properties map[string]struct {
				ID    string      `json:"id"`
				Type  string      `json:"type"`
				Value interface{} `json:"value"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		for name, p := range result.Properties {
			val := fmt.Sprintf("%v", p.Value)
			if val == "" || val == "<nil>" {
				val = styleCount.Render("(empty)")
			}
			fmt.Printf("  %s %s\n", styleProperty.Render(padRight(name, 20)), val)
		}
		fmt.Println()
	},
}

var propertySetCmd = &cobra.Command{
	Use:   "set <page-guid> Key=Value [Key=Value...]",
	Short: "Set property values on a page",
	Long: `Set one or more property values on a page.
Key can be a property name or ID.

Examples:
  thymer property set abc123 Status="In Progress"
  thymer property set abc123 Priority=1 Status=Done`,
	Args: cobra.MinimumNArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		pageGUID := args[0]

		var errors []string
		var updated []string

		for _, kv := range args[1:] {
			parts := strings.SplitN(kv, "=", 2)
			if len(parts) != 2 {
				errors = append(errors, fmt.Sprintf("Invalid format: %q (expected Key=Value)", kv))
				continue
			}
			key := parts[0]
			value := parts[1]

			_, err := callTool(bridgePort, "update_record_property", map[string]interface{}{
				"workspace": ws,
				"record":    pageGUID,
				"property":  key,
				"value":     value,
			})
			if err != nil {
				errors = append(errors, fmt.Sprintf("%s: %v", key, err))
				continue
			}
			updated = append(updated, key)
		}

		if jsonOutput {
			out, _ := json.MarshalIndent(map[string]interface{}{
				"updated": updated,
				"errors":  errors,
			}, "", "  ")
			fmt.Println(string(out))
			return
		}

		for _, key := range updated {
			printOK(fmt.Sprintf("Set %s", styleProperty.Render(key)))
		}
		for _, e := range errors {
			printError(e)
		}
		fmt.Println()

		if len(errors) > 0 {
			exitCLI()
		}
	},
}

func init() {
	propertyCmd.AddCommand(propertyListCmd)
	propertyCmd.AddCommand(propertyGetCmd)
	propertyCmd.AddCommand(propertySetCmd)
	rootCmd.AddCommand(propertyCmd)
}
