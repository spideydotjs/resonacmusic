//go:build !windows

package player

import (
	"net"
	"path/filepath"
	"time"
)

func mpvIPCPath(tmpDir string) string {
	return filepath.Join(tmpDir, "ipc.sock")
}

func dialMPVIPC(path string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", path, timeout)
}
