//go:build windows

package player

import (
	"context"
	"net"
	"path/filepath"
	"time"

	"github.com/Microsoft/go-winio"
)

func mpvIPCPath(tmpDir string) string {
	return `\\.\pipe\resonac-mpv-` + filepath.Base(tmpDir)
}

func dialMPVIPC(path string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return winio.DialPipeContext(ctx, path)
}
