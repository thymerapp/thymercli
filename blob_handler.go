package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
)

// handleBlobToolCall intercepts download_file and upload_file MCP tool calls.
// Instead of pumping large base64 data through the MCP/LLM context, it returns
// HTTP URLs. The MCP client can then use curl or similar to transfer files
// without loading binary data into the token context.
func handleBlobToolCall(params ToolCallParams, targetOrg string) (*ToolCallResult, bool) {
	switch params.Name {
	case "download_file":
		return handleDownloadFileTool(params, targetOrg), true
	case "upload_file":
		return handleUploadFileTool(params, targetOrg), true
	}
	return nil, false
}

func handleDownloadFileTool(params ToolCallParams, targetOrg string) *ToolCallResult {
	workspace, _ := params.Arguments["workspace"].(string)
	blobGuid, _ := params.Arguments["blob_guid"].(string)

	if workspace == "" || blobGuid == "" {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: "Missing required parameters: workspace, blob_guid"}},
			IsError: true,
		}
	}

	// Get blob metadata from the browser without downloading the file data
	respBytes, err := callBrowserTool(targetOrg, "_internal_get_blob_info", map[string]interface{}{
		"workspace": workspace,
		"blob_guid": blobGuid,
	})
	if err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Failed to get blob info: %v", err)}},
			IsError: true,
		}
	}

	text, err := parseToolResultText(respBytes)
	if err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Failed to get blob info: %v", err)}},
			IsError: true,
		}
	}

	var blobInfo struct {
		BlobGuid string `json:"blob_guid"`
		Filename string `json:"filename"`
		MimeType string `json:"mime_type"`
		Size     int64  `json:"size"`
	}
	if err := json.Unmarshal([]byte(text), &blobInfo); err != nil {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Failed to parse blob info: %v", err)}},
			IsError: true,
		}
	}

	downloadURL := fmt.Sprintf("http://127.0.0.1:%d/blob/download?workspace=%s&blob=%s",
		bridgePort,
		url.QueryEscape(workspace),
		url.QueryEscape(blobGuid),
	)

	result := map[string]interface{}{
		"download_url": downloadURL,
		"blob_guid":    blobInfo.BlobGuid,
		"filename":     blobInfo.Filename,
		"mime_type":    blobInfo.MimeType,
		"size":         blobInfo.Size,
		"hint":         fmt.Sprintf("Use curl or HTTP GET to download: curl -o '%s' '%s'", blobInfo.Filename, downloadURL),
	}
	resultJSON, _ := json.MarshalIndent(result, "", "  ")

	return &ToolCallResult{
		Content: []ContentItem{{Type: "text", Text: string(resultJSON)}},
	}
}

func handleUploadFileTool(params ToolCallParams, _ string) *ToolCallResult {
	workspace, _ := params.Arguments["workspace"].(string)
	filename, _ := params.Arguments["filename"].(string)
	mimeType, _ := params.Arguments["mime_type"].(string)

	if workspace == "" || filename == "" || mimeType == "" {
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: "Missing required parameters: workspace, filename, mime_type"}},
			IsError: true,
		}
	}

	uploadURL := fmt.Sprintf("http://127.0.0.1:%d/blob/upload?workspace=%s&filename=%s&mime_type=%s",
		bridgePort,
		url.QueryEscape(workspace),
		url.QueryEscape(filename),
		url.QueryEscape(mimeType),
	)

	result := map[string]interface{}{
		"upload_url": uploadURL,
		"hint":       fmt.Sprintf("POST the raw file data using curl: curl -X POST --data-binary '@/path/to/%s' '%s'", filename, uploadURL),
	}
	resultJSON, _ := json.MarshalIndent(result, "", "  ")

	return &ToolCallResult{
		Content: []ContentItem{{Type: "text", Text: string(resultJSON)}},
	}
}

// handleBlobDownload handles GET /blob/download?workspace=X&blob=Y
// Downloads a blob via the browser WebSocket connection and returns it as binary HTTP response.
func handleBlobDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	workspace := r.URL.Query().Get("workspace")
	blobGuid := r.URL.Query().Get("blob")

	if workspace == "" || blobGuid == "" {
		http.Error(w, "Missing required query parameters: workspace, blob", http.StatusBadRequest)
		return
	}

	// Resolve which org owns this workspace
	targetOrg, err := resolveTargetOrg(nil, workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	// Call the browser-side download_file tool via WebSocket
	respBytes, err := callBrowserTool(targetOrg, "download_file", map[string]interface{}{
		"workspace": workspace,
		"blob_guid": blobGuid,
	})
	if err != nil {
		log.Printf("[blob download] WebSocket call failed: %v", err)
		http.Error(w, fmt.Sprintf("Download failed: %v", err), http.StatusBadGateway)
		return
	}

	text, err := parseToolResultText(respBytes)
	if err != nil {
		log.Printf("[blob download] Tool error: %v", err)
		http.Error(w, fmt.Sprintf("Download failed: %v", err), http.StatusInternalServerError)
		return
	}

	var result struct {
		BlobGuid   string `json:"blob_guid"`
		Filename   string `json:"filename"`
		MimeType   string `json:"mime_type"`
		Size       int64  `json:"size"`
		DataBase64 string `json:"data_base64"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		log.Printf("[blob download] Failed to parse result: %v", err)
		http.Error(w, "Failed to parse download result", http.StatusInternalServerError)
		return
	}

	// Decode base64 to binary
	data, err := base64.StdEncoding.DecodeString(result.DataBase64)
	if err != nil {
		log.Printf("[blob download] Failed to decode base64: %v", err)
		http.Error(w, "Failed to decode file data", http.StatusInternalServerError)
		return
	}

	// Set response headers
	if result.MimeType != "" {
		w.Header().Set("Content-Type", result.MimeType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	if result.Filename != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, result.Filename))
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))

	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// handleBlobUpload handles POST /blob/upload?workspace=X&filename=Y&mime_type=Z
// Reads raw binary from the request body, encodes to base64, and forwards to the browser.
func handleBlobUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	workspace := r.URL.Query().Get("workspace")
	filename := r.URL.Query().Get("filename")
	mimeType := r.URL.Query().Get("mime_type")

	if workspace == "" || filename == "" || mimeType == "" {
		http.Error(w, "Missing required query parameters: workspace, filename, mime_type", http.StatusBadRequest)
		return
	}

	// Read the binary request body
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to read request body: %v", err), http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	if len(data) == 0 {
		http.Error(w, "Empty request body", http.StatusBadRequest)
		return
	}

	// Resolve which org owns this workspace
	targetOrg, err := resolveTargetOrg(nil, workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	// Encode binary data to base64
	dataBase64 := base64.StdEncoding.EncodeToString(data)

	// Call the browser-side upload_file tool via WebSocket
	respBytes, err := callBrowserTool(targetOrg, "upload_file", map[string]interface{}{
		"workspace":   workspace,
		"filename":    filename,
		"mime_type":   mimeType,
		"data_base64": dataBase64,
	})
	if err != nil {
		log.Printf("[blob upload] WebSocket call failed: %v", err)
		http.Error(w, fmt.Sprintf("Upload failed: %v", err), http.StatusBadGateway)
		return
	}

	text, err := parseToolResultText(respBytes)
	if err != nil {
		log.Printf("[blob upload] Tool error: %v", err)
		http.Error(w, fmt.Sprintf("Upload failed: %v", err), http.StatusInternalServerError)
		return
	}

	// Return the upload result as JSON
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, text)
}
