package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var pluginCmd = &cobra.Command{
	Use:     "plugin",
	Aliases: []string{"plugins"},
	Short:   "Manage plugins",
	Long:    "List, inspect, and update plugins in a workspace.",
}

var pluginListCmd = &cobra.Command{
	Use:   "list",
	Short: "List plugins in workspace (global and collection-level)",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "list_plugins", map[string]interface{}{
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

		type pluginEntry struct {
			GUID string `json:"guid"`
			Name string `json:"name"`
			Type string `json:"type"`
		}
		var result struct {
			GlobalPlugins     []pluginEntry `json:"global_plugins"`
			CollectionPlugins []pluginEntry `json:"collection_plugins"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		allPlugins := append(result.GlobalPlugins, result.CollectionPlugins...)

		fmt.Println()
		fmt.Println(styleHeader.Render("  Plugins"))
		fmt.Println()

		var rows [][]string
		for _, p := range allPlugins {
			t := p.Type
			if t == "" {
				t = "global"
			}
			rows = append(rows, []string{p.Name, p.GUID, t})
		}
		printTable([]string{"Name", "GUID", "Type"}, rows)
		fmt.Println()
	},
}

var pluginShowCmd = &cobra.Command{
	Use:   "show <guid|name>",
	Short: "Show plugin details (code, CSS, config)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "get_plugin_code", map[string]interface{}{
			"workspace": ws,
			"plugin":    args[0],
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
			GUID   string          `json:"guid"`
			Name   string          `json:"name"`
			Code   string          `json:"code"`
			CSS    string          `json:"css"`
			Config json.RawMessage `json:"config"`
		}
		if json.Unmarshal([]byte(text), &result) != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render(fmt.Sprintf("  %s", result.Name)) + "  " + styleGUID.Render(result.GUID))
		fmt.Println()

		fmt.Println(styleHeader.Render("  Config"))
		fmt.Println(styleGUID.Render("  " + strings.Repeat("─", 40)))
		if len(result.Config) > 0 && string(result.Config) != "null" && string(result.Config) != "{}" {
			var v interface{}
			if json.Unmarshal(result.Config, &v) == nil {
				out, _ := json.MarshalIndent(v, "", "  ")
				fmt.Println(string(out))
			} else {
				fmt.Println(string(result.Config))
			}
		} else {
			fmt.Println(styleCount.Render("  (empty)"))
		}
		fmt.Println()

		fmt.Println(styleHeader.Render("  Code"))
		fmt.Println(styleGUID.Render("  " + strings.Repeat("─", 40)))
		if result.Code != "" {
			fmt.Println(result.Code)
		} else {
			fmt.Println(styleCount.Render("  (empty)"))
		}
		fmt.Println()

		fmt.Println(styleHeader.Render("  CSS"))
		fmt.Println(styleGUID.Render("  " + strings.Repeat("─", 40)))
		if result.CSS != "" {
			fmt.Println(result.CSS)
		} else {
			fmt.Println(styleCount.Render("  (empty)"))
		}
		fmt.Println()
	},
}

var pluginUpdateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update plugin code, config, or CSS",
	Long:  "Update a plugin's code, JSON config, or CSS. Use subcommands: code, config, css.",
}

var pluginUpdateCodeCmd = &cobra.Command{
	Use:   "code <guid|name>",
	Short: "Update plugin JavaScript code",
	Long: `Update plugin source code from a file or stdin.

Examples:
  thymer plugin update code my-plugin --file code.js
  cat code.js | thymer plugin update code my-plugin`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		content := readFileOrStdin(cmd, "No code provided. Use --file or pipe via stdin.")

		text, err := callTool(bridgePort, "update_plugin_code", map[string]interface{}{
			"workspace": ws,
			"plugin":    args[0],
			"code":      content,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printPreviousValue(text, "previous_code")
		printOK(fmt.Sprintf("Updated code for %s", styleName.Render(args[0])))
		fmt.Println()
	},
}

var pluginUpdateConfigCmd = &cobra.Command{
	Use:   "config <guid|name>",
	Short: "Update plugin JSON config",
	Long: `Update plugin JSON configuration from a file or stdin.

Examples:
  thymer plugin update config my-plugin --file config.json
  cat config.json | thymer plugin update config my-plugin`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		content := readFileOrStdin(cmd, "No config provided. Use --file or pipe via stdin.")

		// Validate JSON before sending
		if !json.Valid([]byte(content)) {
			printError("Invalid JSON config")
			exitCLI()
		}

		text, err := callTool(bridgePort, "update_plugin_json_config", map[string]interface{}{
			"workspace": ws,
			"plugin":    args[0],
			"config":    content,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printPreviousValue(text, "previous_config")
		printOK(fmt.Sprintf("Updated config for %s", styleName.Render(args[0])))
		fmt.Println()
	},
}

var pluginUpdateCSSCmd = &cobra.Command{
	Use:   "css <guid|name>",
	Short: "Update plugin CSS stylesheet",
	Long: `Update plugin CSS from a file or stdin.

Examples:
  thymer plugin update css my-plugin --file style.css
  cat style.css | thymer plugin update css my-plugin`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		content := readFileOrStdin(cmd, "No CSS provided. Use --file or pipe via stdin.")

		text, err := callTool(bridgePort, "update_plugin_css", map[string]interface{}{
			"workspace": ws,
			"plugin":    args[0],
			"css":       content,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printPreviousValue(text, "previous_css")
		printOK(fmt.Sprintf("Updated CSS for %s", styleName.Render(args[0])))
		fmt.Println()
	},
}

// readFileOrStdin reads content from --file flag or stdin, exits with error if empty
func readFileOrStdin(cmd *cobra.Command, emptyMsg string) string {
	fileFlag, _ := cmd.Flags().GetString("file")

	var content string
	if fileFlag != "" {
		data, err := os.ReadFile(fileFlag)
		if err != nil {
			printError("Failed to read file: " + err.Error())
			exitCLI()
		}
		content = string(data)
	} else {
		stat, _ := os.Stdin.Stat()
		if (stat.Mode() & os.ModeCharDevice) == 0 {
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				printError("Failed to read stdin: " + err.Error())
				exitCLI()
			}
			content = string(data)
		}
	}

	if content == "" {
		printError(emptyMsg)
		exitCLI()
	}
	return content
}

// printPreviousValue extracts and prints a previous value field from JSON response
func printPreviousValue(text string, field string) {
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &raw) != nil {
		return
	}
	val, ok := raw[field]
	if !ok || string(val) == "null" || string(val) == `""` {
		return
	}
	fmt.Println()
	fmt.Println(styleLabel.Render("  Previous value:"))
	// Try to pretty-print if it's JSON object/array, otherwise print as string
	var obj interface{}
	if json.Unmarshal(val, &obj) == nil {
		if s, isStr := obj.(string); isStr {
			fmt.Println(s)
		} else {
			out, _ := json.MarshalIndent(obj, "  ", "  ")
			fmt.Println("  " + string(out))
		}
	}
	fmt.Println()
}

func init() {
	pluginUpdateCodeCmd.Flags().String("file", "", "Path to file containing plugin code")
	pluginUpdateConfigCmd.Flags().String("file", "", "Path to file containing JSON config")
	pluginUpdateCSSCmd.Flags().String("file", "", "Path to file containing CSS")

	pluginUpdateCmd.AddCommand(pluginUpdateCodeCmd)
	pluginUpdateCmd.AddCommand(pluginUpdateConfigCmd)
	pluginUpdateCmd.AddCommand(pluginUpdateCSSCmd)

	pluginCmd.AddCommand(pluginListCmd)
	pluginCmd.AddCommand(pluginShowCmd)
	pluginCmd.AddCommand(pluginUpdateCmd)
	rootCmd.AddCommand(pluginCmd)
}
