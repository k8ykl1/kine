package contextmw

import (
	"context"
	"strings"
	"testing"
)

func TestRollingWindowPreservesSystemAndRecentChronology(t *testing.T) {
	m := NewRollingWindow(true)
	m.DefaultMaxTokens = 40
	history := []StoredMessage{
		{ID: "1", Role: "user", SenderID: "user", Content: strings.Repeat("old ", 200)},
		{ID: "2", Role: "assistant", SenderID: "bot", Content: "middle reply"},
		{ID: "3", Role: "user", SenderID: "user", Content: "newest question"},
	}
	payload, err := m.PrepareContext(context.Background(), ContextRequest{
		SystemPrompt: "You are a careful coding bot.",
		MaxTokens:    40,
		History:      history,
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload.SystemPrompt != "You are a careful coding bot." {
		t.Fatalf("system prompt changed: %q", payload.SystemPrompt)
	}
	if len(payload.Messages) == 0 || len(payload.Messages) > 2 {
		t.Fatalf("messages = %+v", payload.Messages)
	}
	last := payload.Messages[len(payload.Messages)-1]
	if last.Content != "newest question" || last.Role != "user" {
		t.Fatalf("newest message not preserved: %+v", payload.Messages)
	}
	if payload.EstimatedTokens > 40 {
		t.Fatalf("estimated tokens = %d > budget", payload.EstimatedTokens)
	}
	if len(payload.Messages) == 2 {
		if payload.Messages[0].Role != "assistant" || payload.Messages[1].Role != "user" {
			t.Fatalf("chronology broken: %+v", payload.Messages)
		}
	}
}

func TestRollingWindowAddsBracketInstructionsForNonNativeTools(t *testing.T) {
	m := NewRollingWindow(false)
	payload, err := m.PrepareContext(context.Background(), ContextRequest{
		SystemPrompt: "Base prompt.",
		MaxTokens:    1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Base prompt.", "[read_file", "[edit_file", "[create_file", "[delete_file", "[bash]", "[python]"} {
		if !strings.Contains(payload.SystemPrompt, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, payload.SystemPrompt)
		}
	}
}

func TestRollingWindowNativeToolsLeavesPromptAlone(t *testing.T) {
	m := NewRollingWindow(true)
	payload, err := m.PrepareContext(context.Background(), ContextRequest{
		SystemPrompt: "Base prompt.",
		MaxTokens:    1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload.SystemPrompt != "Base prompt." {
		t.Fatalf("system prompt = %q", payload.SystemPrompt)
	}
}

func TestRollingWindowTruncatesOversizedNewestMessage(t *testing.T) {
	m := NewRollingWindow(true)
	m.DefaultMaxTokens = 20
	payload, err := m.PrepareContext(context.Background(), ContextRequest{
		SystemPrompt: "short",
		History: []StoredMessage{
			{Role: "user", Content: strings.Repeat("x", 1000) + "END"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Messages) != 1 {
		t.Fatalf("messages = %+v", payload.Messages)
	}
	if !strings.HasSuffix(payload.Messages[0].Content, "END") {
		t.Fatalf("newest content not preserved from tail")
	}
	if payload.EstimatedTokens > 40 {
		t.Fatalf("estimated tokens = %d", payload.EstimatedTokens)
	}
}

func TestRollingWindowOnMessageStoredNoop(t *testing.T) {
	m := NewRollingWindow(true)
	if err := m.OnMessageStored(context.Background(), StoredMessage{}); err != nil {
		t.Fatal(err)
	}
	if m.Name() != "rolling_window" {
		t.Fatalf("Name = %q", m.Name())
	}
}
