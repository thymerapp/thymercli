// Thymer CLI & MCP Server
//
// thymercli is a small open-source companion app that provides an MCP server for connecting AI agents to Thymer,
// along with a command-line interface. It runs locally on your machine and connects to Thymer in your browser or
// the upcoming desktop app.
//
// See 'thymer help' for the full list of commands.

// TODO improvement ideas:
// [?] maybe: tray icon support in addition to cli and repl? https://github.com/fyne-io/systray
// [?] maybe: consolidate thymercli and other thymer utilities like export-cli so users just need a single tool?
// [ ] journal X only supports YYYY-MM-DD formats but should support full Thymer natural language date parsing
// [ ] docs: (Claude) Skills files with additional tips and docs to work with Thymer CLI/MCP
// [?] `thymer watch` — stream real-time changes (WebSocket subscription)

// Version history:
// 0.3.0 - 12-02-2026 - Initial public release
// 0.2.5 - 11-02-2026 - Bugfixes, config, use same cli commands from repl
// 0.2.0 - 10-02-2026 - More MCP tools, upload/download files, cli commands for other mcp tools
// 0.1.0 - 06-02-2026 - First version, MCP server and cli commands for status, workspace list and markdown mirror

package main

import (
	"fmt"
	"os"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
)

const (
	Version         = "0.3.0"
	ProtocolVersion = "2025-11-25"
)

var buildTime string // set at build time via -ldflags "-X main.buildTime=..."

func fullVersion() string {
	if buildTime != "" {
		return Version + "-" + buildTime
	}
	return Version + "-dev"
}

// Shared flags available to all CLI commands
var (
	bridgePort     int
	verbose        bool
	jsonOutput     bool
	quietOutput    bool
	noColor        bool
	workspaceFlag  string
	collectionFlag string
)

var rootCmd = &cobra.Command{
	Use:   "thymer",
	Short: "Thymer CLI & MCP Server — connect AI agents and your terminal to Thymer",
	Long: `Thymer CLI serves as both an MCP server for AI agents and a command-line
tool for direct workspace manipulation.

Run without arguments to start the MCP server. Use subcommands to interact
with a running instance from the command line.`,
	CompletionOptions: cobra.CompletionOptions{
		DisableDefaultCmd: true,
	},
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		if noColor {
			lipgloss.SetColorProfile(termenv.Ascii)
		}
	},
}

func init() {
	// Set default command (runs MCP server when no subcommand is given).
	// Done in init() to avoid initialization cycle with runMCPServer → runREPL → rootCmd.
	rootCmd.Run = func(cmd *cobra.Command, args []string) {
		runMCPServer()
	}

	rootCmd.PersistentFlags().IntVarP(&bridgePort, "port", "p", 13100, "MCP Server port")
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Verbose output")
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "Output raw JSON")
	rootCmd.PersistentFlags().BoolVarP(&quietOutput, "quiet", "q", false, "Suppress decorative output")
	rootCmd.PersistentFlags().BoolVar(&noColor, "no-color", false, "Disable terminal colors")
	rootCmd.PersistentFlags().StringVarP(&workspaceFlag, "workspace", "w", "", "Workspace GUID or name")
	rootCmd.PersistentFlags().StringVarP(&collectionFlag, "collection", "c", "", "Collection GUID or name")
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("Thymer CLI v%s\n", fullVersion())
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
}

// cliExit is a sentinel panic used to abort a command without killing the process.
// In one-shot mode, main() catches it and calls os.Exit. In REPL mode, the loop
// catches it and continues.
type cliExit struct{ code int }

// exitCLI replaces os.Exit(1) in command handlers so they are recoverable in REPL mode.
func exitCLI() {
	panic(cliExit{code: 1})
}

func main() {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cliExit); ok {
				os.Exit(e.code)
			}
			panic(r) // re-panic for unexpected panics
		}
	}()
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
