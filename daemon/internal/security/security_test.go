package security

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kine/internal/tools"
)

func makeJail(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "workspace")
	outside = filepath.Join(base, "outside")
	for _, dir := range []string{
		root, filepath.Join(root, "src"), outside, filepath.Join(outside, "secret"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret", "key.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, outside
}

func TestJailPathExistingFiles(t *testing.T) {
	root, _ := makeJail(t)
	resolved, inside, err := JailPath(root, "src/main.go")
	if err != nil {
		t.Fatalf("JailPath: %v", err)
	}
	if !inside {
		t.Fatalf("src/main.go should be inside, resolved=%s", resolved)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(root, "src", "main.go"))
	if resolved != want {
		t.Fatalf("resolved = %q, want %q", resolved, want)
	}
}

func TestJailPathSymlinkEscapeExistingAndNonexistent(t *testing.T) {
	root, outside := makeJail(t)
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}

	// Existing target reached through an escaping symlink.
	resolved, inside, err := JailPath(root, "escape/secret/key.txt")
	if err != nil {
		t.Fatalf("JailPath existing: %v", err)
	}
	if inside || !strings.HasPrefix(resolved, outside) {
		t.Fatalf("escaping symlink accepted: inside=%v resolved=%s", inside, resolved)
	}

	// Non-existent target (create_file) through the same escaping symlink:
	// nearest existing ancestor is the symlink target directory.
	resolved, inside, err = JailPath(root, "escape/secret/new/key.txt")
	if err != nil {
		t.Fatalf("JailPath nonexistent: %v", err)
	}
	if inside || !strings.HasPrefix(resolved, outside) {
		t.Fatalf("escaping create_file accepted: inside=%v resolved=%s", inside, resolved)
	}
}

func TestJailPathSymlinkInsideRoot(t *testing.T) {
	root, _ := makeJail(t)
	if err := os.MkdirAll(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	resolved, inside, err := JailPath(root, "alias/nested/new.go")
	if err != nil {
		t.Fatalf("JailPath nested create: %v", err)
	}
	want := filepath.Join(root, "real", "nested", "new.go")
	if !inside || resolved != want {
		t.Fatalf("nested create through internal symlink: inside=%v resolved=%s want=%s", inside, resolved, want)
	}
}

func TestJailPathRejectsTraversalAndAbsoluteEscape(t *testing.T) {
	root, outside := makeJail(t)
	for _, target := range []string{
		"../outside/secret/key.txt",
		"src/../../outside/secret/key.txt",
		filepath.Join(outside, "secret", "key.txt"),
	} {
		resolved, inside, err := JailPath(root, target)
		if err == nil && inside {
			t.Errorf("target %q incorrectly accepted: resolved=%s", target, resolved)
		}
	}
	// A path that climbs then returns still contains ".." and is rejected.
	if _, _, err := JailPath(root, "src/../src/main.go"); err == nil {
		t.Error(".. component should always be rejected")
	}
}

func TestJailPathSymlinkLoopAndMissingRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("loop2", filepath.Join(root, "loop1")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop1", filepath.Join(root, "loop2")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := JailPath(root, "loop1/file"); err == nil {
		t.Error("symlink loop should error")
	}
	if _, _, err := JailPath(filepath.Join(root, "missing-root"), "file"); err == nil {
		t.Error("missing workspace root should error")
	}
}

func TestEvaluateTrustMatrix(t *testing.T) {
	prefixes := []string{"git status", "go test"}

	cases := []struct {
		name      string
		mode      tools.TrustMode
		tool      string
		inside    bool
		command   string
		session   bool
		autoAllow bool
	}{
		{"ask-read-inside", tools.TrustAsk, "read_file", true, "", false, true},
		{"ask-read-outside", tools.TrustAsk, "read_file", false, "", false, false},
		{"ask-write-inside", tools.TrustAsk, "create_file", true, "", false, false},
		{"ask-delete", tools.TrustAsk, "delete_file", true, "", false, false},
		{"ask-bash-allowed-prefix", tools.TrustAsk, "bash", true, "git status --short", false, false},
		{"ask-python", tools.TrustAsk, "python", true, "", false, false},
		{"workspace-read", tools.TrustWorkspace, "read_file", true, "", false, true},
		{"workspace-create", tools.TrustWorkspace, "create_file", true, "", false, true},
		{"workspace-edit", tools.TrustWorkspace, "edit_file", true, "", false, true},
		{"workspace-create-outside", tools.TrustWorkspace, "create_file", false, "", false, false},
		{"workspace-delete", tools.TrustWorkspace, "delete_file", true, "", false, false},
		{"workspace-python", tools.TrustWorkspace, "python", true, "", false, false},
		{"workspace-bash-allowed", tools.TrustWorkspace, "bash", true, "git status --short", false, true},
		{"workspace-bash-go-test", tools.TrustWorkspace, "bash", true, "go test ./...", false, true},
		{"workspace-bash-unlisted", tools.TrustWorkspace, "bash", true, "curl example.com", false, false},
		{"workspace-bash-injection", tools.TrustWorkspace, "bash", true, "git status; rm -rf /", false, false},
		{"workspace-bash-pipe", tools.TrustWorkspace, "bash", true, "git status | rm -rf /", false, false},
		{"workspace-bash-newline", tools.TrustWorkspace, "bash", true, "git status\nrm -rf /", false, false},
		{"workspace-edit-session", tools.TrustWorkspace, "edit_file", false, "", true, true},
		{"autonomous-outside", tools.TrustAutonomous, "read_file", false, "", false, true},
		{"autonomous-python", tools.TrustAutonomous, "python", true, "", false, true},
		{"autonomous-delete", tools.TrustAutonomous, "delete_file", true, "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allow, reason := EvaluateTrust(tc.mode, tc.tool, tc.inside, tc.command, prefixes, tc.session)
			if allow != tc.autoAllow {
				t.Fatalf("allow=%v want %v (reason %q)", allow, tc.autoAllow, reason)
			}
			if reason == "" {
				t.Fatal("empty reason")
			}
		})
	}
}

func TestCommandAllowedRejectsPrefixLookalikes(t *testing.T) {
	prefixes := []string{"git status"}
	for _, cmd := range []string{
		"git statusfoo", "git\tstatusx", "git status && rm -rf /", "git $(whoami) status",
		"git status `id`", "git status > /etc/passwd", "git status\nrm -rf /", "",
	} {
		if CommandAllowed(cmd, prefixes) {
			t.Errorf("CommandAllowed(%q) = true", cmd)
		}
	}
	if !CommandAllowed("git status", prefixes) {
		t.Error("exact prefix should be allowed")
	}
	if !CommandAllowed("git status --porcelain", prefixes) {
		t.Error("prefix with space should be allowed")
	}
}

func TestNextHopBreaksLoops(t *testing.T) {
	cases := []struct {
		parent, maxHops, wantHop int
		wantPause                bool
	}{
		{0, 8, 1, false},
		{6, 8, 7, false},
		{7, 8, 8, true},
		{9, 8, 10, true},
		{2, 3, 3, true},
		{1, 3, 2, false},
		{7, 0, 8, true}, // default max_hops
	}
	for _, tc := range cases {
		hop, pause := NextHop(tc.parent, tc.maxHops)
		if hop != tc.wantHop || pause != tc.wantPause {
			t.Errorf("NextHop(%d,%d) = (%d,%v), want (%d,%v)",
				tc.parent, tc.maxHops, hop, pause, tc.wantHop, tc.wantPause)
		}
	}
}

func TestSessionApprovalsConcurrency(t *testing.T) {
	s := NewSessionApprovals()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ch, bot := fmt.Sprintf("ch%d", i%4), fmt.Sprintf("bot%d", i%2)
			s.Approve(ch, bot, "bash")
			if !s.IsApproved(ch, bot, "bash") {
				t.Errorf("approval lost for %s/%s", ch, bot)
			}
		}(i)
	}
	wg.Wait()
	// i%4 channels x i%2 bots yields 4 distinct (channel, bot) pairs.
	if s.Len() != 4 {
		t.Fatalf("Len = %d, want 4", s.Len())
	}
	s.Reset("ch0", "bot0")
	if s.IsApproved("ch0", "bot0", "bash") {
		t.Error("Reset failed")
	}
}

func TestApprovalGatePauseAndResume(t *testing.T) {
	gate := NewApprovalGate()
	ch := gate.Request("a1")
	if gate.PendingCount() != 1 {
		t.Fatalf("PendingCount = %d", gate.PendingCount())
	}

	received := make(chan tools.ApprovalResponse, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		received <- <-ch
	}()

	select {
	case <-received:
		t.Fatal("tool resumed before approval")
	case <-time.After(20 * time.Millisecond):
	}

	if !gate.Resolve("a1", tools.ApprovalResponse{Decision: tools.DecisionApproveOnce, Note: "ok"}) {
		t.Fatal("Resolve returned false")
	}
	select {
	case resp := <-received:
		if resp.Decision != tools.DecisionApproveOnce || resp.Note != "ok" {
			t.Fatalf("response = %+v", resp)
		}
	case <-time.After(time.Second):
		t.Fatal("tool did not resume")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("waiter goroutine leaked")
	}
	if gate.Resolve("a1", tools.ApprovalResponse{Decision: tools.DecisionDeny}) {
		t.Fatal("double resolve should fail")
	}
	if gate.PendingCount() != 0 {
		t.Fatalf("PendingCount after resolve = %d", gate.PendingCount())
	}
}

func TestApprovalGateCancelAndSupersede(t *testing.T) {
	gate := NewApprovalGate()

	ch := gate.Request("a2")
	go func() { _ = <-ch }() //nolint:govet // deliberately abandoned waiter
	if !gate.Cancel("a2", "timed out") {
		t.Fatal("Cancel returned false")
	}
	if gate.PendingCount() != 0 {
		t.Fatal("cancel did not clear pending")
	}

	first := gate.Request("a3")
	second := gate.Request("a3")
	select {
	case resp := <-first:
		if resp.Decision != tools.DecisionDeny {
			t.Fatalf("superseded waiter got %+v", resp)
		}
	case <-time.After(time.Second):
		t.Fatal("superseded waiter blocked")
	}
	if !gate.Resolve("a3", tools.ApprovalResponse{Decision: tools.DecisionApproveSession}) {
		t.Fatal("second request should resolve")
	}
	select {
	case resp := <-second:
		if resp.Decision != tools.DecisionApproveSession {
			t.Fatalf("second waiter got %+v", resp)
		}
	case <-time.After(time.Second):
		t.Fatal("second waiter blocked")
	}
}

func TestApprovalGateManyConcurrentRequests(t *testing.T) {
	gate := NewApprovalGate()
	const n = 32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("approval-%d", i)
			ch := gate.Request(id)
			go func() { gate.Resolve(id, tools.ApprovalResponse{Decision: tools.DecisionApproveOnce}) }()
			select {
			case resp := <-ch:
				if resp.Decision != tools.DecisionApproveOnce {
					t.Errorf("%s: %+v", id, resp)
				}
			case <-time.After(2 * time.Second):
				t.Errorf("%s timed out", id)
			}
		}(i)
	}
	wg.Wait()
	if gate.PendingCount() != 0 {
		t.Fatalf("PendingCount = %d", gate.PendingCount())
	}
}
