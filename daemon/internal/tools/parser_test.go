package tools

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseBracketSingleLine(t *testing.T) {
	text := `Sure, here is what I found:
[read_file path="main.go" start_line=1 end_line=50]
[delete_file path="tmp/old.txt"]
Done.`
	calls, err := ParseBracket(text)
	if err != nil {
		t.Fatalf("ParseBracket: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want 2", calls)
	}
	if calls[0].Name != "read_file" || calls[0].Args["path"] != "main.go" ||
		calls[0].Args["start_line"] != int64(1) || calls[0].Args["end_line"] != int64(50) {
		t.Fatalf("read_file call = %+v", calls[0])
	}
	if calls[1].Name != "delete_file" || calls[1].Args["path"] != "tmp/old.txt" {
		t.Fatalf("delete_file call = %+v", calls[1])
	}
	for _, c := range calls {
		if c.ID == "" {
			t.Error("empty call id")
		}
	}
}

func TestParseBracketMultilineBlocks(t *testing.T) {
	text := `[create_file path="src/hello.go"]
package main

func main() {}
[/create_file]
[bash]
go test ./...
[/bash]
[python]
print(2 + 2)
[/python]
[edit_file path="src/hello.go"]
<<<
old line 1
old line 2
===
new line 1
new line 2
new line 3
>>>
[/edit_file]`
	calls, err := ParseBracket(text)
	if err != nil {
		t.Fatalf("ParseBracket: %v", err)
	}
	if len(calls) != 4 {
		t.Fatalf("calls = %+v, want 4", calls)
	}
	want := []struct {
		name string
		key  string
		val  string
	}{
		{"create_file", "content", "package main\n\nfunc main() {}"},
		{"bash", "command", "go test ./..."},
		{"python", "code", "print(2 + 2)"},
		{"edit_file", "old_text", "old line 1\nold line 2"},
	}
	for i, w := range want {
		if calls[i].Name != w.name {
			t.Fatalf("call %d name = %q, want %q", i, calls[i].Name, w.name)
		}
		if got, _ := calls[i].Args[w.key].(string); got != w.val {
			t.Fatalf("call %d %s = %q, want %q", i, w.key, got, w.val)
		}
	}
	if got, _ := calls[3].Args["new_text"].(string); got != "new line 1\nnew line 2\nnew line 3" {
		t.Fatalf("new_text = %q", got)
	}
}

func TestParseBracketQuotedEscapesAndProse(t *testing.T) {
	text := `[create_file path="src/a \"quoted\".go"]
line one
line two
[/create_file]
[just a note with brackets]
[read_file path="a=b.go"]`
	calls, err := ParseBracket(text)
	if err != nil {
		t.Fatalf("ParseBracket: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want 2", calls)
	}
	if got, _ := calls[0].Args["path"].(string); got != `src/a "quoted".go` {
		t.Fatalf("path = %q", got)
	}
	if got, _ := calls[0].Args["content"].(string); got != "line one\nline two" {
		t.Fatalf("content = %q", got)
	}
	if calls[1].Args["path"] != "a=b.go" {
		t.Fatalf("second path = %v", calls[1].Args["path"])
	}
}

func TestParseBracketRejectsMissingRequiredArgs(t *testing.T) {
	for _, text := range []string{
		`[read_file start_line=1]`,
		`[create_file path="x"]`,
		`[delete_file hard=true]`,
		`[bash]`,
		`[python]`,
		"[edit_file path=\"x\"]\nonly old\n[/edit_file]",
	} {
		if _, err := ParseBracket(text); err == nil {
			t.Errorf("ParseBracket(%q) should fail", text)
		}
	}
	if calls, err := ParseBracket(`[bash command="ls"]`); err != nil || len(calls) != 1 {
		t.Fatalf("inline bash: %+v, %v", calls, err)
	}
}

func TestParseNativeOpenAI(t *testing.T) {
	raw := json.RawMessage(`{"tool_calls":[
		{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"main.go\",\"start_line\":2}"}},
		{"id":"call_2","type":"function","function":{"name":"delete_file","arguments":{"path":"tmp/x","hard":true}}}
	]}`)
	calls, err := ParseNative(raw)
	if err != nil {
		t.Fatalf("ParseNative: %v", err)
	}
	if len(calls) != 2 || calls[0].ID != "call_1" || calls[0].Name != "read_file" {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].Args["start_line"] != float64(2) {
		t.Fatalf("arguments = %+v", calls[0].Args)
	}
	if calls[1].Args["hard"] != true {
		t.Fatalf("object arguments = %+v", calls[1].Args)
	}
}

func TestParseNativeAnthropicAndGemini(t *testing.T) {
	anthropic := json.RawMessage(`{"content":[
		{"type":"text","text":"hi"},
		{"type":"tool_use","id":"tu_1","name":"bash","input":{"command":"go test ./..."}}
	]}`)
	calls, err := ParseNative(anthropic)
	if err != nil || len(calls) != 1 || calls[0].Name != "bash" || calls[0].ID != "tu_1" {
		t.Fatalf("anthropic calls = %+v, %v", calls, err)
	}

	gemini := json.RawMessage(`{"candidates":[{"content":{"parts":[
		{"text":"hi"},
		{"functionCall":{"name":"python","args":{"code":"print(1)"}}}
	]}}]}`)
	calls, err = ParseNative(gemini)
	if err != nil || len(calls) != 1 || calls[0].Name != "python" || calls[0].Args["code"] != "print(1)" {
		t.Fatalf("gemini calls = %+v, %v", calls, err)
	}
}

func TestParseCombinesNativeAndBracket(t *testing.T) {
	native := json.RawMessage(`{"tool_calls":[{"id":"n1","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]}`)
	calls, err := Parse(`[bash command="ls"]`, native)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(calls) != 2 || calls[0].Name != "read_file" || calls[1].Name != "bash" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestParseNativeRejectsGarbage(t *testing.T) {
	if _, err := ParseNative(json.RawMessage(`{"foo":1}`)); err == nil {
		t.Error("expected error for unknown native shape")
	}
	if _, err := ParseNative(json.RawMessage(`not json`)); err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestParseArgsScalars(t *testing.T) {
	args, err := parseArgs(`path="a b" hard=true count=12 ratio=1.5 nothing=null word=abc`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"path": "a b", "hard": true, "count": int64(12), "ratio": 1.5,
		"nothing": nil, "word": "abc",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %+v, want %+v", args, want)
	}
	if _, err := parseArgs(`unterminated="abc`); err == nil || !strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("unterminated quote error = %v", err)
	}
}
