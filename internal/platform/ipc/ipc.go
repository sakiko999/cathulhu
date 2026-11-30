package ipc

import (
	"context"
	"net"
)

// DefaultAddress returns the platform-native local IPC endpoint for a profile.
func DefaultAddress(profile string) string {
	if profile == "" {
		profile = "default"
	}
	return defaultAddress(profile)
}

// Listen opens the platform-native local IPC listener.
func Listen(addr string) (net.Listener, error) {
	return listen(addr)
}

// Dial connects to the platform-native local IPC endpoint.
func Dial(ctx context.Context, addr string) (net.Conn, error) {
	return dial(ctx, addr)
}
