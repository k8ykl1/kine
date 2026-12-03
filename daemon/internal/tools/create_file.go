package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// createFileTool implements the create_file V1 primitive.
type createFileTool struct{}

func (createFileTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "create_file",
		Description: "Create a new file (MkdirAll on parent dirs inside the workspace).",
		Parameters: map[string]any{
			"path":    "string",
			"content": "string",
		},
	}
}

func (createFileTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	path, err := requireString(call.Args, "path", "create_file")
	if err != nil {
		return nil, err
	}
	if _, ok := call.Args["content"]; !ok {
		return nil, fmt.Errorf("create_file: content is required")
	}
	content := stringArg(call.Args, "content")

	absPath, err := resolveInside(workDir, path)
	if err != nil {
		return nil, fmt.Errorf("create_file: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, fmt.Errorf("create_file: mkdir error: %w", err)
	}
	if err := os.WriteFile(absPath, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("create_file: write error: %w", err)
	}

	return &ToolResult{CallID: call.ID}, nil
}
