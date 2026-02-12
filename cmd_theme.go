package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

var themeCmd = &cobra.Command{
	Use:   "theme",
	Short: "Manage themes",
	Long:  "List available themes, show the current theme, or switch to a different one.",
}

var themeListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available themes",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "list_themes", map[string]interface{}{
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
			Themes []struct {
				Name string `json:"name"`
				ID   string `json:"id"`
			} `json:"themes"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Println(styleHeader.Render("  Available Themes"))
		fmt.Println()
		for _, t := range result.Themes {
			fmt.Printf("  %s\n", t.Name)
		}
		fmt.Printf("\n  %s\n\n", styleCount.Render(fmt.Sprintf("%d themes", len(result.Themes))))
	},
}

var themeGetCmd = &cobra.Command{
	Use:   "get",
	Short: "Show current theme",
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()

		text, err := callTool(bridgePort, "get_theme", map[string]interface{}{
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
			DarkTheme  string `json:"dark_theme"`
			LightTheme string `json:"light_theme"`
			Appearance string `json:"appearance"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			fmt.Println(text)
			return
		}

		fmt.Println()
		fmt.Printf("  %s %s\n", styleLabel.Render("Dark:  "), styleName.Render(result.DarkTheme))
		fmt.Printf("  %s %s\n", styleLabel.Render("Light: "), styleName.Render(result.LightTheme))
		if result.Appearance != "" {
			fmt.Printf("  %s %s\n", styleLabel.Render("Mode:  "), styleValue.Render(result.Appearance))
		}
		fmt.Println()
	},
}

var themeSetCmd = &cobra.Command{
	Use:   "set <name>",
	Short: "Switch theme",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ws := resolveWorkspace()
		themeName := joinArgs(args)

		text, err := callTool(bridgePort, "set_theme", map[string]interface{}{
			"workspace": ws,
			"theme":     themeName,
		})
		if err != nil {
			printError(err.Error())
			exitCLI()
		}

		if jsonOutput {
			printJSON(text)
			return
		}

		printOK(fmt.Sprintf("Theme set to %s", styleName.Render(themeName)))
		fmt.Println()
	},
}

func init() {
	themeCmd.AddCommand(themeListCmd)
	themeCmd.AddCommand(themeGetCmd)
	themeCmd.AddCommand(themeSetCmd)
	rootCmd.AddCommand(themeCmd)
}
