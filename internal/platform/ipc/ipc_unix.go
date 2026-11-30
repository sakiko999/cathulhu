//go:build !windows

package ipc

import (
	"context"
	"net"
	"os"
	"path/filepath"
)

func defaultAddress(profile string) string {
	return filepath.Join(os.TempDir(), "cathulhu-"+profile+".sock")
}

func listen(addr string) (net.Listener, error) {
	_ = os.Remove(addr)
	return net.Listen("unix", addr)
}

func dial(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", addr)
}
