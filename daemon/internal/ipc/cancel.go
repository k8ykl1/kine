package ipc

import (
	"context"
	"sync"
)

// CancelRegistry maps tool call IDs to their context cancel functions so
// tool.cancel can kill a running process group from any client goroutine.
type CancelRegistry struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

// NewCancelRegistry creates an empty registry.
func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{cancels: make(map[string]context.CancelFunc)}
}

// Register stores a cancel function for callID.
func (r *CancelRegistry) Register(callID string, cancel context.CancelFunc) {
	if callID == "" || cancel == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		r.cancels = make(map[string]context.CancelFunc)
	}
	r.cancels[callID] = cancel
}

// Cancel invokes and removes the cancel function; it is safe to call twice.
func (r *CancelRegistry) Cancel(callID string) bool {
	r.mu.Lock()
	cancel, ok := r.cancels[callID]
	if ok {
		delete(r.cancels, callID)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// Unregister removes a cancel function without invoking it.
func (r *CancelRegistry) Unregister(callID string) {
	r.mu.Lock()
	delete(r.cancels, callID)
	r.mu.Unlock()
}

// Len returns the number of registered calls (for tests).
func (r *CancelRegistry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cancels)
}
