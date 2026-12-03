package tools

import (
	"context"
	"fmt"
	"sync"
	"time"

	"kine/internal/backend"
)

// ToolOptions configures the static tool registry. A registry is cheap and is
// normally created per bot so that python uses the bot's venv and delete_file
// honours the bot's hard_delete_allowed flag.
type ToolOptions struct {
	Backend           backend.ExecutionBackend
	HomeDir           string
	BotID             string
	VenvPath          string
	HardDeleteAllowed bool
	DefaultTimeout    time.Duration
}

// StaticRegistry implements ToolRegistry with the 6 V1 primitives only.
type StaticRegistry struct {
	tools    map[string]Tool
	mu       sync.RWMutex
	backend  backend.ExecutionBackend
	ownsBack bool
}

// NewStaticRegistry creates a registry with the 6 core primitives using a new
// host backend and default options.
func NewStaticRegistry() *StaticRegistry {
	return NewStaticRegistryWithOptions(ToolOptions{})
}

// NewStaticRegistryWithOptions creates a registry with the 6 core primitives.
func NewStaticRegistryWithOptions(opts ToolOptions) *StaticRegistry {
	if opts.DefaultTimeout <= 0 {
		opts.DefaultTimeout = 60 * time.Second
	}
	ownsBack := false
	if opts.Backend == nil {
		opts.Backend = backend.NewHostBackend(opts.HomeDir)
		ownsBack = true
	}
	r := &StaticRegistry{
		tools:    make(map[string]Tool),
		backend:  opts.Backend,
		ownsBack: ownsBack,
	}
	r.Register(readFileTool{})
	r.Register(editFileTool{})
	r.Register(createFileTool{})
	r.Register(deleteFileTool{hardDeleteAllowed: opts.HardDeleteAllowed, homeDir: opts.HomeDir})
	r.Register(bashTool{backend: opts.Backend, defaultTimeout: opts.DefaultTimeout, botID: opts.BotID, venvPath: opts.VenvPath})
	r.Register(pythonTool{backend: opts.Backend, defaultTimeout: opts.DefaultTimeout, botID: opts.BotID, venvPath: opts.VenvPath})
	return r
}

// Backend returns the backend used for bash/python execution.
func (r *StaticRegistry) Backend() backend.ExecutionBackend { return r.backend }

// Close releases a backend created by the registry itself. A caller-provided
// backend is not closed.
func (r *StaticRegistry) Close() error {
	if r.ownsBack && r.backend != nil {
		return r.backend.Close()
	}
	return nil
}

// Register implements ToolRegistry.Register.
func (r *StaticRegistry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[t.Spec().Name] = t
	return nil
}

// Get implements ToolRegistry.Get.
func (r *StaticRegistry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// List implements ToolRegistry.List.
func (r *StaticRegistry) List() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t.Spec())
	}
	return out
}

// Execute implements ToolRegistry.Execute.
func (r *StaticRegistry) Execute(ctx context.Context, call ToolCall, workDir string, sink EventSink) (*ToolResult, error) {
	r.mu.RLock()
	t, ok := r.tools[call.Name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("tool: %q not registered", call.Name)
	}
	return t.Run(ctx, call, workDir, sink)
}
