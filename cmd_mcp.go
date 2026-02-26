package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
)

var bridge = &Bridge{
	orgs:         make(map[string]*OrgConnection),
	pendingCalls: make(map[int]chan json.RawMessage),
}

var fileSyncer *FileSyncer

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		// As the tool runs locally and manually, we're not filtering origins.
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		return true
	},
}

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Start the MCP server (default)",
	Long:  "Start the MCP HTTP server and WebSocket server for browser connections. This is the default command when no subcommand is specified.",
	Run: func(cmd *cobra.Command, args []string) {
		runMCPServer()
	},
}

func init() {
	// Register mcp flags on both mcpCmd AND rootCmd so they work when called
	// as `thymercli mcp --ws-port 3000` or `thymercli --ws-port 3000`
	for _, cmd := range []*cobra.Command{mcpCmd, rootCmd} {
		cmd.Flags().IntVar(&wsPort, "ws-port", 13101, "Port for WebSocket server (browser connection)")
		cmd.Flags().StringVar(&syncDir, "markdown-mirror", "", "Mirror workspace content as markdown files to this directory (continuously updated)")
		cmd.Flags().IntVar(&syncIntervalSec, "markdown-mirror-interval", 30, "Interval in seconds between markdown mirror updates")
		cmd.Flags().BoolVar(&noREPL, "no-repl", false, "Disable interactive REPL (run as headless daemon)")
	}

	rootCmd.AddCommand(mcpCmd)
}

var (
	wsPort          int
	syncDir         string
	syncIntervalSec int
)

func runMCPServer() {
	if inREPL {
		fmt.Println(styleWarn.Render("  MCP server is already running"))
		return
	}

	// Wrap log output so it doesn't corrupt the banner animation
	log.SetOutput(&bannerAwareWriter{inner: os.Stderr})

	// Initialize file syncer if --markdown-mirror is set
	if syncDir != "" {
		absDir, err := filepath.Abs(syncDir)
		if err != nil {
			log.Fatalf("Invalid sync directory path: %v", err)
		}
		fileSyncer = newFileSyncer(absDir)
		if err := fileSyncer.initDir(); err != nil {
			log.Fatalf("Failed to initialize sync directory: %v", err)
		}
		fileSyncer.scanExistingFiles()
	}

	// Bind ports first — fail fast if already in use, before showing the banner
	mcpAddr := fmt.Sprintf("127.0.0.1:%d", bridgePort)
	mcpListener, err := net.Listen("tcp", mcpAddr)
	if err != nil {
		log.Fatalf("MCP server error: %v", err)
	}

	wsAddr := fmt.Sprintf("127.0.0.1:%d", wsPort)
	wsListener, err := net.Listen("tcp", wsAddr)
	if err != nil {
		mcpListener.Close()
		log.Fatalf("WebSocket server error: %v", err)
	}

	// Start serving in background — server is live before the animation starts
	wsMux := http.NewServeMux()
	wsMux.HandleFunc("/ws", handleBrowserWebSocket)
	go func() {
		if err := http.Serve(wsListener, wsMux); err != nil {
			log.Fatalf("WebSocket server error: %v", err)
		}
	}()

	mcpMux := http.NewServeMux()
	mcpMux.HandleFunc("/", handleMCP)
	mcpMux.HandleFunc("/mcp", handleMCP) // alias if agents expect it
	mcpMux.HandleFunc("/blob/download", handleBlobDownload)
	mcpMux.HandleFunc("/blob/upload", handleBlobUpload)
	go func() {
		if err := http.Serve(mcpListener, mcpMux); err != nil {
			log.Fatalf("MCP server error: %v", err)
		}
	}()

	// Print server info immediately so the user knows it's running
	if !quietOutput {
		fmt.Println()
		fmt.Println(styleLabel.Render("  MCP server  ") + styleValue.Render(fmt.Sprintf("http://127.0.0.1:%d", bridgePort)))
		fmt.Println(styleCount.Render(fmt.Sprintf("  Internal WebSocket  ws://127.0.0.1:%d/ws", wsPort)))
		if fileSyncer != nil {
			fmt.Println(styleLabel.Render("  Markdown    ") + styleValue.Render(fmt.Sprintf("%s (every %ds)", fileSyncer.dir, syncIntervalSec)))
			fmt.Println(styleCount.Render("  Markdown mirror is experimental. Some features like file attachments are not yet included yet."))
		}
		fmt.Println()
	}

	// Animate the logo (servers are already accepting connections)
	printBanner()

	fmt.Println(styleValue.Render("  MCP server is running.") + " AI agents and MCP clients can now connect.")
	fmt.Println(styleCount.Render("  The MCP will stay active until you exit/close this utility."))
	fmt.Println(styleCount.Render("  You can type commands here, or use the CLI from another terminal."))
	fmt.Println(styleCount.Render("  Type 'help' for a list of commands."))
	fmt.Println()
	log.Println("Waiting for browser clients to connect...")

	if noREPL {
		select {} // Block forever in headless mode
	}

	runREPL()
}

// --- FileSyncer methods ---

func newFileSyncer(dir string) *FileSyncer {
	return &FileSyncer{
		dir:        dir,
		knownFiles: make(map[string]map[string]int64),
		triggerCh:  make(chan chan error, 1),
	}
}

// Initialize the sync directory (create base dir only; workspace subdirs created on demand)
func (fs *FileSyncer) initDir() error {
	if err := os.MkdirAll(fs.dir, 0755); err != nil {
		return fmt.Errorf("failed to create sync directory %s: %v", fs.dir, err)
	}
	return nil
}

// Scan existing workspace subdirectories to rebuild the knownFiles map on startup.
// Parses YAML frontmatter for guid and uses file modification time.
// The workspace GUID is extracted from the directory name (format: Name-GUID).
func (fs *FileSyncer) scanExistingFiles() {
	topEntries, err := os.ReadDir(fs.dir)
	if err != nil {
		log.Printf("[mdmirror] Failed to read sync directory: %v", err)
		return
	}
	count := 0
	for _, topEntry := range topEntries {
		if !topEntry.IsDir() {
			continue
		}
		dirName := topEntry.Name()
		// Extract workspace GUID from directory name (format: Name-GUID)
		wsGuid := extractWorkspaceGuidFromDirName(dirName)
		if wsGuid == "" {
			continue
		}
		wsDir := filepath.Join(fs.dir, dirName)
		entries, err := os.ReadDir(wsDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
				continue
			}
			fullPath := filepath.Join(wsDir, entry.Name())
			data, err := os.ReadFile(fullPath)
			if err != nil {
				continue
			}
			guid := extractGuidFromFrontmatter(string(data))
			if guid == "" {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if fs.knownFiles[wsGuid] == nil {
				fs.knownFiles[wsGuid] = make(map[string]int64)
			}
			fs.knownFiles[wsGuid][guid] = info.ModTime().Unix()
			count++
		}
	}
	if count > 0 {
		log.Printf("[mdmirror] Found %d existing markdown files across workspace directories", count)
	}
}

// Extract workspace GUID from directory name. The format is "Name-GUID" where
// GUID is the last hyphen-separated segment (GUIDs don't contain hyphens in Thymer).
func extractWorkspaceGuidFromDirName(dirName string) string {
	idx := strings.LastIndex(dirName, "-")
	if idx < 0 || idx == len(dirName)-1 {
		return ""
	}
	return dirName[idx+1:]
}

// Extract guid from YAML frontmatter in markdown content
func extractGuidFromFrontmatter(content string) string {
	if len(content) < 4 || content[:4] != "---\n" {
		return ""
	}
	end := -1
	for i := 4; i < len(content)-3; i++ {
		if content[i] == '\n' && content[i+1] == '-' && content[i+2] == '-' && content[i+3] == '-' {
			end = i
			break
		}
	}
	if end < 0 {
		return ""
	}
	frontmatter := content[4:end]
	for _, line := range splitLines(frontmatter) {
		if len(line) > 6 && line[:6] == "guid: " {
			return line[6:]
		}
	}
	return ""
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// Run a single sync cycle: call export_workspace_markdown and write/move files
func (fs *FileSyncer) sync(orgKey string) error {
	workspaces, err := discoverWorkspaces(orgKey)
	if err != nil {
		return fmt.Errorf("failed to discover workspaces: %v", err)
	}

	if verbose {
		log.Printf("[mdmirror] Discovered %d workspace(s) for %s", len(workspaces), orgKey)
	}

	for _, ws := range workspaces {
		if err := fs.syncWorkspace(orgKey, ws); err != nil {
			// Don't log access-denied errors — just skip workspaces we can't access
			if strings.Contains(err.Error(), "access") || strings.Contains(err.Error(), "disabled") {
				if verbose {
					log.Printf("[mdmirror] Skipping workspace %s (%s): %v", ws.Name, ws.GUID, err)
				}
				continue
			}
			log.Printf("[mdmirror] Error syncing workspace %s (%s): %v", ws.Name, ws.GUID, err)
		}
	}
	return nil
}

// Sync a single workspace into its own subdirectory under the sync root
func (fs *FileSyncer) syncWorkspace(orgKey string, ws WorkspaceInfo) error {
	wsDirName := workspaceDirName(ws.Name, ws.GUID)
	wsDir := filepath.Join(fs.dir, wsDirName)
	if !isPathWithinDir(fs.dir, wsDir) {
		return fmt.Errorf("workspace directory name resolves outside sync dir: %s", wsDirName)
	}

	fs.mu.Lock()
	wsKnown := fs.knownFiles[ws.GUID]
	knownCopy := make(map[string]interface{})
	for k, v := range wsKnown {
		knownCopy[k] = v
	}
	fs.mu.Unlock()

	if verbose {
		log.Printf("[mdmirror] Syncing workspace %s (%s) → %s/ (%d known files)", ws.Name, ws.GUID, wsDirName, len(knownCopy))
	}

	respBytes, err := callBrowserTool(orgKey, "_internal_export_workspace_markdown", map[string]interface{}{
		"workspace":   ws.GUID,
		"known_files": knownCopy,
	})
	if err != nil {
		return fmt.Errorf("failed to call _internal_export_workspace_markdown: %v", err)
	}

	text, err := parseToolResultText(respBytes)
	if err != nil {
		return err
	}

	// The workspace may not be active in any tab - this is expected.
	// The user can open multiple tabs to sync multiple workspaces.
	if strings.Contains(text, "Workspace not active") {
		if verbose {
			log.Printf("[mdmirror] Workspace %s (%s) not active in any tab, skipping", ws.Name, ws.GUID)
		}
		return nil
	}

	var exportResult ExportResult
	if err := json.Unmarshal([]byte(text), &exportResult); err != nil {
		return fmt.Errorf("failed to parse export data: %v", err)
	}

	// Only create directories after confirming we have access to the workspace
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		return fmt.Errorf("failed to create workspace directory %s: %v", wsDirName, err)
	}
	trashedDir := filepath.Join(wsDir, "trashed")
	if err := os.MkdirAll(trashedDir, 0755); err != nil {
		return fmt.Errorf("failed to create trashed directory for %s: %v", wsDirName, err)
	}

	// Write updated files to the workspace directory
	written := 0
	for _, file := range exportResult.Files {
		filePath := filepath.Join(wsDir, file.Filename)
		if !isPathWithinDir(wsDir, filePath) {
			log.Printf("[mdmirror] Skipping file with unsafe path: %s", file.Filename)
			continue
		}
		if err := os.WriteFile(filePath, []byte(file.Content), 0644); err != nil {
			log.Printf("[mdmirror] Failed to write %s: %v", file.Filename, err)
			continue
		}
		if verbose {
			log.Printf("[mdmirror]   wrote %s/%s", wsDirName, file.Filename)
		}
		fs.mu.Lock()
		if fs.knownFiles[ws.GUID] == nil {
			fs.knownFiles[ws.GUID] = make(map[string]int64)
		}
		fs.knownFiles[ws.GUID][file.GUID] = file.Modified
		fs.mu.Unlock()
		written++
	}

	// Move trashed files to the trashed/ subdirectory
	trashed := 0
	for _, guid := range exportResult.Trash {
		filename := findFileByGuidInDir(wsDir, guid)
		if filename == "" {
			fs.mu.Lock()
			if fs.knownFiles[ws.GUID] != nil {
				delete(fs.knownFiles[ws.GUID], guid)
			}
			fs.mu.Unlock()
			continue
		}
		srcPath := filepath.Join(wsDir, filename)
		dstPath := filepath.Join(trashedDir, filename)
		if !isPathWithinDir(wsDir, srcPath) || !isPathWithinDir(trashedDir, dstPath) {
			log.Printf("[mdmirror] Skipping trash with unsafe path: %s", filename)
			continue
		}
		if err := os.Rename(srcPath, dstPath); err != nil {
			log.Printf("[mdmirror] Failed to move %s to trashed: %v", filename, err)
			continue
		}
		if verbose {
			log.Printf("[mdmirror]   trashed %s/%s", wsDirName, filename)
		}
		fs.mu.Lock()
		if fs.knownFiles[ws.GUID] != nil {
			delete(fs.knownFiles[ws.GUID], guid)
		}
		fs.mu.Unlock()
		trashed++
	}

	if written > 0 || trashed > 0 {
		log.Printf("[mdmirror] %s: wrote %d files, trashed %d (%d total records)", ws.Name, written, trashed, exportResult.TotalRecords)
	} else if verbose {
		log.Printf("[mdmirror] %s: no changes (%d total records)", ws.Name, exportResult.TotalRecords)
	}

	return nil
}

// isPathWithinDir checks that a resolved file path is inside the expected directory.
func isPathWithinDir(dir string, filePath string) bool {
	cleanDir := filepath.Clean(dir) + string(filepath.Separator)
	cleanPath := filepath.Clean(filePath)
	return strings.HasPrefix(cleanPath, cleanDir)
}

// Find a file in a directory that contains the given guid in its frontmatter
func findFileByGuidInDir(dir string, guid string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if extractGuidFromFrontmatter(string(data)) == guid {
			return entry.Name()
		}
	}
	return ""
}

// runSync executes a sync while holding the syncMu to prevent concurrent runs.
func (fs *FileSyncer) runSync(orgKey string) error {
	fs.syncMu.Lock()
	defer fs.syncMu.Unlock()
	return fs.sync(orgKey)
}

// triggerSync requests an immediate sync and waits for it to complete.
func (fs *FileSyncer) triggerSync() error {
	resultCh := make(chan error, 1)
	select {
	case fs.triggerCh <- resultCh:
		select {
		case err := <-resultCh:
			return err
		case <-time.After(180 * time.Second):
			return fmt.Errorf("sync timed out")
		}
	default:
		return fmt.Errorf("sync already in progress")
	}
}

// Start periodic sync for an organization
func (fs *FileSyncer) startSync(orgKey string) {
	log.Printf("[mdmirror] Starting file sync to %s for org %s", fs.dir, orgKey)

	time.Sleep(2 * time.Second)

	ticker := time.NewTicker(time.Duration(syncIntervalSec) * time.Second)
	defer ticker.Stop()

	doSync := func() {
		bridge.mu.RLock()
		_, connected := bridge.orgs[orgKey]
		bridge.mu.RUnlock()
		if !connected {
			return
		}
		if err := fs.runSync(orgKey); err != nil {
			log.Printf("[mdmirror] Error: %v", err)
		}
	}

	doSync()

	for {
		bridge.mu.RLock()
		_, connected := bridge.orgs[orgKey]
		bridge.mu.RUnlock()
		if !connected {
			log.Printf("[mdmirror] Org %s disconnected, stopping sync", orgKey)
			return
		}

		select {
		case <-ticker.C:
			doSync()
		case resultCh := <-fs.triggerCh:
			bridge.mu.RLock()
			_, connected := bridge.orgs[orgKey]
			bridge.mu.RUnlock()
			if !connected {
				resultCh <- fmt.Errorf("organization disconnected")
				return
			}
			err := fs.runSync(orgKey)
			resultCh <- err
			ticker.Reset(time.Duration(syncIntervalSec) * time.Second)
		}
	}
}

// sanitizeDirName replaces non-alphanumeric characters with underscores for safe directory names
func sanitizeDirName(s string) string {
	result := make([]byte, 0, len(s))
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			result = append(result, byte(c))
		} else {
			result = append(result, '_')
		}
	}
	return string(result)
}

// workspaceDirName creates a safe directory name for a workspace: "Name-GUID"
func workspaceDirName(name string, guid string) string {
	safeName := sanitizeDirName(name)
	safeGuid := sanitizeDirName(guid)
	if safeGuid == "" {
		safeGuid = "unknown"
	}
	if safeName == "" {
		return safeGuid
	}
	return safeName + "-" + safeGuid
}

// --- WebSocket handler ---

func handleBrowserWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	log.Println("New browser connection, waiting for hello...")

	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, message, err := conn.ReadMessage()
	if err != nil {
		log.Printf("Failed to read hello message: %v", err)
		conn.Close()
		return
	}
	conn.SetReadDeadline(time.Time{})

	var hello BrowserHello
	if err := json.Unmarshal(message, &hello); err != nil || hello.Type != "hello" || hello.FullURL == "" {
		log.Printf("Invalid hello message: %v", err)
		conn.Close()
		return
	}

	orgKey := hello.FullURL // e.g. "acme.thymer.com" — unique per organization
	hostname := hello.Hostname
	fullURL := hello.FullURL
	orgID := hello.OrgID

	bridge.mu.Lock()
	if existing, ok := bridge.orgs[orgKey]; ok {
		log.Printf("Replacing existing connection for org: %s", fullURL)
		existing.Conn.Close()
	}
	bridge.orgs[orgKey] = &OrgConnection{
		Conn:     conn,
		Hostname: hostname,
		FullURL:  fullURL,
		OrgID:    orgID,
	}
	bridge.mu.Unlock()

	log.Printf("Organization connected: %s (id: %s)", fullURL, orgID)

	if fileSyncer != nil {
		go fileSyncer.startSync(orgKey)
	}

	defer func() {
		bridge.mu.Lock()
		if org, ok := bridge.orgs[orgKey]; ok && org.Conn == conn {
			delete(bridge.orgs, orgKey)
			log.Printf("Organization disconnected: %s", fullURL)
		}
		bridge.mu.Unlock()
		conn.Close()
	}()

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WebSocket read error for %s: %v", fullURL, err)
			}
			break
		}

		var resp JSONRPCResponse
		if err := json.Unmarshal(message, &resp); err != nil {
			log.Printf("Failed to parse browser response from %s: %v", fullURL, err)
			continue
		}

		var callID int
		switch id := resp.ID.(type) {
		case float64:
			callID = int(id)
		case int:
			callID = id
		default:
			log.Printf("Unexpected response ID type: %T", resp.ID)
			continue
		}

		bridge.mu.Lock()
		if ch, ok := bridge.pendingCalls[callID]; ok {
			ch <- message
			delete(bridge.pendingCalls, callID)
		}
		bridge.mu.Unlock()
	}
}

// --- WebSocket helpers ---

// Forward a tool call with a custom timeout
func forwardToOrgWithTimeout(orgKey string, req *JSONRPCRequest, timeout time.Duration) (json.RawMessage, error) {
	bridge.mu.RLock()
	org, ok := bridge.orgs[orgKey]
	bridge.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("organization '%s' is not connected", orgKey)
	}

	responseChan := make(chan json.RawMessage, 1)

	bridge.mu.Lock()
	bridge.nextCallID++
	callID := bridge.nextCallID
	bridge.pendingCalls[callID] = responseChan
	bridge.mu.Unlock()

	forwardReq := JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      callID,
		Method:  req.Method,
		Params:  req.Params,
	}

	reqBytes, err := json.Marshal(forwardReq)
	if err != nil {
		bridge.mu.Lock()
		delete(bridge.pendingCalls, callID)
		bridge.mu.Unlock()
		return nil, err
	}

	if err := org.Conn.WriteMessage(websocket.TextMessage, reqBytes); err != nil {
		bridge.mu.Lock()
		delete(bridge.pendingCalls, callID)
		bridge.mu.Unlock()
		return nil, err
	}

	select {
	case response := <-responseChan:
		return response, nil
	case <-time.After(timeout):
		bridge.mu.Lock()
		delete(bridge.pendingCalls, callID)
		bridge.mu.Unlock()
		return nil, fmt.Errorf("timeout waiting for response from %s", orgKey)
	}
}

// Call a tool on the browser side and return the raw JSON-RPC response.
func callBrowserTool(orgKey string, toolName string, args map[string]interface{}) (json.RawMessage, error) {
	params := ToolCallParams{
		Name:      toolName,
		Arguments: args,
	}
	paramsBytes, _ := json.Marshal(params)
	req := &JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "tools/call",
		Params:  paramsBytes,
	}
	return forwardToOrgWithTimeout(orgKey, req, 120*time.Second)
}

// Parse a tool call response into the text content string
func parseToolResultText(respBytes json.RawMessage) (string, error) {
	var resp JSONRPCResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return "", fmt.Errorf("failed to parse response: %v", err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("tool error: %s", resp.Error.Message)
	}
	var toolResult ToolCallResult
	if err := json.Unmarshal(resp.Result, &toolResult); err != nil {
		return "", fmt.Errorf("failed to parse tool result: %v", err)
	}
	if toolResult.IsError || len(toolResult.Content) == 0 {
		errText := "unknown error"
		if len(toolResult.Content) > 0 {
			errText = toolResult.Content[0].Text
		}
		return "", fmt.Errorf("tool error: %s", errText)
	}
	return toolResult.Content[0].Text, nil
}

// Discover available workspaces from the browser
func discoverWorkspaces(orgKey string) ([]WorkspaceInfo, error) {
	respBytes, err := callBrowserTool(orgKey, "list_workspaces", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	text, err := parseToolResultText(respBytes)
	if err != nil {
		return nil, err
	}
	var result ListWorkspacesResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		return nil, fmt.Errorf("failed to parse workspaces: %v", err)
	}
	workspaces := make([]WorkspaceInfo, len(result.Workspaces))
	for i, ws := range result.Workspaces {
		workspaces[i] = WorkspaceInfo{GUID: ws.GUID, Name: ws.Name}
	}
	return workspaces, nil
}

// Forward a tool call to a specific organization and wait for response
func forwardToOrg(orgKey string, req *JSONRPCRequest) (json.RawMessage, error) {
	return forwardToOrgWithTimeout(orgKey, req, 30*time.Second)
}

// Get connected organization keys (full URLs like "acme.thymer.com")
func getConnectedOrgs() []string {
	bridge.mu.RLock()
	defer bridge.mu.RUnlock()

	keys := make([]string, 0, len(bridge.orgs))
	for key := range bridge.orgs {
		keys = append(keys, key)
	}
	return keys
}

// Get connected organization details
func getConnectedOrgDetails() []map[string]string {
	bridge.mu.RLock()
	defer bridge.mu.RUnlock()

	details := make([]map[string]string, 0, len(bridge.orgs))
	for _, org := range bridge.orgs {
		details = append(details, map[string]string{
			"hostname": org.Hostname,
			"fullUrl":  org.FullURL,
			"orgId":    org.OrgID,
		})
	}
	return details
}

// resolveTargetOrg picks the right organization for a tool call.
// When multiple orgs are connected, it can auto-resolve from a workspace GUID.
// The organization parameter can be a full URL (e.g. "acme.thymer.com") or a short
// hostname (e.g. "acme"), but short hostnames must be unambiguous.
func resolveTargetOrg(orgParam interface{}, workspaceParam interface{}) (string, error) {
	orgs := getConnectedOrgs()

	if len(orgs) == 0 {
		return "", fmt.Errorf("no Thymer organizations are connected. Please open Thymer in your browser")
	}

	if orgParam != nil {
		if orgStr, ok := orgParam.(string); ok && orgStr != "" {
			// Try exact match on full URL first
			bridge.mu.RLock()
			_, exists := bridge.orgs[orgStr]
			bridge.mu.RUnlock()
			if exists {
				return orgStr, nil
			}

			// Try matching by short hostname (e.g. "acme" matches "acme.thymer.com")
			var matches []string
			bridge.mu.RLock()
			for key, org := range bridge.orgs {
				if org.Hostname == orgStr {
					matches = append(matches, key)
				}
			}
			bridge.mu.RUnlock()

			if len(matches) == 1 {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", fmt.Errorf("'%s' is ambiguous, multiple organizations match: %v. Use the full URL instead", orgStr, matches)
			}

			return "", fmt.Errorf("organization '%s' is not connected. Connected organizations: %v", orgStr, orgs)
		}
	}

	if len(orgs) == 1 {
		return orgs[0], nil
	}

	// Multiple orgs: try to resolve from workspace GUID
	if workspaceParam != nil {
		if wsStr, ok := workspaceParam.(string); ok && wsStr != "" {
			org := resolveOrgFromWorkspace(wsStr)
			if org != "" {
				return org, nil
			}
		}
	}

	return "", fmt.Errorf("multiple organizations are connected: %v. Specify a workspace with --workspace / -w (or 'use workspace <name>') to auto-resolve", orgs)
}

// resolveOrgFromWorkspace queries all connected orgs for their workspace lists
// and returns the org key (full URL) that owns the given workspace GUID or name.
func resolveOrgFromWorkspace(workspace string) string {
	orgs := getConnectedOrgs()
	if len(orgs) <= 1 {
		return ""
	}

	type result struct {
		org        string
		workspaces []struct {
			GUID string `json:"guid"`
			Name string `json:"name"`
		}
	}

	ch := make(chan result, len(orgs))
	params := ToolCallParams{Name: "list_workspaces", Arguments: map[string]interface{}{}}

	for _, org := range orgs {
		go func(o string) {
			paramsBytes, _ := json.Marshal(params)
			req := &JSONRPCRequest{JSONRPC: "2.0", Method: "tools/call", Params: paramsBytes}
			respBytes, err := forwardToOrg(o, req)
			if err != nil {
				ch <- result{org: o}
				return
			}
			var resp JSONRPCResponse
			if err := json.Unmarshal(respBytes, &resp); err != nil {
				ch <- result{org: o}
				return
			}
			if resp.Error != nil {
				ch <- result{org: o}
				return
			}
			var toolResult ToolCallResult
			if err := json.Unmarshal(resp.Result, &toolResult); err != nil {
				ch <- result{org: o}
				return
			}
			if len(toolResult.Content) == 0 {
				ch <- result{org: o}
				return
			}
			var data struct {
				Workspaces []struct {
					GUID string `json:"guid"`
					Name string `json:"name"`
				} `json:"workspaces"`
			}
			if err := json.Unmarshal([]byte(toolResult.Content[0].Text), &data); err != nil {
				ch <- result{org: o}
				return
			}
			ch <- result{org: o, workspaces: data.Workspaces}
		}(org)
	}

	// Check which org has the workspace (match by GUID or name, case-insensitive)
	wsLower := strings.ToLower(workspace)
	for i := 0; i < len(orgs); i++ {
		r := <-ch
		for _, ws := range r.workspaces {
			if ws.GUID == workspace || strings.ToLower(ws.Name) == wsLower {
				return r.org
			}
		}
	}
	return ""
}

// --- Built-in tools ---

func getBuiltinTools() []Tool {
	tools := []Tool{
		{
			Name:        "get_version",
			Description: "Get the Thymer CLI version information and list connected organizations",
			InputSchema: InputSchema{
				Type:                 "object",
				AdditionalProperties: false,
			},
		},
		{
			Name:        "list_connected_organizations",
			Description: "List all Thymer organizations currently connected. Use this to see which organizations are available before making other calls.",
			InputSchema: InputSchema{
				Type:                 "object",
				AdditionalProperties: false,
			},
		},
	}
	tools = append(tools, Tool{
		Name: "fetch_markdown_files",
		Description: "Trigger an immediate sync of workspace markdown files to disk and return the directory path. " +
			"Use this to get READ-ONLY filesystem access to the workspace for grepping, searching, and reading files. " +
			"Each workspace is exported as a directory of .md files with YAML frontmatter containing GUIDs and metadata. " +
			"IMPORTANT: The mirror is one-way (Thymer → disk), so only use for reading. Make changes to the workspace using the MCP tools instead. " +
			"To modify workspace data, use the MCP tools (create_record, update_line, insert_markdown, etc.) instead. " +
			"Note: this feature is experimental. Some features like file attachments are not yet included. " +
			"Requires thymercli to be started with --markdown-mirror <directory>.",
		InputSchema: InputSchema{
			Type:                 "object",
			AdditionalProperties: false,
		},
	})
	return tools
}

// Handle built-in tool calls (tools that don't need browser)
func handleBuiltinToolCall(name string, _ map[string]interface{}) (*ToolCallResult, bool) {
	switch name {
	case "get_version":
		orgs := getConnectedOrgDetails()
		orgsJson, _ := json.MarshalIndent(orgs, "", "  ")
		text := fmt.Sprintf("Thymer CLI v%s (Protocol: %s)\n\nConnected organizations: %s", Version, ProtocolVersion, string(orgsJson))
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: text}},
		}, true

	case "list_connected_organizations":
		orgs := getConnectedOrgDetails()
		if len(orgs) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: "No organizations are currently connected. Please open Thymer in your browser."}},
			}, true
		}
		orgsJson, _ := json.MarshalIndent(orgs, "", "  ")
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: string(orgsJson)}},
		}, true

	case "fetch_markdown_files":
		if fileSyncer == nil {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: "Markdown mirror is not enabled. Start thymercli with --markdown-mirror <directory> to enable it. This will continuously mirror all workspace records as .md files to the specified directory, allowing you to grep and read workspace content directly from the filesystem."}},
				IsError: true,
			}, true
		}
		if err := fileSyncer.triggerSync(); err != nil {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Sync completed with error: %v\n\nFiles directory: %s", err, fileSyncer.dir)}},
			}, true
		}
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Sync complete. Markdown files are at: %s\n\nEach workspace has its own subdirectory. Note, the markdown mirror is one-way (Thymer → disk), so only use for reading. Use MCP tools to make changes to the workspace. Note: this feature is experimental. Some features like file attachments are not yet included.", fileSyncer.dir)}},
		}, true
	}

	return nil, false
}

// Tools that should be forwarded to ALL connected orgs and have results merged
var broadcastTools = map[string]bool{
	"list_workspaces": true,
}

// Handle tool calls - either builtin or forwarded to browser
func handleToolCall(params ToolCallParams) (*ToolCallResult, error) {
	if verbose {
		log.Printf("[TOOL CALL] %s", params.Name)
	}

	if result, handled := handleBuiltinToolCall(params.Name, params.Arguments); handled {
		return result, nil
	}

	// Tools like list_workspaces should query all connected orgs
	if broadcastTools[params.Name] {
		orgParam := params.Arguments["organization"]
		if orgParam == nil || orgParam == "" {
			return handleBroadcastToolCall(params)
		}
	}

	orgParam := params.Arguments["organization"]
	targetOrg, err := resolveTargetOrg(orgParam, params.Arguments["workspace"])
	if err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: err.Error()}},
			IsError: true,
		}, nil
	}

	// Intercept file tools: return HTTP URLs instead of base64 data
	if result, handled := handleBlobToolCall(params, targetOrg); handled {
		return result, nil
	}

	paramsBytes, _ := json.Marshal(params)
	req := &JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "tools/call",
		Params:  paramsBytes,
	}

	respBytes, err := forwardToOrg(targetOrg, req)
	if err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Error forwarding to %s: %v", targetOrg, err)}},
			IsError: true,
		}, nil
	}

	if verbose {
		log.Printf("[RESPONSE] %s: %d bytes from Thymer", params.Name, len(respBytes))
	}

	var resp JSONRPCResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return nil, err
	}

	if resp.Error != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: resp.Error.Message}},
			IsError: true,
		}, nil
	}

	var result ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// handleBroadcastToolCall forwards a tool call to all connected orgs and merges results.
// Used for tools like list_workspaces that should aggregate across organizations.
func handleBroadcastToolCall(params ToolCallParams) (*ToolCallResult, error) {
	orgs := getConnectedOrgs()
	if len(orgs) == 0 {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: "no Thymer organizations are connected. Please open Thymer in your browser"}},
			IsError: true,
		}, nil
	}

	// If only one org, just forward normally
	if len(orgs) == 1 {
		return handleSingleOrgToolCall(params, orgs[0])
	}

	// Forward to all orgs and collect results
	type orgResult struct {
		org  string
		text string
		err  error
	}
	ch := make(chan orgResult, len(orgs))

	for _, org := range orgs {
		go func(o string) {
			paramsBytes, _ := json.Marshal(params)
			req := &JSONRPCRequest{
				JSONRPC: "2.0",
				Method:  "tools/call",
				Params:  paramsBytes,
			}
			respBytes, err := forwardToOrg(o, req)
			if err != nil {
				ch <- orgResult{org: o, err: err}
				return
			}
			var resp JSONRPCResponse
			if err := json.Unmarshal(respBytes, &resp); err != nil {
				ch <- orgResult{org: o, err: err}
				return
			}
			if resp.Error != nil {
				ch <- orgResult{org: o, err: fmt.Errorf("%s", resp.Error.Message)}
				return
			}
			var result ToolCallResult
			if err := json.Unmarshal(resp.Result, &result); err != nil {
				ch <- orgResult{org: o, err: err}
				return
			}
			// Extract text from result
			if len(result.Content) > 0 {
				ch <- orgResult{org: o, text: result.Content[0].Text}
			} else {
				ch <- orgResult{org: o, text: "{}"}
			}
		}(org)
	}

	// Collect results and merge workspace lists, tagging each workspace with its org
	var allWorkspaces []json.RawMessage
	var activeGuid string
	var hint string

	for i := 0; i < len(orgs); i++ {
		r := <-ch
		if r.err != nil {
			if verbose {
				log.Printf("[BROADCAST] error from %s: %v", r.org, r.err)
			}
			continue
		}
		// Parse the workspace list from this org's response
		var data struct {
			Workspaces          []json.RawMessage `json:"workspaces"`
			ActiveWorkspaceGUID string            `json:"active_workspace_guid"`
			Hint                string            `json:"hint"`
		}
		if err := json.Unmarshal([]byte(r.text), &data); err != nil {
			if verbose {
				log.Printf("[BROADCAST] parse error from %s: %v", r.org, err)
			}
			continue
		}
		// Inject organization URL into each workspace entry
		for _, wsRaw := range data.Workspaces {
			var wsMap map[string]interface{}
			if json.Unmarshal(wsRaw, &wsMap) == nil {
				wsMap["organization"] = r.org
				tagged, _ := json.Marshal(wsMap)
				allWorkspaces = append(allWorkspaces, tagged)
			} else {
				allWorkspaces = append(allWorkspaces, wsRaw)
			}
		}
		if data.ActiveWorkspaceGUID != "" {
			activeGuid = data.ActiveWorkspaceGUID
		}
		if data.Hint != "" {
			hint = data.Hint
		}
	}

	// Build merged result
	merged := map[string]interface{}{
		"workspaces":            allWorkspaces,
		"active_workspace_guid": activeGuid,
		"hint":                  hint,
	}
	mergedBytes, _ := json.Marshal(merged)

	return &ToolCallResult{
		Content: []ContentItem{{Type: "text", Text: string(mergedBytes)}},
	}, nil
}

// handleSingleOrgToolCall forwards to a specific org and returns the result
func handleSingleOrgToolCall(params ToolCallParams, org string) (*ToolCallResult, error) {
	paramsBytes, _ := json.Marshal(params)
	req := &JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "tools/call",
		Params:  paramsBytes,
	}
	respBytes, err := forwardToOrg(org, req)
	if err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Error forwarding to %s: %v", org, err)}},
			IsError: true,
		}, nil
	}
	var resp JSONRPCResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: resp.Error.Message}},
			IsError: true,
		}, nil
	}
	var result ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// --- MCP HTTP handlers ---

func handleMCP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" {
		// For now, accept any origin on localhost
	}

	switch r.Method {
	case "POST":
		handleMCPPost(w, r)
	case "GET":
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming not supported", http.StatusInternalServerError)
			return
		}
		<-r.Context().Done()
		flusher.Flush()
	case "DELETE":
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func handleMCPPost(w http.ResponseWriter, r *http.Request) {
	var req JSONRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSONRPCError(w, nil, -32700, "Parse error", nil)
		return
	}

	if req.JSONRPC != "2.0" {
		sendJSONRPCError(w, req.ID, -32600, "Invalid Request", nil)
		return
	}

	switch req.Method {
	case "initialize":
		handleInitialize(w, &req)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		handleToolsList(w, &req)
	case "tools/call":
		handleToolsCall(w, &req)
	case "ping":
		sendJSONRPCResult(w, req.ID, json.RawMessage(`{}`))
	default:
		sendJSONRPCError(w, req.ID, -32601, "Method not found", nil)
	}
}

func handleInitialize(w http.ResponseWriter, req *JSONRPCRequest) {
	var params InitializeParams
	if req.Params != nil {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			sendJSONRPCError(w, req.ID, -32602, "Invalid params", nil)
			return
		}
	}

	result := InitializeResult{
		ProtocolVersion: ProtocolVersion,
		Capabilities: ServerCapability{
			Tools: &ToolsCapability{
				ListChanged: true,
			},
		},
		ServerInfo: ServerInfo{
			Name:    "thymercli",
			Version: fullVersion(),
		},
		Instructions: "Thymer MCP Server - Connect your AI agent to Thymer for task management. Multiple Thymer organizations can be connected simultaneously. Use list_connected_organizations to see what's available. Call data_help to get a reference of all data types used by the MCP tools.",
	}

	resultBytes, _ := json.Marshal(result)

	bridge.mu.Lock()
	bridge.sessionID = fmt.Sprintf("thymer-%d", time.Now().UnixNano())
	bridge.initialized = true
	sessionID := bridge.sessionID
	bridge.mu.Unlock()

	w.Header().Set("MCP-Session-Id", sessionID)
	sendJSONRPCResult(w, req.ID, resultBytes)
}

func handleToolsList(w http.ResponseWriter, req *JSONRPCRequest) {
	tools := getBuiltinTools()
	if verbose {
		log.Printf("[TOOLS LIST] Starting with %d builtin tools", len(tools))
	}

	bridge.mu.RLock()
	orgKeys := make([]string, 0, len(bridge.orgs))
	for key := range bridge.orgs {
		orgKeys = append(orgKeys, key)
	}
	bridge.mu.RUnlock()

	for _, orgKey := range orgKeys {
		forwardReq := &JSONRPCRequest{
			JSONRPC: "2.0",
			Method:  "tools/list",
		}
		respBytes, err := forwardToOrg(orgKey, forwardReq)
		if err == nil {
			var resp JSONRPCResponse
			if json.Unmarshal(respBytes, &resp) == nil && resp.Result != nil {
				var browserTools ToolsListResult
				if json.Unmarshal(resp.Result, &browserTools) == nil {
					if verbose {
						log.Printf("[TOOLS LIST] Got %d tools from %s (%d bytes)", len(browserTools.Tools), orgKey, len(respBytes))
					}
					for i := range browserTools.Tools {
						tool := &browserTools.Tools[i]
						if tool.InputSchema.Properties == nil {
							tool.InputSchema.Properties = make(map[string]interface{})
						}
						tool.InputSchema.Properties["organization"] = map[string]interface{}{
							"type":        "string",
							"description": fmt.Sprintf("Target organization (full URL or short hostname). Connected: %v. Required if multiple orgs connected.", orgKeys),
						}
						tool.Description = fmt.Sprintf("[%s] %s", orgKey, tool.Description)
					}
					tools = append(tools, browserTools.Tools...)
				}
			}
		} else if verbose {
			log.Printf("[TOOLS LIST] Error getting tools from %s: %v", orgKey, err)
		}
	}

	result := ToolsListResult{Tools: tools}
	resultBytes, _ := json.Marshal(result)
	if verbose {
		log.Printf("[TOOLS LIST] Returning %d total tools (%d bytes)", len(tools), len(resultBytes))
	}
	sendJSONRPCResult(w, req.ID, resultBytes)
}

func handleToolsCall(w http.ResponseWriter, req *JSONRPCRequest) {
	var params ToolCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		sendJSONRPCError(w, req.ID, -32602, "Invalid params", nil)
		return
	}

	result, err := handleToolCall(params)
	if err != nil {
		sendJSONRPCError(w, req.ID, -32603, err.Error(), nil)
		return
	}

	resultBytes, _ := json.Marshal(result)
	sendJSONRPCResult(w, req.ID, resultBytes)
}

func sendJSONRPCResult(w http.ResponseWriter, id interface{}, result json.RawMessage) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func sendJSONRPCError(w http.ResponseWriter, id interface{}, code int, message string, data interface{}) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &JSONRPCError{
			Code:    code,
			Message: message,
			Data:    data,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// suppress "unused" lint for the sync.Mutex usage
var _ = sync.Mutex{}
