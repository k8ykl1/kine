package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kine/internal/backend"
)

type sinkRecord struct {
	mu    sync.Mutex
	calls []sinkCall
}

type sinkCall struct {
	callID string
	stream string
	chunk  string
	seq    uint64
	done   bool
	exit   int
}

func (s *sinkRecord) OnToolOutput(callID, stream, chunk string, seq uint64, done bool, exitCode int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, sinkCall{callID, stream, chunk, seq, done, exitCode})
}

func (s *sinkRecord) snapshot() []sinkCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]sinkCall, len(s.calls))
	copy(out, s.calls)
	return out
}

func TestStaticRegistryHasSixTools(t *testing.T) {
	r := NewStaticRegistryWithOptions(ToolOptions{HomeDir: t.TempDir()})
	defer r.Close()
	if got := len(r.List()); got != 6 {
		t.Fatalf("List() = %d tools, want 6", got)
	}
	for _, name := range []string{"read_file", "edit_file", "create_file", "delete_file", "bash", "python"} {
		if _, ok := r.Get(name); !ok {
			t.Fatalf("missing tool %q", name)
		}
	}
}

func TestReadAndCreateFile(t *testing.T) {
	dir := t.TempDir()
	r := NewStaticRegistryWithOptions(ToolOptions{HomeDir: t.TempDir()})
	defer r.Close()
	ctx := context.Background()

	if _, err := r.Execute(ctx, ToolCall{ID: "c1", Name: "create_file", Args: map[string]any{
		"path": "nested/hello.txt", "content": "one\ntwo\nthree\n",
	}}, dir, nil); err != nil {
		t.Fatal(err)
	}
	res, err := r.Execute(ctx, ToolCall{ID: "r1", Name: "read_file", Args: map[string]any{
		"path": "nested/hello.txt", "start_line": int64(2), "end_line": int64(3),
	}}, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "two\nthree\n" {
		t.Fatalf("output = %q", res.Output)
	}
	if _, err := r.Execute(ctx, ToolCall{ID: "r2", Name: "read_file", Args: map[string]any{
		"path": "../escape",
	}}, dir, nil); err == nil {
		t.Fatal("path traversal should fail")
	}
}

func TestEditFileDiffHunks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewStaticRegistryWithOptions(ToolOptions{HomeDir: t.TempDir()})
	defer r.Close()
	res, err := r.Execute(context.Background(), ToolCall{ID: "e1", Name: "edit_file", Args: map[string]any{
		"path": "main.go", "old_text": "beta\ngamma\n", "new_text": "BETA\nDELTA\n",
	}}, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.DiffHunks) != 1 {
		t.Fatalf("hunks = %+v", res.DiffHunks)
	}
	h := res.DiffHunks[0]
	if h.FilePath != "main.go" || h.OldStart != 2 || h.OldCount != 2 || h.NewCount != 2 {
		t.Fatalf("hunk = %+v", h)
	}
	if strings.Join(h.Lines, "|") != "-beta|-gamma|+BETA|+DELTA" {
		t.Fatalf("lines = %+v", h.Lines)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "alpha\nBETA\nDELTA\n" {
		t.Fatalf("file = %q", data)
	}

	if _, err := r.Execute(context.Background(), ToolCall{ID: "e2", Name: "edit_file", Args: map[string]any{
		"path": "main.go", "old_text": "missing", "new_text": "x",
	}}, dir, nil); err == nil {
		t.Fatal("missing old_text should fail")
	}
	// Ambiguous match must fail without modifying the file.
	if err := os.WriteFile(path, []byte("x\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Execute(context.Background(), ToolCall{ID: "e3", Name: "edit_file", Args: map[string]any{
		"path": "main.go", "old_text": "x", "new_text": "y",
	}}, dir, nil); err == nil {
		t.Fatal("ambiguous old_text should fail")
	}
}

func TestDeleteFileSoftAndHard(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()

	soft := NewStaticRegistryWithOptions(ToolOptions{HomeDir: home})
	defer soft.Close()
	path := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(path, []byte("bye"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := soft.Execute(context.Background(), ToolCall{ID: "d1", Name: "delete_file", Args: map[string]any{
		"path": "old.txt",
	}}, dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".harness-trash"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), "_old.txt") {
		t.Fatalf("trash entries = %+v", entries)
	}

	// Hard delete is rejected unless explicitly allowed.
	path = filepath.Join(dir, "hard.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := soft.Execute(context.Background(), ToolCall{ID: "d2", Name: "delete_file", Args: map[string]any{
		"path": "hard.txt", "hard": true,
	}}, dir, nil); err == nil {
		t.Fatal("hard delete should be denied by default")
	}
	hard := NewStaticRegistryWithOptions(ToolOptions{HomeDir: home, HardDeleteAllowed: true})
	defer hard.Close()
	if _, err := hard.Execute(context.Background(), ToolCall{ID: "d3", Name: "delete_file", Args: map[string]any{
		"path": "hard.txt", "hard": true,
	}}, dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("hard-deleted file still exists: %v", err)
	}
}

func TestBashStreamsLiveOutput(t *testing.T) {
	dir := t.TempDir()
	host := backend.NewHostBackend(dir)
	defer host.Close()
	r := NewStaticRegistryWithOptions(ToolOptions{Backend: host, HomeDir: t.TempDir()})
	defer r.Close()
	sink := &sinkRecord{}

	done := make(chan struct{})
	var res *ToolResult
	var runErr error
	go func() {
		res, runErr = r.Execute(context.Background(), ToolCall{ID: "b1", Name: "bash", Args: map[string]any{
			"command": "printf 'live\\n'; sleep 0.3; printf 'done\\n'",
		}}, dir, sink)
		close(done)
	}()

	deadline := time.After(250 * time.Millisecond)
	for {
		calls := sink.snapshot()
		live := false
		for _, c := range calls {
			if strings.Contains(c.chunk, "live") {
				live = true
			}
		}
		if live {
			break
		}
		select {
		case <-done:
			t.Fatalf("execution finished before live chunk; calls=%+v res=%+v err=%v", calls, res, runErr)
		case <-deadline:
			t.Fatalf("no live chunk before timeout; calls=%+v", calls)
		case <-time.After(10 * time.Millisecond):
		}
	}
	<-done
	if runErr != nil {
		t.Fatal(runErr)
	}
	if res.ExitCode != 0 || res.Output != "live\ndone\n" {
		t.Fatalf("result = %+v", res)
	}
	calls := sink.snapshot()
	if len(calls) < 2 || !calls[len(calls)-1].done {
		t.Fatalf("sink calls = %+v, want live chunks and done", calls)
	}
}

func TestBashCancelKillsChild(t *testing.T) {
	dir := t.TempDir()
	host := backend.NewHostBackend(dir)
	defer host.Close()
	r := NewStaticRegistryWithOptions(ToolOptions{Backend: host, HomeDir: t.TempDir()})
	defer r.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var res *ToolResult
	var runErr error
	go func() {
		res, runErr = r.Execute(ctx, ToolCall{ID: "b2", Name: "bash", Args: map[string]any{
			"command": "sleep 60",
		}}, dir, nil)
		close(done)
	}()
	time.Sleep(80 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("context cancel did not stop bash within 500ms")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cancel took %v", elapsed)
	}
	if runErr != nil {
		t.Fatal(runErr)
	}
	if res == nil || res.Error != "canceled" {
		t.Fatalf("result = %+v", res)
	}
}
