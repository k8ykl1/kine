package tools

import "context"

// TrustMode governs whether tool calls auto-execute or pause for user approval.
type TrustMode string

const (
	TrustAsk        TrustMode = "ask"
	TrustWorkspace  TrustMode = "workspace"
	TrustAutonomous TrustMode = "autonomous"
)

// ApprovalDecision represents the user's response to an approval gate.
type ApprovalDecision string

const (
	DecisionApproveOnce    ApprovalDecision = "approve_once"
	DecisionApproveSession ApprovalDecision = "approve_session"
	DecisionDeny           ApprovalDecision = "deny"
)

// ApprovalResponse carries the user's decision and optional denial note.
type ApprovalResponse struct {
	Decision ApprovalDecision
	Note     string
}

// ToolSpec describes a tool's name, summary, and JSON schema parameters.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall is a normalized invocation parsed from either native JSON or bracket syntax.
type ToolCall struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Args       map[string]any `json:"args"`
	RawBracket string         `json:"raw_bracket,omitempty"`
}

// DiffHunk represents a single unified diff hunk emitted by edit_file.
type DiffHunk struct {
	FilePath string   `json:"file_path"`
	OldStart int      `json:"old_start"`
	OldCount int      `json:"old_count"`
	NewStart int      `json:"new_start"`
	NewCount int      `json:"new_count"`
	Lines    []string `json:"lines"`
}

// ToolResult is returned to both the LLM and the UI message block store.
type ToolResult struct {
	CallID    string     `json:"call_id"`
	Output    string     `json:"output"`
	DiffHunks []DiffHunk `json:"diff_hunks,omitempty"`
	ExitCode  int        `json:"exit_code,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// EventSink receives live streamed stdout/stderr chunks during tool execution.
type EventSink interface {
	OnToolOutput(callID string, stream string, chunk string, seq uint64, done bool, exitCode int)
}

// Tool is a single executable primitive inside a ToolRegistry.
type Tool interface {
	Spec() ToolSpec
	Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error)
}

// ToolRegistry defines the V2 seam for tool discovery and execution.
// V1 registers strictly the 6 core primitives; V2 adds graph web search and
// self-modifying/disposable tools.
type ToolRegistry interface {
	Register(t Tool) error
	Get(name string) (Tool, bool)
	List() []ToolSpec
	Execute(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error)
}
