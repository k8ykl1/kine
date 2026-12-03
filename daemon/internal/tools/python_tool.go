package tools

import (
	"context"
	"time"

	"kine/internal/backend"
)

// pythonTool implements the python V1 primitive. It runs inside the bot's
// managed virtualenv and streams output through HostBackend.
type pythonTool struct {
	backend        backend.ExecutionBackend
	defaultTimeout time.Duration
	botID          string
	venvPath       string
}

func (pythonTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "python",
		Description: "Execute Python code.",
		Parameters: map[string]any{
			"code":        "string",
			"timeout_sec": "int (optional, default 60)",
		},
	}
}

func (t pythonTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	code, err := requireString(call.Args, "code", "python")
	if err != nil {
		return nil, err
	}
	timeout := timeoutArg(call.Args, t.defaultTimeout)

	req := backend.ExecRequest{
		CallID:    call.ID,
		BotID:     t.botID,
		WorkDir:   workDir,
		Command:   code,
		Timeout:   timeout,
		UsePython: true,
		VenvPath:  t.venvPath,
	}
	return runHost(ctx, t.backend, req, call.ID, sink)
}
