package main

import (
	"encoding/json"
	"sync"

	"github.com/gorilla/websocket"
)

// JSON-RPC types
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

type JSONRPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// MCP types
type InitializeParams struct {
	ProtocolVersion string           `json:"protocolVersion"`
	Capabilities    ClientCapability `json:"capabilities"`
	ClientInfo      ClientInfo       `json:"clientInfo"`
}

type ClientCapability struct {
	Roots       interface{} `json:"roots,omitempty"`
	Sampling    interface{} `json:"sampling,omitempty"`
	Elicitation interface{} `json:"elicitation,omitempty"`
}

type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type InitializeResult struct {
	ProtocolVersion string           `json:"protocolVersion"`
	Capabilities    ServerCapability `json:"capabilities"`
	ServerInfo      ServerInfo       `json:"serverInfo"`
	Instructions    string           `json:"instructions,omitempty"`
}

type ServerCapability struct {
	Tools *ToolsCapability `json:"tools,omitempty"`
}

type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Tool struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema InputSchema `json:"inputSchema"`
}

type InputSchema struct {
	Type                 string                 `json:"type"`
	Properties           map[string]interface{} `json:"properties,omitempty"`
	Required             []string               `json:"required,omitempty"`
	AdditionalProperties bool                   `json:"additionalProperties,omitempty"`
}

type ToolsListResult struct {
	Tools []Tool `json:"tools"`
}

type ToolCallParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments,omitempty"`
}

type ToolCallResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// OrgConnection represents a connection from a Thymer organization
type OrgConnection struct {
	Conn     *websocket.Conn
	Hostname string // e.g., "personal" from personal.thymer.com
	FullURL  string // e.g., "personal.thymer.com"
	OrgID    string // Organization GUID
}

// Bridge manages WebSocket connections between MCP clients and browser organizations
type Bridge struct {
	mu           sync.RWMutex
	orgs         map[string]*OrgConnection // fullUrl (e.g. "acme.thymer.com") -> connection
	pendingCalls map[int]chan json.RawMessage
	nextCallID   int
	initialized  bool
	sessionID    string
}

// BrowserHello is sent by browser when connecting
type BrowserHello struct {
	Type     string `json:"type"`     // "hello"
	Hostname string `json:"hostname"` // e.g., "personal" or "work"
	FullURL  string `json:"fullUrl"`  // e.g., "personal.thymer.com"
	OrgID    string `json:"orgId"`    // Organization GUID
}

// WorkspaceInfo holds discovered workspace metadata
type WorkspaceInfo struct {
	GUID string
	Name string
}

// ListWorkspacesResult matches the JSON from list_workspaces tool
type ListWorkspacesResult struct {
	Workspaces []struct {
		GUID string `json:"guid"`
		Name string `json:"name"`
	} `json:"workspaces"`
}

// RenameEntry represents a from→to rename pair for files or directories
type RenameEntry struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ExportResult matches the JSON structure returned by _internal_export_workspace_markdown
type ExportResult struct {
	WorkspaceGUID        string        `json:"workspace_guid"`
	WorkspaceDir         string        `json:"workspace_dir"`
	TotalRecords         int           `json:"total_records"`
	UpdatedFiles         int           `json:"updated_files"`
	TrashedGuids         int           `json:"trashed_guids"`
	Files                []ExportFile  `json:"files"`
	Trash                []string      `json:"trash"`
	RenameFiles          []RenameEntry `json:"rename_files"`
	RenameCollectionDirs []RenameEntry `json:"rename_collection_dirs"`
	CollectionDirs       []string      `json:"collection_dirs"`
	BlobRefs             []BlobRef     `json:"blob_refs"`
}

type ExportFile struct {
	GUID           string `json:"guid"`
	Filename       string `json:"filename"`
	CollectionDir  string `json:"collectionDir"`
	Content        string `json:"content"`
	Modified       int64  `json:"modified"`
	CollectionGUID string `json:"collection_guid"`
}

type BlobRef struct {
	GUID      string `json:"guid"`
	Filename  string `json:"filename"`
	LocalPath string `json:"local_path"`
}

// KnownFile tracks the last-synced state of a record's markdown file
type KnownFile struct {
	Modified      int64  `json:"modified"`
	Filename      string `json:"filename"`
	CollectionDir string `json:"collection_dir"`
}

// FileSyncer manages incremental markdown export to a local directory
type FileSyncer struct {
	mu         sync.Mutex
	dir        string
	knownFiles map[string]map[string]KnownFile // workspace_guid -> (record_guid -> known file state)
	knownBlobs map[string]map[string]bool       // workspace_guid -> set of blob GUIDs on disk
	syncMu     sync.Mutex                       // prevents concurrent sync runs
	triggerCh  chan chan error                   // channel to trigger an immediate sync; sends result back
}
