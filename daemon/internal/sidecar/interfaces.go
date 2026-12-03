package sidecar

import "context"

// SidecarState reports the lifecycle status of a supervised sidecar process.
type SidecarState string

const (
	StateStopped  SidecarState = "stopped"
	StateStarting SidecarState = "starting"
	StateRunning  SidecarState = "running"
	StateFailed   SidecarState = "failed"
)

// SidecarSpec describes a local C++/Rust sidecar binary managed over IPC.
type SidecarSpec struct {
	ID         string
	BinaryPath string
	Args       []string
	SocketPath string
	Env        map[string]string
}

// SidecarInfo summarizes a registered or running sidecar.
type SidecarInfo struct {
	ID         string
	State      SidecarState
	SocketPath string
	PID        int
	LastError  string
}

// SidecarHandle represents an active sidecar instance.
type SidecarHandle interface {
	Info() SidecarInfo
	Wait() error
	Stop(ctx context.Context) error
}

// SidecarSupervisor defines the V2 seam for managing local native sidecar binaries.
// V1 provides NoopSupervisor; V2 supervises memory/search/sandbox daemons over UDS/Named Pipe.
type SidecarSupervisor interface {
	Start(ctx context.Context, spec SidecarSpec) (SidecarHandle, error)
	Stop(ctx context.Context, id string) error
	Status(id string) SidecarState
	List() []SidecarInfo
	Close() error
}

// NoopSupervisor is the V1 placeholder implementation of SidecarSupervisor.
type NoopSupervisor struct{}

func NewNoopSupervisor() *NoopSupervisor { return &NoopSupervisor{} }

func (n *NoopSupervisor) Start(_ context.Context, _ SidecarSpec) (SidecarHandle, error) {
	return nil, nil
}

func (n *NoopSupervisor) Stop(_ context.Context, _ string) error { return nil }
func (n *NoopSupervisor) Status(_ string) SidecarState           { return StateStopped }
func (n *NoopSupervisor) List() []SidecarInfo                    { return nil }
func (n *NoopSupervisor) Close() error                           { return nil }
