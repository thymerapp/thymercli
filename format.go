package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	styleHeader   = lipgloss.NewStyle().Foreground(colorCyan).Bold(true)
	styleGUID     = lipgloss.NewStyle().Foreground(colorDim)
	styleName     = lipgloss.NewStyle().Foreground(colorWhite).Bold(true)
	styleCount    = lipgloss.NewStyle().Foreground(colorDim)
	styleProperty = lipgloss.NewStyle().Foreground(lipgloss.Color("#a5d6ff"))
)

// printTable prints a simple table with a header and rows.
// Each row is a slice of strings matching the headers.
func printTable(headers []string, rows [][]string) {
	if len(rows) == 0 {
		fmt.Println(styleCount.Render("  (none)"))
		return
	}

	// Calculate column widths
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if i < len(widths) && len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}

	// Print header
	headerLine := "  "
	for i, h := range headers {
		headerLine += padRight(h, widths[i]) + "  "
	}
	fmt.Println(styleHeader.Render(headerLine))

	// Print separator
	sepLine := "  "
	for i := range headers {
		sepLine += strings.Repeat("─", widths[i]) + "  "
	}
	fmt.Println(styleGUID.Render(sepLine))

	// Print rows
	for _, row := range rows {
		line := "  "
		for i, cell := range row {
			if i < len(widths) {
				line += padRight(cell, widths[i]) + "  "
			}
		}
		fmt.Println(line)
	}
}

func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

// printJSON pretty-prints a JSON string
func printJSON(text string) {
	// Try to re-indent it nicely
	var v interface{}
	if json.Unmarshal([]byte(text), &v) == nil {
		out, err := json.MarshalIndent(v, "", "  ")
		if err == nil {
			fmt.Println(string(out))
			return
		}
	}
	fmt.Println(text)
}

// exitWithError prints a styled error and exits
func printError(msg string) {
	fmt.Println(styleError.Render("  ✗ ") + msg)
}

// printOK prints a styled success message
func printOK(msg string) {
	fmt.Println(styleSuccess.Render("  ✓ ") + msg)
}

// joinArgs joins command arguments with spaces (for multi-word names)
func joinArgs(args []string) string {
	return strings.Join(args, " ")
}

