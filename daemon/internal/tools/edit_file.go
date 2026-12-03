package tools

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// editFileTool implements the edit_file V1 primitive.
type editFileTool struct{}

func (editFileTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "edit_file",
		Description: "Replace old_text with new_text in a file and emit a unified diff hunk.",
		Parameters: map[string]any{
			"path":     "string",
			"old_text": "string",
			"new_text": "string",
		},
	}
}

func (editFileTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	path, err := requireString(call.Args, "path", "edit_file")
	if err != nil {
		return nil, err
	}
	oldText := stringArg(call.Args, "old_text")
	newText := stringArg(call.Args, "new_text")
	if _, ok := call.Args["old_text"]; !ok {
		return nil, fmt.Errorf("edit_file: old_text is required")
	}
	if _, ok := call.Args["new_text"]; !ok {
		return nil, fmt.Errorf("edit_file: new_text is required")
	}
	if oldText == "" {
		return nil, fmt.Errorf("edit_file: old_text must not be empty")
	}

	absPath, err := resolveInside(workDir, path)
	if err != nil {
		return nil, fmt.Errorf("edit_file: %w", err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("edit_file: read error: %w", err)
	}
	content := string(data)

	occurrences := strings.Count(content, oldText)
	if occurrences == 0 {
		return nil, fmt.Errorf("edit_file: old_text not found in %s", path)
	}
	if occurrences > 1 {
		return nil, fmt.Errorf("edit_file: old_text appears %d times in %s; match is ambiguous", occurrences, path)
	}

	idx := strings.Index(content, oldText)
	oldLineStart := strings.Count(content[:idx], "\n") + 1
	newContent := content[:idx] + newText + content[idx+len(oldText):]
	if err := os.WriteFile(absPath, []byte(newContent), 0o644); err != nil {
		return nil, fmt.Errorf("edit_file: write error: %w", err)
	}

	hunk := DiffHunk{
		FilePath: path,
		OldStart: oldLineStart,
		OldCount: countTextLines(oldText),
		NewStart: oldLineStart,
		NewCount: countTextLines(newText),
		Lines:    diffLines(oldText, newText),
	}

	return &ToolResult{
		CallID:    call.ID,
		DiffHunks: []DiffHunk{hunk},
	}, nil
}

// countTextLines counts logical lines in a text block, ignoring a single
// trailing newline.
func countTextLines(text string) int {
	if text == "" {
		return 0
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	return len(lines)
}

// diffLines renders old and new text as unified-diff body lines. Removed lines
// are prefixed with '-', added lines with '+'.
func diffLines(oldText, newText string) []string {
	lines := make([]string, 0, countTextLines(oldText)+countTextLines(newText))
	if oldText != "" {
		for _, line := range strings.Split(strings.TrimSuffix(oldText, "\n"), "\n") {
			lines = append(lines, "-"+line)
		}
	}
	if newText != "" {
		for _, line := range strings.Split(strings.TrimSuffix(newText, "\n"), "\n") {
			lines = append(lines, "+"+line)
		}
	}
	return lines
}
