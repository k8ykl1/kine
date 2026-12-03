package tools

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// readFileTool implements the read_file V1 primitive.
type readFileTool struct{}

func (readFileTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "read_file",
		Description: "Read file contents, optionally limited to a line range.",
		Parameters: map[string]any{
			"path":       "string",
			"start_line": "int (optional)",
			"end_line":   "int (optional)",
		},
	}
}

func (readFileTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	path, err := requireString(call.Args, "path", "read_file")
	if err != nil {
		return nil, err
	}
	startLine := intArg(call.Args, "start_line", 0)
	endLine := intArg(call.Args, "end_line", -1)

	absPath, err := resolveInside(workDir, path)
	if err != nil {
		return nil, fmt.Errorf("read_file: %w", err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read_file: %w", err)
	}

	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if startLine > len(lines) {
		return nil, fmt.Errorf("read_file: start_line %d out of range (file has %d lines)", startLine, len(lines))
	}
	if startLine > 0 {
		from := startLine - 1
		to := len(lines)
		if endLine >= startLine {
			to = endLine
			if to > len(lines) {
				to = len(lines)
			}
		}
		lines = lines[from:to]
	}

	output := strings.Join(lines, "\n")
	if len(lines) > 0 && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}

	return &ToolResult{
		CallID: call.ID,
		Output: output,
	}, nil
}
