package backend

import (
	"context"
	"time"
)

// StreamKind identifies whether an output chunk came from stdout or stderr.
type StreamKind string

const (
	StreamStdout StreamKind = "stdout"
	StreamStderr StreamKind = "stderr"
)

// ExecRequest describes a command or script execution inside a backend.
type ExecRequest struct {
	CallID    string
	BotID     string
	WorkDir   string
	Command   string
	Args      []string
	Env       map[string]string
	Timeout   time.Duration
	UsePython bool
	VenvPath  string
}

// OutputChunk carries a single streamed stdout/stderr slice from a running process.
type OutputChunk struct {
	Stream StreamKind
	Data   []byte
	Seq    uint64
}

// ExecResult summarizes a completed execution.
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	TimedOut bool
	Canceled bool
}

// ExecHandle represents a live asynchronous execution that can be waited on or killed.
type ExecHandle interface {
	Wait() (*ExecResult, error)
	Cancel() error
}

// ExecutionBackend defines the V2 seam for process isolation.
// V1 implements HostBackend; V2 will add scriptable Linux MicroVMs.
type ExecutionBackend interface {
	ID() string
	StreamExec(ctx context.Context, req ExecRequest, onOutput func(OutputChunk)) (ExecHandle, error)
	Exec(ctx context.Context, req ExecRequest) (*ExecResult, error)
	Close() error
}
