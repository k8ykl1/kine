package backend

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStreamExecStreamsAndWaits(t *testing.T) {
	h := NewHostBackend(t.TempDir())
	defer h.Close()

	var mu sync.Mutex
	var out strings.Builder
	handle, err := h.StreamExec(context.Background(), ExecRequest{
		CallID:  "stream-1",
		Command: `printf 'one\n'; sleep 0.05; printf 'two\n'`,
		Timeout: 5 * time.Second,
	}, func(c OutputChunk) {
		mu.Lock()
		out.Write(c.Data)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := handle.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.TimedOut || res.Canceled {
		t.Fatalf("result = %+v", res)
	}
	mu.Lock()
	got := out.String()
	mu.Unlock()
	if got != "one\ntwo\n" || res.Stdout != "one\ntwo\n" {
		t.Fatalf("stream=%q stdout=%q", got, res.Stdout)
	}
}

func TestCancelKillsProcessGroup(t *testing.T) {
	h := NewHostBackend(t.TempDir())
	defer h.Close()

	before := runtime.NumGoroutine()
	handle, err := h.StreamExec(context.Background(), ExecRequest{
		CallID:  "cancel-1",
		Command: `sleep 60 & sleep 60`,
	}, func(OutputChunk) {})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := handle.Cancel(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var res *ExecResult
	var waitErr error
	go func() {
		res, waitErr = handle.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Cancel did not unblock Wait within 500ms")
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if res == nil || !res.Canceled {
		t.Fatalf("result = %+v, want canceled", res)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cancel took %v", elapsed)
	}

	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutines = %d, baseline = %d (reader leak?)", n, before)
	}
}

func TestTimeoutMarksResult(t *testing.T) {
	h := NewHostBackend(t.TempDir())
	defer h.Close()

	start := time.Now()
	res, err := h.Exec(context.Background(), ExecRequest{
		CallID:  "timeout-1",
		Command: "sleep 5",
		Timeout: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("result = %+v, want TimedOut", res)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
}

func TestPythonUsesManagedVenv(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	h := NewHostBackend(t.TempDir())
	defer h.Close()

	venv := filepath.Join(t.TempDir(), "bots", "tester", "venv")
	res, err := h.Exec(context.Background(), ExecRequest{
		CallID:    "py-1",
		UsePython: true,
		VenvPath:  venv,
		Command:   "import sys; print(sys.prefix)",
		Timeout:   30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(res.Stdout, venv) {
		t.Fatalf("python prefix %q does not use venv %q", res.Stdout, venv)
	}
}

func TestExecCapturesStderrAndExitCode(t *testing.T) {
	h := NewHostBackend(t.TempDir())
	defer h.Close()

	res, err := h.Exec(context.Background(), ExecRequest{
		CallID:  "stderr-1",
		Command: "printf 'bad' >&2; exit 7",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 7 || res.Stderr != "bad" {
		t.Fatalf("result = %+v", res)
	}
}
