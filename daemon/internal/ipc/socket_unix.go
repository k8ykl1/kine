//go:build unix

package ipc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// listenSocket opens the UDS at <home>/harnessd.sock with mode 0600. A stale
// socket (no listener behind it) is removed; a live daemon causes an error.
func listenSocket(home string) (net.Listener, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("ipc: mkdir home: %w", err)
	}
	path := filepath.Join(home, "harnessd.sock")
	if _, err := os.Lstat(path); err == nil {
		conn, dialErr := net.DialTimeout("unix", path, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("ipc: another harnessd is already listening on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("ipc: remove stale socket: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("ipc: stat socket: %w", err)
	}

	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("ipc: listen unix: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("ipc: chmod socket: %w", err)
	}
	return ln, nil
}
