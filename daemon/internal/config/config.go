// Package config loads and validates ~/.harness/bots/<name>/bot.toml files
// together with their sibling system.md prompt.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// ProviderConfig mirrors the [provider] table of bot.toml.
type ProviderConfig struct {
	Type        string  `toml:"type" json:"type"`
	BaseURL     string  `toml:"base_url" json:"base_url"`
	APIKeyEnv   string  `toml:"api_key_env" json:"api_key_env,omitempty"`
	Model       string  `toml:"model" json:"model"`
	Temperature float64 `toml:"temperature" json:"temperature"`
	MaxTokens   int     `toml:"max_tokens" json:"max_tokens"`
	NativeTools bool    `toml:"native_tools" json:"native_tools"`
}

// ToolsConfig mirrors the [tools] table of bot.toml.
type ToolsConfig struct {
	AllowedBashPrefixes []string `toml:"allowed_bash_prefixes" json:"allowed_bash_prefixes"`
	PythonVenv          string   `toml:"python_venv" json:"python_venv"`
	CommandTimeoutSec   int      `toml:"command_timeout_sec" json:"command_timeout_sec"`
	HardDeleteAllowed   bool     `toml:"hard_delete_allowed" json:"hard_delete_allowed"`
}

// TriggerConfig mirrors a [[triggers]] block of bot.toml.
type TriggerConfig struct {
	Kind     string `toml:"kind" json:"kind"`
	Channel  string `toml:"channel" json:"channel"`
	Schedule string `toml:"schedule" json:"schedule,omitempty"`
	Prompt   string `toml:"prompt" json:"prompt"`
	Spec     string `toml:"spec" json:"spec,omitempty"`
}

// BotConfig is a fully parsed and validated bot.toml plus system.md.
type BotConfig struct {
	Name          string          `toml:"name" json:"name"`
	DisplayName   string          `toml:"display_name" json:"display_name,omitempty"`
	Workspace     string          `toml:"workspace" json:"workspace"`
	TrustMode     string          `toml:"trust_mode" json:"trust_mode"`
	Provider      ProviderConfig  `toml:"provider" json:"provider"`
	Tools         ToolsConfig     `toml:"tools" json:"tools"`
	Triggers      []TriggerConfig `toml:"triggers" json:"triggers"`
	SystemPrompt  string          `toml:"-" json:"system_prompt"`
	ConfigPath    string          `toml:"-" json:"config_path"`
	WorkspaceRoot string          `toml:"-" json:"workspace_root"`
}

// Parse validates raw bot.toml bytes. It does not touch the filesystem.
func Parse(data []byte) (*BotConfig, error) {
	var c BotConfig
	if _, err := toml.Decode(string(data), &c); err != nil {
		return nil, fmt.Errorf("config: decode toml: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate enforces the V1 schema constraints from .agents/SPEC.md section 4.
func (c *BotConfig) Validate() error {
	if c == nil {
		return errors.New("config: nil bot config")
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return errors.New("config: name is required")
	}
	if strings.ContainsAny(c.Name, `/\`) || c.Name == "." || c.Name == ".." {
		return fmt.Errorf("config: invalid bot name %q", c.Name)
	}
	if c.Workspace == "" {
		return errors.New("config: workspace is required")
	}
	switch c.TrustMode {
	case "ask", "workspace", "autonomous":
	default:
		return fmt.Errorf("config: invalid trust_mode %q (want ask|workspace|autonomous)", c.TrustMode)
	}
	switch c.Provider.Type {
	case "openai_compat", "anthropic", "gemini":
	default:
		return fmt.Errorf("config: invalid provider.type %q", c.Provider.Type)
	}
	if c.Provider.Model == "" {
		return errors.New("config: provider.model is required")
	}
	if c.Provider.Temperature < 0 || c.Provider.Temperature > 2 {
		return fmt.Errorf("config: temperature %f out of range [0,2]", c.Provider.Temperature)
	}
	if c.Provider.MaxTokens < 0 {
		return errors.New("config: provider.max_tokens must be >= 0")
	}
	if c.Tools.CommandTimeoutSec < 0 {
		return errors.New("config: tools.command_timeout_sec must be >= 0")
	}
	for _, p := range c.Tools.AllowedBashPrefixes {
		if strings.TrimSpace(p) == "" {
			return errors.New("config: empty allowed_bash_prefixes entry")
		}
	}
	for i := range c.Triggers {
		tr := &c.Triggers[i]
		switch tr.Kind {
		case "cron", "fsnotify", "webhook":
		default:
			return fmt.Errorf("config: trigger %d has invalid kind %q", i, tr.Kind)
		}
		if tr.Channel == "" {
			return fmt.Errorf("config: trigger %d has no channel", i)
		}
		if tr.Kind == "cron" && tr.Schedule == "" {
			return fmt.Errorf("config: cron trigger %d has no schedule", i)
		}
	}
	if c.WorkspaceRoot == "" {
		c.WorkspaceRoot = c.Workspace
	}
	return nil
}

// LoadBot reads <home>/bots/<name>/bot.toml and system.md.
func LoadBot(home, name string) (*BotConfig, error) {
	if name == "" {
		return nil, errors.New("config: empty bot name")
	}
	dir := filepath.Join(home, "bots", name)
	path := filepath.Join(dir, "bot.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if c.Name != name {
		return nil, fmt.Errorf("config: %s declares name %q, expected %q", path, c.Name, name)
	}
	systemPath := filepath.Join(dir, "system.md")
	prompt, err := os.ReadFile(systemPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("config: read %s: %w", systemPath, err)
	}
	c.SystemPrompt = string(prompt)
	c.ConfigPath = path
	c.WorkspaceRoot = c.Workspace
	return c, nil
}

// LoadBots scans <home>/bots and loads every bot with a bot.toml.
func LoadBots(home string) ([]*BotConfig, error) {
	entries, err := os.ReadDir(filepath.Join(home, "bots"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: scan bots: %w", err)
	}
	out := make([]*BotConfig, 0)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(home, "bots", e.Name(), "bot.toml")); err != nil {
			continue
		}
		c, err := LoadBot(home, e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
