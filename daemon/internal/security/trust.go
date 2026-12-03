package security

import (
	"fmt"
	"strings"
	"sync"

	"kine/internal/tools"
)

// shellMeta is the set of characters that make an "allowed prefix" unsafe.
// A command containing any of these must not auto-run, even if its first token
// matches an allowed prefix.
var shellMeta = []string{";", "&", "|", "$", "`", ">", "<", "\n", "(", ")"}

// EvaluateTrust decides whether a tool call may run without an approval gate.
// The returned reason is safe to surface in an approval:requested notification.
func EvaluateTrust(mode tools.TrustMode, toolName string, insideWorkspace bool, command string, allowedPrefixes []string, sessionApproved bool) (bool, string) {
	if sessionApproved {
		return true, fmt.Sprintf("session approval active for %s", toolName)
	}
	switch mode {
	case tools.TrustAutonomous:
		return true, "autonomous trust mode"

	case tools.TrustAsk:
		if toolName == "read_file" && insideWorkspace {
			return true, "read_file inside workspace"
		}
		return false, fmt.Sprintf("%s requires approval in ask mode", toolName)

	case tools.TrustWorkspace:
		switch toolName {
		case "read_file", "create_file", "edit_file":
			if insideWorkspace {
				return true, toolName + " inside workspace"
			}
			return false, toolName + " outside workspace requires approval"
		case "bash":
			if commandAllowed(command, allowedPrefixes) {
				return true, "bash command matches an allowed prefix"
			}
			return false, "bash requires approval in workspace mode"
		case "delete_file":
			return false, "delete_file requires approval in workspace mode"
		case "python":
			return false, "python requires approval in workspace mode"
		default:
			return false, fmt.Sprintf("unknown tool %q requires approval", toolName)
		}

	default:
		return false, fmt.Sprintf("unknown trust mode %q", mode)
	}
}

// CommandAllowed reports whether command is exactly an allowed prefix followed
// by whitespace (or the prefix itself), with no shell metacharacters anywhere.
func CommandAllowed(command string, allowedPrefixes []string) bool {
	return commandAllowed(command, allowedPrefixes)
}

func commandAllowed(command string, allowedPrefixes []string) bool {
	command = strings.TrimSpace(command)
	if command == "" || hasShellMeta(command) {
		return false
	}
	for _, prefix := range allowedPrefixes {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" {
			continue
		}
		if command == prefix || strings.HasPrefix(command, prefix+" ") || strings.HasPrefix(command, prefix+"\t") {
			return true
		}
	}
	return false
}

func hasShellMeta(command string) bool {
	for _, meta := range shellMeta {
		if strings.Contains(command, meta) {
			return true
		}
	}
	return false
}

// NextHop computes a bot reply's hop count and reports whether the chain must
// be paused. SPEC section 7: a chain stops dispatching when nextHop reaches
// channel.max_hops (default 8), and the daemon sets chain_paused = 1.
func NextHop(parentHop, maxHops int) (nextHop int, pause bool) {
	if maxHops <= 0 {
		maxHops = 8
	}
	nextHop = parentHop + 1
	if nextHop >= maxHops {
		return nextHop, true
	}
	return nextHop, false
}

// SessionKey identifies a session-scoped approval for one tool in one channel.
type SessionKey struct {
	ChannelID string
	BotID     string
	ToolName  string
}

// SessionApprovals is a concurrency-safe registry of approve_session grants.
type SessionApprovals struct {
	mu      sync.RWMutex
	granted map[SessionKey]struct{}
}

// NewSessionApprovals creates an empty session approval registry.
func NewSessionApprovals() *SessionApprovals {
	return &SessionApprovals{granted: make(map[SessionKey]struct{})}
}

// Approve grants a session approval for the (channel, bot, tool) triple.
func (s *SessionApprovals) Approve(channelID, botID, toolName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.granted == nil {
		s.granted = make(map[SessionKey]struct{})
	}
	s.granted[SessionKey{channelID, botID, toolName}] = struct{}{}
}

// IsApproved reports whether a session grant exists.
func (s *SessionApprovals) IsApproved(channelID, botID, toolName string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.granted[SessionKey{channelID, botID, toolName}]
	return ok
}

// Reset drops all session grants for a bot in a channel.
func (s *SessionApprovals) Reset(channelID, botID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.granted {
		if key.ChannelID == channelID && key.BotID == botID {
			delete(s.granted, key)
		}
	}
}

// Len returns the number of active grants (for tests/diagnostics).
func (s *SessionApprovals) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.granted)
}

// ApprovalGate suspends a tool goroutine until the user answers an approval
// request. Each pending request owns a buffered decision channel so a resolve
// never blocks on a slow consumer and no goroutine leaks on cancellation.
type ApprovalGate struct {
	mu       sync.Mutex
	pending  map[string]chan tools.ApprovalResponse
	sessions *SessionApprovals
}

// NewApprovalGate creates an empty gate.
func NewApprovalGate() *ApprovalGate {
	return &ApprovalGate{
		pending:  make(map[string]chan tools.ApprovalResponse),
		sessions: NewSessionApprovals(),
	}
}

// Sessions returns the gate's session approval registry.
func (g *ApprovalGate) Sessions() *SessionApprovals { return g.sessions }

// Request creates (or replaces) the pause channel for approvalID. Replacing a
// pending request denies the old one so its waiter can never block forever.
func (g *ApprovalGate) Request(approvalID string) <-chan tools.ApprovalResponse {
	g.mu.Lock()
	defer g.mu.Unlock()
	if old, ok := g.pending[approvalID]; ok {
		delete(g.pending, approvalID)
		select {
		case old <- tools.ApprovalResponse{Decision: tools.DecisionDeny, Note: "superseded"}:
		default:
		}
	}
	ch := make(chan tools.ApprovalResponse, 1)
	g.pending[approvalID] = ch
	return ch
}

// Resolve delivers a decision to a waiting request. It returns false if no
// such request is pending (e.g. the tool already timed out).
func (g *ApprovalGate) Resolve(approvalID string, resp tools.ApprovalResponse) bool {
	g.mu.Lock()
	ch, ok := g.pending[approvalID]
	if ok {
		delete(g.pending, approvalID)
	}
	g.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- resp:
		return true
	default:
		return false
	}
}

// Cancel denies a pending request, unblocking its waiter.
func (g *ApprovalGate) Cancel(approvalID string, note string) bool {
	return g.Resolve(approvalID, tools.ApprovalResponse{Decision: tools.DecisionDeny, Note: note})
}

// PendingCount returns the number of unresolved requests (for tests).
func (g *ApprovalGate) PendingCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.pending)
}
