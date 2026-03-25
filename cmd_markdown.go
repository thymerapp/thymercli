package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var mdmirrorCmd = &cobra.Command{
	Use:   "mdmirror [path]",
	Short: "Mirror workspace markdown files to a local directory",
	Long: `Mirrors workspace content as markdown files to a local directory.
Connects to a running thymercli MCP server (default port 13100) to fetch data
from the browser and writes files locally.

Usage:
  thymer mdmirror /tmp/mdmirror           # one-shot sync to directory
  thymer mdmirror /tmp/mdmirror -p 13100  # specify MCP server port`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		outputDir := args[0]
		runStandaloneMirror(outputDir)
	},
}

func init() {
	rootCmd.AddCommand(mdmirrorCmd)
}

func runStandaloneMirror(outputDir string) {
	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		printError(fmt.Sprintf("Invalid directory path: %v", err))
		exitCLI()
	}

	fs := newFileSyncer(absDir)
	if err := fs.initDir(); err != nil {
		printError(fmt.Sprintf("Failed to initialize directory: %v", err))
		exitCLI()
	}
	fs.scanExistingFiles()

	workspaces, err := discoverWorkspacesHTTP(bridgePort)
	if err != nil {
		printError(fmt.Sprintf("Failed to discover workspaces: %v", err))
		exitCLI()
	}

	if verbose {
		log.Printf("[mdmirror] Discovered %d workspace(s)", len(workspaces))
	}

	synced := 0
	for _, ws := range workspaces {
		if err := syncWorkspaceHTTP(fs, bridgePort, ws); err != nil {
			if strings.Contains(err.Error(), "access") || strings.Contains(err.Error(), "disabled") {
				if verbose {
					log.Printf("[mdmirror] Skipping workspace %s (%s): %v", ws.Name, ws.GUID, err)
				}
				continue
			}
			log.Printf("[mdmirror] Error syncing workspace %s (%s): %v", ws.Name, ws.GUID, err)
			continue
		}
		synced++
	}

	if !quietOutput {
		fmt.Printf("Mirror complete. %d workspace(s) synced to %s\n", synced, absDir)
	}
}

func discoverWorkspacesHTTP(port int) ([]WorkspaceInfo, error) {
	text, err := callTool(port, "list_workspaces", map[string]interface{}{})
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

func syncWorkspaceHTTP(fs *FileSyncer, port int, ws WorkspaceInfo) error {
	fs.mu.Lock()
	wsKnown := fs.knownFiles[ws.GUID]
	knownCopy := make(map[string]interface{})
	for k, v := range wsKnown {
		knownCopy[k] = map[string]interface{}{
			"modified":       v.Modified,
			"filename":       v.Filename,
			"collection_dir": v.CollectionDir,
		}
	}
	wsBlobSet := fs.knownBlobs[ws.GUID]
	fs.mu.Unlock()

	if verbose {
		log.Printf("[mdmirror] Syncing workspace %s (%s) (%d known files)", ws.Name, ws.GUID, len(knownCopy))
	}

	text, err := callTool(port, "_internal_export_workspace_markdown", map[string]interface{}{
		"workspace":   ws.GUID,
		"known_files": knownCopy,
	})
	if err != nil {
		errMsg := err.Error()
		if strings.Contains(errMsg, "not active") {
			if verbose {
				log.Printf("[mdmirror] Workspace %s (%s) not active, skipping", ws.Name, ws.GUID)
			}
			return nil
		}
		return fmt.Errorf("failed to call _internal_export_workspace_markdown: %v", err)
	}

	var exportResult ExportResult
	if err := json.Unmarshal([]byte(text), &exportResult); err != nil {
		return fmt.Errorf("failed to parse export data: %v", err)
	}

	wsDirName := exportResult.WorkspaceDir
	if wsDirName == "" {
		wsDirName = workspaceDirName(ws.Name, ws.GUID)
	}
	if !isValidFilename(wsDirName) {
		return fmt.Errorf("workspace directory name failed validation: %s", wsDirName)
	}

	wsDir := filepath.Join(fs.dir, wsDirName)
	if !isPathWithinDir(fs.dir, wsDir) {
		return fmt.Errorf("workspace directory name resolves outside sync dir: %s", wsDirName)
	}

	if err := os.MkdirAll(wsDir, 0755); err != nil {
		return fmt.Errorf("failed to create workspace directory %s: %v", wsDirName, err)
	}
	trashedDir := filepath.Join(wsDir, "trashed")
	if err := os.MkdirAll(trashedDir, 0755); err != nil {
		return fmt.Errorf("failed to create trashed directory for %s: %v", wsDirName, err)
	}

	// Rename collection directories (moves all files inside) — do before creating/writing
	renamed := 0
	for _, r := range exportResult.RenameCollectionDirs {
		if !isValidFilename(r.From) || !isValidFilename(r.To) {
			continue
		}
		srcPath := filepath.Join(wsDir, r.From)
		dstPath := filepath.Join(wsDir, r.To)
		if !isPathWithinDir(wsDir, srcPath) || !isPathWithinDir(wsDir, dstPath) {
			log.Printf("[mdmirror] Skipping dir rename with unsafe path: %s → %s", r.From, r.To)
			continue
		}
		if err := os.Rename(srcPath, dstPath); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[mdmirror] Failed to rename dir %s → %s: %v", r.From, r.To, err)
			}
			continue
		}
		if verbose {
			log.Printf("[mdmirror]   renamed dir %s/%s → %s", wsDirName, r.From, r.To)
		}
		renamed++
	}

	// Rename individual files (within already-renamed dirs)
	for _, r := range exportResult.RenameFiles {
		if !isAllowedExtension(r.From) || !isAllowedExtension(r.To) {
			continue
		}
		fromParts := strings.SplitN(r.From, "/", 2)
		toParts := strings.SplitN(r.To, "/", 2)
		if len(fromParts) != 2 || len(toParts) != 2 {
			continue
		}
		if !isValidFilename(fromParts[0]) || !isValidFilename(fromParts[1]) {
			continue
		}
		if !isValidFilename(toParts[0]) || !isValidFilename(toParts[1]) {
			continue
		}
		srcPath := filepath.Join(wsDir, fromParts[0], fromParts[1])
		dstPath := filepath.Join(wsDir, toParts[0], toParts[1])
		if !isPathWithinDir(wsDir, srcPath) || !isPathWithinDir(wsDir, dstPath) {
			log.Printf("[mdmirror] Skipping file rename with unsafe path: %s → %s", r.From, r.To)
			continue
		}
		os.MkdirAll(filepath.Join(wsDir, toParts[0]), 0755)
		if err := os.Rename(srcPath, dstPath); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[mdmirror] Failed to rename file %s → %s: %v", r.From, r.To, err)
			}
			continue
		}
		if verbose {
			log.Printf("[mdmirror]   renamed file %s/%s → %s", wsDirName, r.From, r.To)
		}
		renamed++
	}

	// Create collection subdirectories (after renames, before writes)
	for _, collDir := range exportResult.CollectionDirs {
		if !isValidFilename(collDir) {
			continue
		}
		collPath := filepath.Join(wsDir, collDir)
		if !isPathWithinDir(wsDir, collPath) {
			continue
		}
		os.MkdirAll(collPath, 0755)
	}

	// Write updated files into collection subdirectories
	written := 0
	for _, file := range exportResult.Files {
		if file.CollectionDir == "" {
			log.Printf("[mdmirror] Skipping file with no collection dir: %s", file.Filename)
			continue
		}
		if !isValidFilename(file.Filename) {
			log.Printf("[mdmirror] Skipping file with invalid filename: %s", file.Filename)
			continue
		}
		if !isValidFilename(file.CollectionDir) {
			log.Printf("[mdmirror] Skipping file with invalid collection dir: %s", file.CollectionDir)
			continue
		}
		targetDir := filepath.Join(wsDir, file.CollectionDir)
		if !isPathWithinDir(wsDir, targetDir) {
			continue
		}
		os.MkdirAll(targetDir, 0755)
		filePath := filepath.Join(targetDir, file.Filename)
		if !isPathWithinDir(targetDir, filePath) {
			log.Printf("[mdmirror] Skipping file with unsafe path: %s/%s", file.CollectionDir, file.Filename)
			continue
		}
		if err := os.WriteFile(filePath, []byte(file.Content), 0644); err != nil {
			log.Printf("[mdmirror] Failed to write %s: %v", file.Filename, err)
			continue
		}
		if verbose {
			relPath := file.Filename
			if file.CollectionDir != "" {
				relPath = file.CollectionDir + "/" + file.Filename
			}
			log.Printf("[mdmirror]   wrote %s/%s", wsDirName, relPath)
		}
		fs.mu.Lock()
		if fs.knownFiles[ws.GUID] == nil {
			fs.knownFiles[ws.GUID] = make(map[string]KnownFile)
		}
		fs.knownFiles[ws.GUID][file.GUID] = KnownFile{
			Modified:      file.Modified,
			Filename:      file.Filename,
			CollectionDir: file.CollectionDir,
		}
		fs.mu.Unlock()
		written++
	}

	// Move trashed record files to trashed/
	trashed := 0
	for _, guid := range exportResult.Trash {
		fs.mu.Lock()
		known, hasKnown := fs.knownFiles[ws.GUID][guid]
		fs.mu.Unlock()

		var srcPath string
		var basename string
		if hasKnown && known.Filename != "" {
			if known.CollectionDir != "" {
				srcPath = filepath.Join(wsDir, known.CollectionDir, known.Filename)
			} else {
				srcPath = filepath.Join(wsDir, known.Filename)
			}
			basename = known.Filename
		} else {
			found := findFileByGuidInCollections(wsDir, guid)
			if found == "" {
				fs.mu.Lock()
				if fs.knownFiles[ws.GUID] != nil {
					delete(fs.knownFiles[ws.GUID], guid)
				}
				fs.mu.Unlock()
				continue
			}
			srcPath = filepath.Join(wsDir, found)
			basename = filepath.Base(found)
		}

		if !isAllowedExtension(basename) {
			continue
		}
		dstPath := filepath.Join(trashedDir, basename)
		if !isPathWithinDir(wsDir, srcPath) || !isPathWithinDir(trashedDir, dstPath) {
			log.Printf("[mdmirror] Skipping trash with unsafe path: %s", basename)
			continue
		}
		if err := os.Rename(srcPath, dstPath); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[mdmirror] Failed to move %s to trashed: %v", basename, err)
			}
			continue
		}
		if verbose {
			log.Printf("[mdmirror]   trashed %s/%s", wsDirName, basename)
		}
		fs.mu.Lock()
		if fs.knownFiles[ws.GUID] != nil {
			delete(fs.knownFiles[ws.GUID], guid)
		}
		fs.mu.Unlock()
		trashed++
	}

	// Clean up collection directories that are no longer active.
	// Safety: only remove if the directory contains no .md files (all records
	// have been individually trashed out). This prevents data loss if the JS
	// export returns an incomplete collectionDirs list due to a transient error.
	currentCollDirs := make(map[string]bool)
	for _, d := range exportResult.CollectionDirs {
		currentCollDirs[d] = true
	}
	if entries, err := os.ReadDir(wsDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || entry.Name() == "files" || entry.Name() == "trashed" {
				continue
			}
			if currentCollDirs[entry.Name()] {
				continue
			}
			orphanDir := filepath.Join(wsDir, entry.Name())
			if !isPathWithinDir(wsDir, orphanDir) {
				continue
			}
			subEntries, err := os.ReadDir(orphanDir)
			if err != nil {
				continue
			}
			hasMdFiles := false
			for _, sub := range subEntries {
				if !sub.IsDir() && filepath.Ext(sub.Name()) == ".md" {
					hasMdFiles = true
					break
				}
			}
			if hasMdFiles {
				if verbose {
					log.Printf("[mdmirror]   keeping orphan dir %s/%s (still has .md files)", wsDirName, entry.Name())
				}
				continue
			}
			if err := os.RemoveAll(orphanDir); err != nil {
				log.Printf("[mdmirror] Failed to remove orphan dir %s: %v", entry.Name(), err)
			} else if verbose {
				log.Printf("[mdmirror]   removed orphan dir %s/%s", wsDirName, entry.Name())
			}
		}
	}

	blobsWritten := 0
	if len(exportResult.BlobRefs) > 0 {
		filesDir := filepath.Join(wsDir, "files")
		if err := os.MkdirAll(filesDir, 0755); err != nil {
			log.Printf("[mdmirror] Failed to create files directory: %v", err)
		} else {
			for _, blob := range exportResult.BlobRefs {
				if wsBlobSet != nil && wsBlobSet[blob.GUID] {
					continue
				}
				if !isValidFilename(blob.Filename) {
					log.Printf("[mdmirror] Skipping blob with invalid filename: %s", blob.Filename)
					continue
				}
				blobPath := filepath.Join(filesDir, blob.Filename)
				if !isPathWithinDir(filesDir, blobPath) {
					log.Printf("[mdmirror] Skipping blob with unsafe path: %s", blob.Filename)
					continue
				}

				data, err := downloadBlobHTTP(port, ws.GUID, blob.GUID)
				if err != nil {
					log.Printf("[mdmirror] Failed to download blob %s: %v", blob.GUID, err)
					continue
				}
				if err := os.WriteFile(blobPath, data, 0644); err != nil {
					log.Printf("[mdmirror] Failed to write blob %s: %v", blob.Filename, err)
					continue
				}

				fs.mu.Lock()
				if fs.knownBlobs[ws.GUID] == nil {
					fs.knownBlobs[ws.GUID] = make(map[string]bool)
				}
				fs.knownBlobs[ws.GUID][blob.GUID] = true
				fs.mu.Unlock()

				if verbose {
					log.Printf("[mdmirror]   wrote blob %s/%s/%s", wsDirName, "files", blob.Filename)
				}
				blobsWritten++
			}
		}
	}

	if written > 0 || trashed > 0 || renamed > 0 || blobsWritten > 0 {
		log.Printf("[mdmirror] %s: wrote %d files, trashed %d, renamed %d, blobs %d (%d total records)", ws.Name, written, trashed, renamed, blobsWritten, exportResult.TotalRecords)
	} else if verbose {
		log.Printf("[mdmirror] %s: no changes (%d total records)", ws.Name, exportResult.TotalRecords)
	}

	return nil
}

func downloadBlobHTTP(port int, workspace string, blobGuid string) ([]byte, error) {
	downloadURL := fmt.Sprintf("http://127.0.0.1:%d/blob/download?workspace=%s&blob=%s",
		port,
		url.QueryEscape(workspace),
		url.QueryEscape(blobGuid),
	)
	resp, err := http.Get(downloadURL)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}
