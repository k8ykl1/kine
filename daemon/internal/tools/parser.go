package tools

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

var knownToolNames = map[string]bool{
	"read_file":   true,
	"edit_file":   true,
	"create_file": true,
	"delete_file": true,
	"bash":        true,
	"python":      true,
}

func newCallID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "call_" + strconv.FormatInt(int64(len(b)), 36)
	}
	return "call_" + hex.EncodeToString(b[:])
}

// Parse parses both native provider JSON tool calls and bracket-syntax tool
// calls from a single provider response. Native calls are returned first.
func Parse(text string, native json.RawMessage) ([]ToolCall, error) {
	out := make([]ToolCall, 0)
	if len(native) > 0 && string(native) != "null" {
		calls, err := ParseNative(native)
		if err != nil {
			return nil, err
		}
		out = append(out, calls...)
	}
	calls, err := ParseBracket(text)
	if err != nil {
		return nil, err
	}
	out = append(out, calls...)
	return out, nil
}

// ParseNative recognizes OpenAI tool_calls, Anthropic tool_use content blocks,
// and Gemini functionCall parts.
func ParseNative(raw json.RawMessage) ([]ToolCall, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("tools: native json: %w", err)
	}
	if v, ok := root["tool_calls"]; ok {
		return parseOpenAI(v)
	}
	if v, ok := root["content"]; ok {
		return parseAnthropic(v)
	}
	if v, ok := root["candidates"]; ok {
		return parseGemini(v)
	}
	return nil, fmt.Errorf("tools: native json has no recognizable tool call structure")
}

type openAICall struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	Function json.RawMessage `json:"function"`
}

type openAIFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseOpenAI(raw json.RawMessage) ([]ToolCall, error) {
	var calls []openAICall
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil, fmt.Errorf("tools: openai tool_calls: %w", err)
	}
	out := make([]ToolCall, 0, len(calls))
	for i, c := range calls {
		var fn openAIFunction
		if err := json.Unmarshal(c.Function, &fn); err != nil {
			return nil, fmt.Errorf("tools: openai function %d: %w", i, err)
		}
		args, err := decodeArguments(fn.Arguments)
		if err != nil {
			return nil, fmt.Errorf("tools: openai args %d: %w", i, err)
		}
		id := c.ID
		if id == "" {
			id = newCallID()
		}
		out = append(out, ToolCall{ID: id, Name: fn.Name, Args: args})
	}
	return out, nil
}

type anthropicBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func parseAnthropic(raw json.RawMessage) ([]ToolCall, error) {
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, fmt.Errorf("tools: anthropic content: %w", err)
	}
	out := make([]ToolCall, 0)
	for i, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		args, err := decodeArguments(b.Input)
		if err != nil {
			return nil, fmt.Errorf("tools: anthropic input %d: %w", i, err)
		}
		id := b.ID
		if id == "" {
			id = newCallID()
		}
		out = append(out, ToolCall{ID: id, Name: b.Name, Args: args})
	}
	return out, nil
}

type geminiPart struct {
	FunctionCall *struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
}

type geminiCandidate struct {
	Content struct {
		Parts []geminiPart `json:"parts"`
	} `json:"content"`
}

func parseGemini(raw json.RawMessage) ([]ToolCall, error) {
	var candidates []geminiCandidate
	if err := json.Unmarshal(raw, &candidates); err != nil {
		return nil, fmt.Errorf("tools: gemini candidates: %w", err)
	}
	out := make([]ToolCall, 0)
	for ci, cand := range candidates {
		for pi, part := range cand.Content.Parts {
			if part.FunctionCall == nil {
				continue
			}
			args, err := decodeArguments(part.FunctionCall.Args)
			if err != nil {
				return nil, fmt.Errorf("tools: gemini args %d/%d: %w", ci, pi, err)
			}
			out = append(out, ToolCall{
				ID: newCallID(), Name: part.FunctionCall.Name, Args: args,
			})
		}
	}
	return out, nil
}

// decodeArguments accepts either a JSON object or a JSON-encoded string
// containing one (OpenAI sends arguments as strings).
func decodeArguments(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		if strings.TrimSpace(s) == "" {
			return map[string]any{}, nil
		}
		raw = json.RawMessage(s)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	return args, nil
}

// ParseBracket extracts bracket-syntax tool calls from a provider text reply.
// Unrecognized bracket tokens (e.g. "[note]") are ignored as ordinary prose.
func ParseBracket(text string) ([]ToolCall, error) {
	lines := strings.Split(text, "\n")
	out := make([]ToolCall, 0)
	for i := 0; i < len(lines); i++ {
		header := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(header, "[") || strings.HasPrefix(header, "[/") || !strings.HasSuffix(header, "]") {
			continue
		}
		inner := header[1 : len(header)-1]
		name, rest := splitName(inner)
		if !knownToolNames[name] {
			continue
		}
		args, err := parseArgs(rest)
		if err != nil {
			return nil, fmt.Errorf("tools: %s args on line %d: %w", name, i+1, err)
		}

		if closesWith(name, lines, i+1) && blockTool(name) {
			j := findClose(name, lines, i+1)
			body := strings.Join(lines[i+1:j], "\n")
			if err := applyBlock(name, args, body); err != nil {
				return nil, fmt.Errorf("tools: %s block: %w", name, err)
			}
			if err := validateRequired(name, args); err != nil {
				return nil, fmt.Errorf("tools: %s block: %w", name, err)
			}
			out = append(out, ToolCall{ID: newCallID(), Name: name, Args: args, RawBracket: header})
			i = j
			continue
		}

		if err := validateRequired(name, args); err != nil {
			return nil, fmt.Errorf("tools: %s on line %d: %w", name, i+1, err)
		}
		out = append(out, ToolCall{ID: newCallID(), Name: name, Args: args, RawBracket: header})
	}
	return out, nil
}

func splitName(s string) (string, string) {
	s = strings.TrimSpace(s)
	for i, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

func blockTool(name string) bool {
	switch name {
	case "create_file", "edit_file", "bash", "python":
		return true
	}
	return false
}

func closesWith(name string, lines []string, from int) bool {
	return findClose(name, lines, from) < len(lines)
}

func findClose(name string, lines []string, from int) int {
	want := "[/" + name + "]"
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == want {
			return i
		}
	}
	return len(lines)
}

func applyBlock(name string, args map[string]any, body string) error {
	switch name {
	case "create_file":
		args["content"] = body
	case "bash":
		args["command"] = body
	case "python":
		args["code"] = body
	case "edit_file":
		oldText, newText, err := splitEditBlock(body)
		if err != nil {
			return err
		}
		args["old_text"] = oldText
		args["new_text"] = newText
	}
	return nil
}

func splitEditBlock(body string) (string, string, error) {
	lines := strings.Split(body, "\n")
	sep := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "===" {
			sep = i
			break
		}
	}
	if sep < 0 {
		return "", "", fmt.Errorf("missing === separator")
	}
	oldLines := lines[:sep]
	newLines := lines[sep+1:]
	if len(oldLines) > 0 && strings.TrimSpace(oldLines[0]) == "<<<" {
		oldLines = oldLines[1:]
	}
	if len(newLines) > 0 && strings.TrimSpace(newLines[len(newLines)-1]) == ">>>" {
		newLines = newLines[:len(newLines)-1]
	}
	return strings.Join(oldLines, "\n"), strings.Join(newLines, "\n"), nil
}

func validateRequired(name string, args map[string]any) error {
	var required []string
	switch name {
	case "read_file":
		required = []string{"path"}
	case "edit_file":
		required = []string{"path", "old_text", "new_text"}
	case "create_file":
		required = []string{"path", "content"}
	case "delete_file":
		required = []string{"path"}
	case "bash":
		required = []string{"command"}
	case "python":
		required = []string{"code"}
	default:
		return fmt.Errorf("unknown tool %q", name)
	}
	for _, key := range required {
		v, ok := args[key]
		if !ok {
			return fmt.Errorf("missing required arg %q", key)
		}
		if _, isString := v.(string); !isString {
			return fmt.Errorf("arg %q must be a string", key)
		}
	}
	return nil
}

// parseArgs parses `key=value` and `key="quoted value"` pairs.
func parseArgs(s string) (map[string]any, error) {
	out := map[string]any{}
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		key := s[start:i]
		if key == "" {
			return nil, fmt.Errorf("empty key at offset %d", start)
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			return nil, fmt.Errorf("key %q has no =", key)
		}
		i++ // consume '='
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, fmt.Errorf("key %q has no value", key)
		}
		var value any
		if s[i] == '"' {
			var str string
			var err error
			str, i, err = parseQuoted(s, i)
			if err != nil {
				return nil, fmt.Errorf("key %q: %w", key, err)
			}
			value = str
		} else {
			start = i
			for i < len(s) && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			value = scalar(s[start:i])
		}
		out[key] = value
	}
	return out, nil
}

func parseQuoted(s string, i int) (string, int, error) {
	// s[i] == '"'
	i++
	var b strings.Builder
	for i < len(s) {
		c := s[i]
		if c == '"' {
			return b.String(), i + 1, nil
		}
		if c == '\\' {
			i++
			if i >= len(s) {
				break
			}
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			default:
				b.WriteByte(s[i])
			}
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return "", i, fmt.Errorf("unterminated quoted value")
}

func scalar(token string) any {
	switch token {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if n, err := strconv.ParseInt(token, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(token, 64); err == nil {
		return f
	}
	return token
}
