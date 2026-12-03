package contextmw

import (
	"context"
	"strings"
	"unicode/utf8"
)

const toolInstructions = `You can use these tools by writing a bracket call on its own line:
[read_file path="FILE" start_line=1 end_line=50]
[edit_file path="FILE"]
<<<
old text
===
new text
>>>
[/edit_file]
[create_file path="FILE"]
file contents
[/create_file]
[delete_file path="FILE"]
[bash]
shell command
[/bash]
[python]
python code
[/python]`

// RollingWindowMiddleware keeps the system prompt and fits the most recent
// channel history into a conservative character/token budget.
type RollingWindowMiddleware struct {
	// NativeTools is the bot's provider.native_tools setting. When false the
	// middleware appends concise bracket-syntax tool instructions.
	NativeTools bool
	// DefaultMaxTokens is used when ContextRequest.MaxTokens is not positive.
	DefaultMaxTokens int
}

// NewRollingWindow creates a rolling-window middleware for one bot.
func NewRollingWindow(nativeTools bool) *RollingWindowMiddleware {
	return &RollingWindowMiddleware{NativeTools: nativeTools, DefaultMaxTokens: 8192}
}

// Name implements ContextMiddleware.
func (m *RollingWindowMiddleware) Name() string { return "rolling_window" }

// PrepareContext implements ContextMiddleware.
func (m *RollingWindowMiddleware) PrepareContext(_ context.Context, req ContextRequest) (*ContextPayload, error) {
	system := req.SystemPrompt
	if !m.NativeTools && !strings.Contains(system, "[read_file") {
		if strings.TrimSpace(system) == "" {
			system = toolInstructions
		} else {
			system = strings.TrimRight(system, "\n") + "\n\n" + toolInstructions
		}
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = m.DefaultMaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	systemTokens := estimateText(system)
	messages := make([]ChatMessage, 0, len(req.History))
	used := systemTokens
	start := len(req.History)

	// Walk backwards so the newest messages win, then keep chronology.
	for i := len(req.History) - 1; i >= 0; i-- {
		msg := req.History[i]
		role := normalizeRole(msg.Role)
		content := msg.Content
		if role == "system" {
			// System history is already represented by SystemPrompt.
			continue
		}
		cost := estimateMessage(content)
		if used+cost > maxTokens {
			break
		}
		used += cost
		start = i
	}

	if start == len(req.History) && len(req.History) > 0 {
		// Even the newest message does not fit. Preserve the newest turn,
		// truncated to the remaining budget.
		last := req.History[len(req.History)-1]
		remaining := maxTokens - systemTokens
		if remaining < 1 {
			remaining = 1
		}
		content := last.Content
		maxChars := remaining * 4
		if utf8.RuneCountInString(content) > maxChars {
			runes := []rune(content)
			content = string(runes[len(runes)-maxChars:])
		}
		role := normalizeRole(last.Role)
		if role != "system" {
			messages = append(messages, ChatMessage{
				Role: role, Name: last.SenderID, Content: content,
			})
			used += estimateMessage(content)
		}
	} else {
		for _, msg := range req.History[start:] {
			role := normalizeRole(msg.Role)
			if role == "system" {
				continue
			}
			messages = append(messages, ChatMessage{
				Role: role, Name: msg.SenderID, Content: msg.Content,
			})
		}
	}

	return &ContextPayload{
		SystemPrompt:    system,
		Messages:        messages,
		EstimatedTokens: used,
	}, nil
}

// OnMessageStored implements ContextMiddleware.
func (m *RollingWindowMiddleware) OnMessageStored(context.Context, StoredMessage) error {
	return nil
}

func normalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "assistant", "bot":
		return "assistant"
	case "system":
		return "system"
	case "tool":
		return "tool"
	default:
		return "user"
	}
}

// estimateText uses the conservative ~4 chars/token estimator from the spec,
// with a small per-message overhead.
func estimateText(text string) int {
	chars := utf8.RuneCountInString(text)
	return (chars + 3) / 4
}

func estimateMessage(content string) int {
	return estimateText(content) + 4
}
