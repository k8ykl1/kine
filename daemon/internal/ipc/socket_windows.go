//go:build windows

package ipc

import (
	"fmt"
	"net"
	"os"

	"github.com/Microsoft/go-winio"
)

const windowsPipeName = `\\.\pipe\harnessd`

// listenSocket opens the named pipe \\.\pipe\harnessd. The default ACL only
// grants the creating user, administrators and SYSTEM access, which is the
// Windows equivalent of the 0600 UDS mode used on Unix.
func listenSocket(home string) (net.Listener, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("ipc: mkdir home: %w", err)
	}
	ln, err := winio.ListenPipe(windowsPipeName, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;IU)",
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	})
	if err != nil {
		return nil, fmt.Errorf("ipc: listen named pipe: %w", err)
	}
	return ln, nil
}
