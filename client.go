package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// callTool sends a tools/call JSON-RPC request to a running thymercli instance
// and returns the raw text content from the response.
func callTool(port int, toolName string, args map[string]interface{}) (string, error) {
	params := ToolCallParams{
		Name:      toolName,
		Arguments: args,
	}
	paramsBytes, _ := json.Marshal(params)

	req := JSONRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/call",
		Params:  paramsBytes,
	}
	reqBytes, _ := json.Marshal(req)

	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	resp, err := http.Post(url, "application/json", bytes.NewReader(reqBytes))
	if err != nil {
		return "", fmt.Errorf("cannot connect to thymercli on port %d. Start it first by running 'thymercli' (or 'thymercli mcp') and keep it open", port)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %v", err)
	}

	var rpcResp JSONRPCResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return "", fmt.Errorf("failed to parse response: %v", err)
	}

	if rpcResp.Error != nil {
		return "", fmt.Errorf("server error: %s", rpcResp.Error.Message)
	}

	var toolResult ToolCallResult
	if err := json.Unmarshal(rpcResp.Result, &toolResult); err != nil {
		return "", fmt.Errorf("failed to parse tool result: %v", err)
	}

	if toolResult.IsError || len(toolResult.Content) == 0 {
		errText := "unknown error"
		if len(toolResult.Content) > 0 {
			errText = toolResult.Content[0].Text
		}
		return "", fmt.Errorf("%s", errText)
	}

	return toolResult.Content[0].Text, nil
}
