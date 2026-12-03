package tools

import (
	"context"
	"fmt"
	"time"

	"kine/internal/backend"
)

// bashTool implements the bash V1 primitive. It delegates to HostBackend so
// output is streamed live and the whole process group can be cancelled.
type bashTool struct {
	backend        backend.ExecutionBackend
	defaultTimeout time.Duration
	botID          string
	venvPath       string
}

func (bashTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "bash",
		Description: "Execute a shell command.",
		Parameters: map[string]any{
			"command":     "string",
			"timeout_sec": "int (optional, default 60)",
		},
	}
}

func (t bashTool) Run(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	command, err := requireString(call.Args, "command", "bash")
	if err != nil {
		return nil, err
	}
	timeout := timeoutArg(call.Args, t.defaultTimeout)

	req := backend.ExecRequest{
		CallID:  call.ID,
		BotID:   t.botID,
		WorkDir: workDir,
		Command: command,
		Timeout: timeout,
	}
	return runHost(ctx, t.backend, req, call.ID, sink)
}

func runHost(ctx context.Context, b backend.ExecutionBackend, req backend.ExecRequest, callID string, sink EventSink) (*ToolResult, error) {
	if b == nil {
		return nil, fmt.Errorf("tool: execution backend is not configured")
	}
	var lastSeq uint64
	handle, err := b.StreamExec(ctx, req, func(chunk backend.OutputChunk) {
		lastSeq = chunk.Seq
		if sink != nil {
			sink.OnToolOutput(callID, string(chunk.Stream), string(chunk.Data), chunk.Seq, false, 0)
		}
	})
	if err != nil {
		return nil, err
	}
	res, waitErr := handle.Wait()
	if waitErr != nil {
		return nil, waitErr
	}
	if res == nil {
		return nil, fmt.Errorf("tool: execution returned no result")
	}

	result := &ToolResult{
		CallID:   callID,
		Output:   res.Stdout + res.Stderr,
		ExitCode: res.ExitCode,
	}
	if res.TimedOut {
		result.Error = fmt.Sprintf("timeout after %v", req.Timeout)
	} else if res.Canceled {
		result.Error = "canceled"
	}

	if sink != nil {
		sink.OnToolOutput(callID, "stdout", "", lastSeq+1, true, res.ExitCode)
	}
	return result, nil
}
