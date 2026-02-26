package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/spf13/cobra"
)

var stdioCmd = &cobra.Command{
	Use:   "stdio",
	Short: "Run as stdio MCP proxy (for Claude Desktop and other stdio-only MCP clients)",
	Long: `Start a stdio-to-HTTP proxy that reads JSON-RPC messages from stdin and
forwards them to a running thymercli MCP server over HTTP.

This allows MCP clients that only support stdio transport (like Claude Desktop)
to connect to Thymer. The main thymercli instance must already be running.

Example Claude Desktop configuration:

  {
    "mcpServers": {
      "thymer": {
        "command": "/path/to/thymercli",
        "args": ["stdio"]
      }
    }
  }`,
	Run: func(cmd *cobra.Command, args []string) {
		runStdioProxy()
	},
}

func init() {
	rootCmd.AddCommand(stdioCmd)
}

func runStdioProxy() {
	mcpURL := fmt.Sprintf("http://127.0.0.1:%d/mcp", bridgePort)

	// Verify the HTTP server is reachable before entering the read loop
	if err := checkHTTPServer(mcpURL); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		fmt.Fprintf(os.Stderr, "Start thymercli first (run 'thymercli mcp' in another terminal), then use 'thymercli stdio'.\n")
		os.Exit(1)
	}

	log.SetOutput(os.Stderr)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}

		// Validate it's JSON before forwarding
		var msg json.RawMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			log.Printf("[stdio] ignoring non-JSON input: %v", err)
			continue
		}

		respBody, err := forwardHTTP(mcpURL, line)
		if err != nil {
			// Try to extract the request ID for a proper JSON-RPC error response
			var req struct {
				ID interface{} `json:"id"`
			}
			json.Unmarshal(line, &req)
			errResp := JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &JSONRPCError{
					Code:    -32000,
					Message: fmt.Sprintf("Failed to reach thymercli HTTP server: %v", err),
				},
			}
			errBytes, _ := json.Marshal(errResp)
			os.Stdout.Write(errBytes)
			os.Stdout.Write([]byte("\n"))
			continue
		}

		// Notifications (no id) may return 202 with no body
		if len(respBody) == 0 {
			continue
		}

		os.Stdout.Write(respBody)
		os.Stdout.Write([]byte("\n"))
	}

	if err := scanner.Err(); err != nil {
		log.Printf("[stdio] stdin read error: %v", err)
	}
}

func checkHTTPServer(mcpURL string) error {
	pingReq := JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "ping",
	}
	reqBytes, _ := json.Marshal(pingReq)

	resp, err := http.Post(mcpURL, "application/json", bytes.NewReader(reqBytes))
	if err != nil {
		return fmt.Errorf("cannot connect to thymercli MCP server on port %d — is it running?", bridgePort)
	}
	resp.Body.Close()
	return nil
}

func forwardHTTP(mcpURL string, body []byte) ([]byte, error) {
	resp, err := http.Post(mcpURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusAccepted {
		return nil, nil
	}

	return io.ReadAll(resp.Body)
}
