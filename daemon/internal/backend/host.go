package backend

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// HostBackend implements the backend.ExecutionBackend interface using native
// process groups (Setpgid on Unix, Job Object on Windows).
type HostBackend struct {
	id       string
	readyDir string

	mu     sync.Mutex
	closed bool
	active map[string]*hostHandle
}

// NewHostBackend creates a new HostBackend. readyDir is the default working
// directory for requests that do not set WorkDir.
func NewHostBackend(readyDir string) *HostBackend {
	return &HostBackend{
		id:       fmt.Sprintf("host-%d", time.Now().UnixNano()),
		readyDir: readyDir,
		active:   make(map[string]*hostHandle),
	}
}

// ID returns the backend's opaque identifier.
func (h *HostBackend) ID() string { return h.id }

// StreamExec starts the command and streams stdout/stderr via the provided sink
// callback. Chunks are batched every 40ms (or flushed at EOF). It returns an
// ExecHandle that can be waited on or cancelled.
func (h *HostBackend) StreamExec(ctx context.Context, req ExecRequest, onOutput func(OutputChunk)) (ExecHandle, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if onOutput == nil {
		onOutput = func(OutputChunk) {}
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("backend: closed")
	}
	h.mu.Unlock()

	if req.VenvPath != "" {
		venv, err := h.ensureVenv(ctx, req)
		if err != nil {
			return nil, err
		}
		req.VenvPath = venv
	}

	var cmd *exec.Cmd
	var err error
	if req.UsePython {
		cmd, err = h.pythonCmd(req)
	} else {
		cmd, err = h.bashCmd(req)
	}
	if err != nil {
		return nil, err
	}

	cmd.Dir = req.WorkDir
	if cmd.Dir == "" {
		cmd.Dir = h.readyDir
	}
	if len(req.Env) > 0 {
		env := os.Environ()
		for k, v := range req.Env {
			env = append(env, fmt.Sprintf("%s=%s", k, v))
		}
		cmd.Env = env
	}
	if err := setProcessGroup(cmd); err != nil {
		return nil, err
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("backend: stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("backend: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		return nil, fmt.Errorf("backend: exec %s: %w", req.Command, err)
	}

	key := req.CallID
	if key == "" {
		key = fmt.Sprintf("call-%d", time.Now().UnixNano())
	}
	handle := &hostHandle{
		backend: h,
		key:     key,
		callID:  req.CallID,
		cmd:     cmd,
		pgid:    cmd.Process.Pid,
		done:    make(chan struct{}),
		started: time.Now(),
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = terminateProcessGroup(cmd, handle.pgid)
		_ = cmd.Wait()
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		return nil, errors.New("backend: closed")
	}
	h.active[key] = handle
	h.mu.Unlock()

	go handle.collect(stdoutPipe, stderrPipe, onOutput)
	go handle.watch(ctx, req.Timeout)
	return handle, nil
}

// Exec runs the command once and returns the combined result.
func (h *HostBackend) Exec(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	handle, err := h.StreamExec(ctx, req, func(OutputChunk) {})
	if err != nil {
		return nil, err
	}
	return handle.Wait()
}

// Close stops the backend and kills every live process group.
func (h *HostBackend) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	handles := make([]*hostHandle, 0, len(h.active))
	for _, handle := range h.active {
		handles = append(handles, handle)
	}
	h.mu.Unlock()

	for _, handle := range handles {
		_ = handle.Cancel()
	}
	for _, handle := range handles {
		<-handle.done
	}
	return nil
}

func (h *HostBackend) bashCmd(req ExecRequest) (*exec.Cmd, error) {
	cmd := req.Command
	if len(req.Args) > 0 {
		cmd = strings.TrimSpace(cmd + " " + strings.Join(req.Args, " "))
	}
	if runtime.GOOS == "windows" {
		return exec.Command("pwsh", "-NoProfile", "-Command", cmd), nil
	}
	return exec.Command("bash", "-lc", cmd), nil
}

func (h *HostBackend) pythonCmd(req ExecRequest) (*exec.Cmd, error) {
	pythonBin := "python3"
	if runtime.GOOS == "windows" {
		pythonBin = "python"
	}
	if req.VenvPath != "" {
		candidate := filepath.Join(req.VenvPath, "bin", "python")
		if runtime.GOOS == "windows" {
			candidate = filepath.Join(req.VenvPath, "Scripts", "python.exe")
		}
		if _, err := os.Stat(candidate); err == nil {
			pythonBin = candidate
		} else {
			return nil, fmt.Errorf("backend: venv python missing at %s", candidate)
		}
	}
	if len(req.Args) > 0 {
		return exec.Command(pythonBin, append([]string{"-c", req.Command}, req.Args...)...), nil
	}
	return exec.Command(pythonBin, "-c", req.Command), nil
}

// ensureVenv creates a per-bot virtualenv on first use. It is safe to call the
// same path concurrently: creation is attempted once and the loser observes
// the complete venv.
func (h *HostBackend) ensureVenv(ctx context.Context, req ExecRequest) (string, error) {
	venv := req.VenvPath
	pythonPath := filepath.Join(venv, "bin", "python")
	if runtime.GOOS == "windows" {
		pythonPath = filepath.Join(venv, "Scripts", "python.exe")
	}
	if _, err := os.Stat(pythonPath); err == nil {
		return venv, nil
	}
	if err := os.MkdirAll(filepath.Dir(venv), 0o755); err != nil {
		return "", fmt.Errorf("backend: create venv parent: %w", err)
	}

	base := "python3"
	if runtime.GOOS == "windows" {
		base = "python"
	}
	if _, err := exec.LookPath(base); err != nil {
		if base == "python3" {
			base = "python"
		}
		if _, err := exec.LookPath(base); err != nil {
			return "", fmt.Errorf("backend: no python interpreter to create venv: %w", err)
		}
	}
	cmd := exec.CommandContext(ctx, base, "-m", "venv", venv)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// A concurrent creator may have won the race.
		if _, statErr := os.Stat(pythonPath); statErr == nil {
			return venv, nil
		}
		return "", fmt.Errorf("backend: create venv %s: %w: %s", venv, err, strings.TrimSpace(string(out)))
	}
	return venv, nil
}

type hostHandle struct {
	backend *HostBackend
	key     string
	callID  string
	cmd     *exec.Cmd
	pgid    int
	done    chan struct{}
	started time.Time

	mu        sync.Mutex
	result    *ExecResult
	waitErr   error
	timedOut  bool
	canceled  bool
	cancelled bool
	seq       uint64
}

func (h *hostHandle) Wait() (*ExecResult, error) {
	<-h.done
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.result == nil {
		return nil, h.waitErr
	}
	cp := *h.result
	return &cp, h.waitErr
}

// Cancel kills the entire process group and makes Wait return promptly.
func (h *hostHandle) Cancel() error {
	h.markCancelled(false)
	return terminateProcessGroup(h.cmd, h.pgid)
}

func (h *hostHandle) markCancelled(timeout bool) {
	h.mu.Lock()
	if timeout {
		h.timedOut = true
	} else {
		h.canceled = true
	}
	h.cancelled = true
	h.mu.Unlock()
}

func (h *hostHandle) watch(ctx context.Context, timeout time.Duration) {
	var deadline <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		deadline = t.C
	}
	select {
	case <-ctx.Done():
		h.markCancelled(false)
		_ = terminateProcessGroup(h.cmd, h.pgid)
	case <-deadline:
		h.markCancelled(true)
		_ = terminateProcessGroup(h.cmd, h.pgid)
	case <-h.done:
	}
}

func (h *hostHandle) collect(stdoutPipe, stderrPipe io.ReadCloser, onOutput func(OutputChunk)) {
	type chunk struct {
		kind StreamKind
		data []byte
	}
	chunks := make(chan chunk, 32)
	chunksIn := (<-chan chunk)(chunks)
	var readers sync.WaitGroup
	readers.Add(2)
	readOne := func(r io.Reader, kind StreamKind) {
		defer readers.Done()
		br := bufio.NewReaderSize(r, 64*1024)
		buf := make([]byte, 32*1024)
		for {
			n, err := br.Read(buf)
			if n > 0 {
				data := append([]byte(nil), buf[:n]...)
				chunks <- chunk{kind: kind, data: data}
			}
			if err != nil {
				return
			}
		}
	}
	go readOne(stdoutPipe, StreamStdout)
	go readOne(stderrPipe, StreamStderr)

	readersDone := make(chan struct{})
	go func() {
		readers.Wait()
		close(chunks)
		close(readersDone)
	}()

	waitCh := make(chan error, 1)
	go func() { waitCh <- h.cmd.Wait() }()

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	var stdout, stderr strings.Builder
	pending := make(map[StreamKind][]byte)
	flush := func() {
		for _, kind := range []StreamKind{StreamStdout, StreamStderr} {
			data := pending[kind]
			if len(data) == 0 {
				continue
			}
			h.mu.Lock()
			h.seq++
			seq := h.seq
			h.mu.Unlock()
			out := append([]byte(nil), data...)
			if kind == StreamStdout {
				stdout.Write(out)
			} else {
				stderr.Write(out)
			}
			onOutput(OutputChunk{Stream: kind, Data: out, Seq: seq})
			delete(pending, kind)
		}
	}

	var waitErr error
	waitDone := false
	readersFinished := false
	var drainTimer <-chan time.Time

	for !(waitDone && readersFinished) {
		select {
		case c, ok := <-chunksIn:
			if !ok {
				chunksIn = nil
				continue
			}
			pending[c.kind] = append(pending[c.kind], c.data...)
		case <-ticker.C:
			flush()
		case err := <-waitCh:
			waitErr = err
			waitDone = true
			// Reap background children that still hold the pipes open.
			_ = terminateProcessGroup(h.cmd, h.pgid)
			drainTimer = time.After(100 * time.Millisecond)
		case <-drainTimer:
			_ = stdoutPipe.Close()
			_ = stderrPipe.Close()
			drainTimer = nil
		case <-readersDone:
			readersFinished = true
			readersDone = nil
		}
	}

	_ = stdoutPipe.Close()
	_ = stderrPipe.Close()
	for c := range chunks {
		pending[c.kind] = append(pending[c.kind], c.data...)
	}
	flush()

	h.mu.Lock()
	exitCode := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}
	res := &ExecResult{
		ExitCode: exitCode,
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		TimedOut: h.timedOut,
		Canceled: h.canceled,
	}
	h.result = res
	h.waitErr = nil
	if waitErr != nil && !h.cancelled && exitCode < 0 {
		h.waitErr = waitErr
	}
	h.mu.Unlock()

	h.backend.mu.Lock()
	delete(h.backend.active, h.key)
	h.backend.mu.Unlock()
	close(h.done)
}
