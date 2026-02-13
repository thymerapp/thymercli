package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// CLIContext holds persistent context values stored on disk
type CLIContext struct {
	Workspace  string `json:"workspace,omitempty"`
	Collection string `json:"collection,omitempty"`
}

var cachedContext *CLIContext

// contextFilePath returns the platform-appropriate path for context.json
func contextFilePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "thymer", "context.json"), nil
}

func loadContext() *CLIContext {
	if cachedContext != nil {
		return cachedContext
	}
	cachedContext = &CLIContext{}

	path, err := contextFilePath()
	if err != nil {
		return cachedContext
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return cachedContext
	}

	json.Unmarshal(data, cachedContext)
	return cachedContext
}

func saveContext(ctx *CLIContext) error {
	path, err := contextFilePath()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(ctx, "", "  ")
	if err != nil {
		return err
	}

	cachedContext = ctx
	return os.WriteFile(path, data, 0644)
}

// resolveWorkspace returns the workspace to use: flag > context > auto-detect.
// Calls os.Exit(1) if it cannot be resolved.
func resolveWorkspace() string {
	// 1. Explicit flag
	if workspaceFlag != "" {
		return workspaceFlag
	}

	// 2. Stored context
	ctx := loadContext()
	if ctx.Workspace != "" {
		return ctx.Workspace
	}

	// 3. Auto-detect: if there's exactly one workspace, use it
	text, err := callTool(bridgePort, "list_workspaces", map[string]interface{}{})
	if err != nil {
		printError("Cannot list workspaces: " + err.Error())
		exitCLI()
	}

	var result struct {
		Workspaces []struct {
			GUID string `json:"guid"`
			Name string `json:"name"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		printError("Failed to parse workspaces")
		exitCLI()
	}

	if len(result.Workspaces) == 0 {
		printError("No workspaces available")
		exitCLI()
	}
	if len(result.Workspaces) == 1 {
		return result.Workspaces[0].GUID
	}

	printError("Multiple workspaces available. Use --workspace / -w or 'thymer use workspace <name>' to specify:")
	fmt.Println()
	for _, ws := range result.Workspaces {
		fmt.Printf("  %s  %s\n", styleGUID.Render(ws.GUID), ws.Name)
	}
	fmt.Println()
	exitCLI()
	return ""
}

// resolveCollection returns the collection to use: flag > context.
// Returns empty string if not set (caller decides if required).
func resolveCollection() string {
	if collectionFlag != "" {
		return collectionFlag
	}
	ctx := loadContext()
	return ctx.Collection
}

// requireCollection is like resolveCollection but exits if no collection is set
func requireCollection() string {
	c := resolveCollection()
	if c == "" {
		printError("--collection / -c is required, or use 'thymer use collection <name>'")
		exitCLI()
	}
	return c
}

// --- Commands ---

var useCmd = &cobra.Command{
	Use:   "use <workspace|collection> <guid|name>",
	Short: "Set persistent context (workspace or collection)",
	Long: `Store a default workspace or collection so you don't have to pass
--workspace or --collection on every command.

Examples:
  thymer use workspace "My Workspace"
  thymer use collection "Tasks"`,
}

var useWorkspaceCmd = &cobra.Command{
	Use:   "workspace <guid|name>",
	Short: "Set the default workspace",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		input := args[0]

		// Validate the workspace exists
		text, err := callTool(bridgePort, "list_workspaces", map[string]interface{}{})
		if err != nil {
			printError("Cannot validate workspace: " + err.Error())
			exitCLI()
		}

		var result struct {
			Workspaces []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"workspaces"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			printError("Failed to parse workspaces")
			exitCLI()
		}

		// Match by GUID or name (case-insensitive)
		var matched string
		var matchedName string
		for _, ws := range result.Workspaces {
			if ws.GUID == input {
				matched = ws.GUID
				matchedName = ws.Name
				break
			}
			if strings.EqualFold(ws.Name, input) {
				matched = ws.GUID
				matchedName = ws.Name
				break
			}
		}
		if matched == "" {
			printError(fmt.Sprintf("Workspace '%s' not found. Available workspaces:", input))
			fmt.Println()
			for _, ws := range result.Workspaces {
				fmt.Printf("  %s  %s\n", styleGUID.Render(ws.GUID), ws.Name)
			}
			fmt.Println()
			exitCLI()
		}

		ctx := loadContext()
		ctx.Workspace = matched
		// Clear collection when switching workspace since it belongs to the old one
		ctx.Collection = ""
		if err := saveContext(ctx); err != nil {
			printError("Failed to save context: " + err.Error())
			exitCLI()
		}
		printOK(fmt.Sprintf("Workspace set to %s", styleName.Render(matchedName)))
		fmt.Println()
	},
}

var useCollectionCmd = &cobra.Command{
	Use:   "collection <guid|name>",
	Short: "Set the default collection",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		input := args[0]
		ws := resolveWorkspace()

		// Validate the collection exists in the current workspace
		text, err := callTool(bridgePort, "list_collections", map[string]interface{}{
			"workspace": ws,
		})
		if err != nil {
			printError("Cannot validate collection: " + err.Error())
			exitCLI()
		}

		var result struct {
			Collections []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"collections"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			printError("Failed to parse collections")
			exitCLI()
		}

		// Match by GUID or name (case-insensitive)
		var matched string
		var matchedName string
		for _, col := range result.Collections {
			if col.GUID == input {
				matched = col.GUID
				matchedName = col.Name
				break
			}
			if strings.EqualFold(col.Name, input) {
				matched = col.GUID
				matchedName = col.Name
				break
			}
		}
		if matched == "" {
			printError(fmt.Sprintf("Collection '%s' not found. Available collections:", input))
			fmt.Println()
			for _, col := range result.Collections {
				fmt.Printf("  %s  %s\n", styleGUID.Render(col.GUID), col.Name)
			}
			fmt.Println()
			exitCLI()
		}

		ctx := loadContext()
		ctx.Collection = matched
		if err := saveContext(ctx); err != nil {
			printError("Failed to save context: " + err.Error())
			exitCLI()
		}
		printOK(fmt.Sprintf("Collection set to %s", styleName.Render(matchedName)))
		fmt.Println()
	},
}

var contextCmd = &cobra.Command{
	Use:   "context",
	Short: "Show or clear persistent context",
	Run: func(cmd *cobra.Command, args []string) {
		ctx := loadContext()

		if jsonOutput {
			data, _ := json.MarshalIndent(ctx, "", "  ")
			fmt.Println(string(data))
			return
		}

		path, _ := contextFilePath()

		fmt.Println()
		fmt.Println(styleHeader.Render("  Context"))
		fmt.Println()

		ws := ctx.Workspace
		if ws == "" {
			ws = styleCount.Render("(not set)")
		}
		col := ctx.Collection
		if col == "" {
			col = styleCount.Render("(not set)")
		}

		fmt.Printf("  %s %s\n", styleLabel.Render("Workspace: "), ws)
		fmt.Printf("  %s %s\n", styleLabel.Render("Collection:"), col)
		fmt.Println()
		fmt.Printf("  %s\n", styleCount.Render("Stored in: "+path))
		fmt.Println()
	},
}

var contextClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Clear all stored context",
	Run: func(cmd *cobra.Command, args []string) {
		if err := saveContext(&CLIContext{}); err != nil {
			printError("Failed to clear context: " + err.Error())
			exitCLI()
		}
		printOK("Context cleared")
		fmt.Println()
	},
}

func init() {
	useCmd.AddCommand(useWorkspaceCmd)
	useCmd.AddCommand(useCollectionCmd)
	rootCmd.AddCommand(useCmd)

	contextCmd.AddCommand(contextClearCmd)
	rootCmd.AddCommand(contextCmd)
}
