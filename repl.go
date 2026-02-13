package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/ergochat/readline"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var noREPL bool
var inREPL bool

// buildCompleter creates a readline completer from the cobra command tree
func buildCompleter() *readline.PrefixCompleter {
	var items []*readline.PrefixCompleter

	for _, cmd := range rootCmd.Commands() {
		if cmd.Hidden || cmd.Name() == "mcp" || cmd.Name() == "help" || cmd.Name() == "version" {
			continue
		}
		if cmd.HasSubCommands() {
			var subItems []*readline.PrefixCompleter
			for _, sub := range cmd.Commands() {
				if !sub.Hidden {
					subItems = append(subItems, readline.PcItem(sub.Name()))
				}
			}
			items = append(items, readline.PcItem(cmd.Name(), subItems...))
			// Also add aliases
			for _, alias := range cmd.Aliases {
				items = append(items, readline.PcItem(alias, subItems...))
			}
		} else {
			items = append(items, readline.PcItem(cmd.Name()))
		}
	}

	// Built-in REPL commands
	items = append(items, readline.PcItem("exit"))
	items = append(items, readline.PcItem("quit"))
	items = append(items, readline.PcItem("clear"))
	items = append(items, readline.PcItem("logo"))
	items = append(items, readline.PcItem("help"))

	return readline.NewPrefixCompleter(items...)
}

// replPrompt returns a styled prompt string showing active context.
// The prompt is cyan when organizations are connected, red-ish when disconnected.
func replPrompt() string {
	ctx := loadContext()
	prompt := "thymer"
	if ctx.Workspace != "" {
		wsName := resolveNameForPrompt(ctx.Workspace, "workspace")
		prompt += ":" + truncatePromptPart(wsName, 20)
		if ctx.Collection != "" {
			colName := resolveNameForPrompt(ctx.Collection, "collection")
			prompt += "/" + truncatePromptPart(colName, 16)
		}
	}

	color := colorCyan
	if len(getConnectedOrgs()) == 0 {
		color = lipgloss.Color("#f85149") // red when no orgs connected
	}
	return lipgloss.NewStyle().Foreground(color).Bold(true).Render(prompt) + "> "
}

// promptNameCache caches successful GUID→name resolutions.
// Failed lookups are not cached, so they retry on the next prompt render.
var promptNameCache = map[string]string{}

// resolveNameForPrompt tries to resolve a GUID to a human-readable name via the bridge/server.
// If the value doesn't look like a GUID or resolution fails, returns the original value.
func resolveNameForPrompt(value string, kind string) string {
	if !looksLikeGUID(value) {
		return value
	}

	// Check cache first
	cacheKey := kind + ":" + value
	if name, ok := promptNameCache[cacheKey]; ok {
		return name
	}

	// Try to resolve via server
	var resolved string
	switch kind {
	case "workspace":
		text, err := callTool(bridgePort, "list_workspaces", map[string]interface{}{})
		if err != nil {
			return value
		}
		var result struct {
			Workspaces []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"workspaces"`
		}
		if json.Unmarshal([]byte(text), &result) != nil {
			return value
		}
		for _, ws := range result.Workspaces {
			if ws.GUID == value {
				resolved = ws.Name
				break
			}
		}
	case "collection":
		ws := loadContext().Workspace
		text, err := callTool(bridgePort, "list_collections", map[string]interface{}{
			"workspace": ws,
		})
		if err != nil {
			return value
		}
		var result struct {
			Collections []struct {
				GUID string `json:"guid"`
				Name string `json:"name"`
			} `json:"collections"`
		}
		if json.Unmarshal([]byte(text), &result) != nil {
			return value
		}
		for _, col := range result.Collections {
			if col.GUID == value {
				resolved = col.Name
				break
			}
		}
	}

	if resolved != "" {
		promptNameCache[cacheKey] = resolved
		return resolved
	}
	return value
}

// looksLikeGUID returns true if the string looks like a GUID (20+ uppercase alphanumeric chars)
func looksLikeGUID(s string) bool {
	if len(s) < 20 {
		return false
	}
	for _, ch := range s {
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

func truncatePromptPart(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

// historyPath returns the path to the REPL history file
func historyPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "thymer", "history")
}

// splitArgs splits a command line into arguments, respecting quoted strings
func splitArgs(line string) []string {
	var args []string
	var current strings.Builder
	inSingle := false
	inDouble := false

	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case ch == ' ' && !inSingle && !inDouble:
			if current.Len() > 0 {
				args = append(args, current.String())
				current.Reset()
			}
		default:
			current.WriteByte(ch)
		}
	}
	if current.Len() > 0 {
		args = append(args, current.String())
	}
	return args
}

// resetGlobalFlags resets all global flag variables to their defaults before each REPL command
func resetGlobalFlags() {
	jsonOutput = false
	verbose = false
	quietOutput = false
	workspaceFlag = ""
	collectionFlag = ""
	// bridgePort and noColor are session-level, don't reset
}

// runREPL starts the interactive command loop
func runREPL() {
	inREPL = true
	histPath := historyPath()
	// Ensure directory exists for history file
	if histPath != "" {
		os.MkdirAll(filepath.Dir(histPath), 0755)
	}

	rl, err := readline.NewFromConfig(&readline.Config{
		Prompt:            replPrompt(),
		HistoryFile:       histPath,
		AutoComplete:      buildCompleter(),
		InterruptPrompt:   "^C",
		EOFPrompt:         "exit",
		HistorySearchFold: true,
	})
	if err != nil {
		log.Printf("Failed to initialize REPL: %v", err)
		log.Println("Falling back to non-interactive mode. Waiting for connections...")
		select {}
	}
	defer rl.Close()

	// Redirect log output through readline so background goroutine logs
	// don't corrupt the prompt
	log.SetOutput(rl.Stderr())

	fmt.Println()
	fmt.Println(styleCount.Render("  Interactive mode. Type 'help' for commands, 'exit' to quit."))
	fmt.Println()

	// Background goroutine: refresh the prompt once a browser connects
	// and name resolution succeeds (so GUIDs turn into names automatically).
	// Stops polling once all GUIDs in the prompt are resolved.
	go func() {
		lastPrompt := replPrompt()
		for {
			time.Sleep(5 * time.Second)
			ctx := loadContext()
			hasUnresolved := false
			if ctx.Workspace != "" && promptNameCache["workspace:"+ctx.Workspace] == "" && looksLikeGUID(ctx.Workspace) {
				hasUnresolved = true
			}
			if ctx.Collection != "" && promptNameCache["collection:"+ctx.Collection] == "" && looksLikeGUID(ctx.Collection) {
				hasUnresolved = true
			}
			if !hasUnresolved && len(getConnectedOrgs()) > 0 {
				// Everything resolved and connected — do one last refresh and stop
				newPrompt := replPrompt()
				if newPrompt != lastPrompt {
					lastPrompt = newPrompt
					rl.SetPrompt(newPrompt)
					rl.Refresh()
				}
				return
			}
			newPrompt := replPrompt()
			if newPrompt != lastPrompt {
				lastPrompt = newPrompt
				rl.SetPrompt(newPrompt)
				rl.Refresh()
			}
		}
	}()

	for {
		line, err := rl.Readline()
		if err == readline.ErrInterrupt {
			// Ctrl-C: if line is empty, hint at exit; otherwise just cancel current input
			continue
		}
		if err == io.EOF {
			fmt.Println()
			fmt.Println(styleCount.Render("  Bye!"))
			os.Exit(0)
		}

		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Handle built-in REPL commands
		lower := strings.ToLower(line)
		switch {
		case lower == "exit" || lower == "quit":
			fmt.Println(styleCount.Render("  Bye!"))
			os.Exit(0)
		case lower == "clear":
			fmt.Print("\033[2J\033[H") // ANSI clear screen + move cursor to top
			continue
		case lower == "logo":
			printBanner()
			continue
		case lower == "help":
			// Show REPL-specific help
			fmt.Println()
			fmt.Println(styleHeader.Render("  Interactive Commands"))
			fmt.Println()
			fmt.Println("  All CLI commands work here without the 'thymer' prefix.")
			fmt.Println("  Examples:")
			fmt.Println(styleCount.Render("    workspace list"))
			fmt.Println(styleCount.Render("    page show <guid>"))
			fmt.Println(styleCount.Render("    search \"meeting notes\""))
			fmt.Println(styleCount.Render("    journal"))
			fmt.Println()
			fmt.Println(styleHeader.Render("  Built-in"))
			fmt.Println()
			fmt.Println("  " + styleName.Render("help") + "          Show this help")
			fmt.Println("  " + styleName.Render("help <command>") + "  Show help for a specific command")
			fmt.Println("  " + styleName.Render("clear") + "         Clear screen")
			fmt.Println("  " + styleName.Render("logo") + "          Replay the startup animation")
			fmt.Println("  " + styleName.Render("exit") + "          Quit (also: quit, Ctrl-D)")
			fmt.Println()

			// Also show cobra commands
			fmt.Println(styleHeader.Render("  Available Commands"))
			fmt.Println()
			for _, cmd := range rootCmd.Commands() {
				if cmd.Hidden || cmd.Name() == "mcp" || cmd.Name() == "completion" {
					continue
				}
				name := cmd.Name()
				if len(cmd.Aliases) > 0 {
					name += " (" + strings.Join(cmd.Aliases, ", ") + ")"
				}
				fmt.Printf("  %-28s %s\n", styleName.Render(name), cmd.Short)
			}
			fmt.Println()
			continue
		}

		// Parse and execute as a cobra command
		args := splitArgs(line)
		if len(args) > 0 && args[0] == "mcp" {
			fmt.Println(styleWarn.Render("  MCP server is already running"))
			continue
		}
		executeREPLCommand(rl, args)

		// Clear name cache if context may have changed
		if len(args) > 0 && (args[0] == "use" || args[0] == "context") {
			promptNameCache = map[string]string{}
		}

		// Update prompt in case context changed (e.g. after 'use workspace')
		rl.SetPrompt(replPrompt())
	}
}

// resetCommandFlags walks the command tree and marks all flags as unchanged,
// so cobra will re-parse them from args on next Execute()
func resetCommandFlags(cmd *cobra.Command) {
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		f.Changed = false
	})
	cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		f.Changed = false
	})
	for _, sub := range cmd.Commands() {
		resetCommandFlags(sub)
	}
}

// executeREPLCommand runs a cobra command with panic recovery for exitCLI()
func executeREPLCommand(_ *readline.Instance, args []string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(cliExit); ok {
				// Command called exitCLI() — just continue the REPL
				return
			}
			// Unexpected panic — print it but keep the REPL alive
			fmt.Println(styleError.Render(fmt.Sprintf("  Internal error: %v", r)))
		}
	}()

	resetGlobalFlags()
	resetCommandFlags(rootCmd)
	rootCmd.SetArgs(args)
	rootCmd.Execute()
}
