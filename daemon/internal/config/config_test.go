package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validTOML = `
name = "coder"
display_name = "Coder Bot"
workspace = "/tmp/project"
trust_mode = "workspace"

[provider]
type = "openai_compat"
base_url = "http://127.0.0.1:11434/v1"
api_key_env = "OPENAI_API_KEY"
model = "qwen2.5-coder:14b"
temperature = 0.2
max_tokens = 4096
native_tools = true

[tools]
allowed_bash_prefixes = ["git status", "go test"]
python_venv = ""
command_timeout_sec = 60
hard_delete_allowed = false

[[triggers]]
kind = "cron"
channel = "ops"
schedule = "0 * * * *"
prompt = "Check repo health."
`

func TestParseValidConfig(t *testing.T) {
	c, err := Parse([]byte(validTOML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.Name != "coder" || c.TrustMode != "workspace" || c.Provider.Model != "qwen2.5-coder:14b" {
		t.Fatalf("config = %+v", c)
	}
	if len(c.Tools.AllowedBashPrefixes) != 2 || c.Tools.CommandTimeoutSec != 60 {
		t.Fatalf("tools = %+v", c.Tools)
	}
	if len(c.Triggers) != 1 || c.Triggers[0].Kind != "cron" || c.Triggers[0].Schedule != "0 * * * *" {
		t.Fatalf("triggers = %+v", c.Triggers)
	}
}

func TestParseRejectsInvalidValues(t *testing.T) {
	replacements := []struct {
		old, new string
		wantErr  string
	}{
		{`trust_mode = "workspace"`, `trust_mode = "yolo"`, "trust_mode"},
		{`type = "openai_compat"`, `type = "unknown"`, "provider.type"},
		{`model = "qwen2.5-coder:14b"`, `model = ""`, "provider.model"},
		{`temperature = 0.2`, `temperature = 3.0`, "temperature"},
		{`kind = "cron"`, `kind = "magic"`, "invalid kind"},
	}
	for _, tc := range replacements {
		t.Run(tc.wantErr, func(t *testing.T) {
			data := strings.Replace(validTOML, tc.old, tc.new, 1)
			if _, err := Parse([]byte(data)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadBotReadsSystemPrompt(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "bots", "coder")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bot.toml"), []byte(validTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.md"), []byte("You are a coder."), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadBot(home, "coder")
	if err != nil {
		t.Fatalf("LoadBot: %v", err)
	}
	if c.SystemPrompt != "You are a coder." || c.ConfigPath != filepath.Join(dir, "bot.toml") {
		t.Fatalf("config = %+v", c)
	}
	bots, err := LoadBots(home)
	if err != nil || len(bots) != 1 || bots[0].Name != "coder" {
		t.Fatalf("LoadBots = %+v, %v", bots, err)
	}
}

func TestLoadBotMissingFile(t *testing.T) {
	if _, err := LoadBot(t.TempDir(), "nope"); err == nil {
		t.Fatal("expected error for missing bot.toml")
	}
}
