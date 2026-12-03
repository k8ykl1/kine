package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// deleteFileTool implements the delete_file V1 primitive.
// Default behavior is soft-delete to <home>/.harness-trash/<timestamp>_<basename>;
// hard delete requires both hard=true AND bot's hard_delete_allowed=true.
type deleteFileTool struct {
	hardDeleteAllowed bool
	homeDir           string
}

func (deleteFileTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "delete_file",
		Description: "Delete a file (soft-deletes to .harness-trash by default).",
		Parameters: map[string]any{
			"path": "string",
			"hard": "bool (optional, default false)",
		},
	}
}

func (t deleteFileTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	path, err := requireString(call.Args, "path", "delete_file")
	if err != nil {
		return nil, err
	}
	hard := boolArg(call.Args, "hard", false)

	absPath, err := resolveInside(workDir, path)
	if err != nil {
		return nil, fmt.Errorf("delete_file: %w", err)
	}

	if hard {
		if !t.hardDeleteAllowed {
			return nil, fmt.Errorf("delete_file: hard delete is disabled for this bot")
		}
		if err := os.Remove(absPath); err != nil {
			return nil, fmt.Errorf("delete_file: remove error: %w", err)
		}
		return &ToolResult{CallID: call.ID}, nil
	}

	home := t.homeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("delete_file: resolve home: %w", err)
		}
	}
	trashDir := filepath.Join(home, ".harness-trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return nil, fmt.Errorf("delete_file: mkdir trash: %w", err)
	}
	timestamp := time.Now().Format("20060102150405.000000000")
	baseName := filepath.Base(absPath)
	trashPath := filepath.Join(trashDir, timestamp+"_"+baseName)
	if err := os.Rename(absPath, trashPath); err != nil {
		return nil, fmt.Errorf("delete_file: rename error: %w", err)
	}
	return &ToolResult{
		CallID: call.ID,
		Output: "moved to " + trashPath,
	}, nil
}
