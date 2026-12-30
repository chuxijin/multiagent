//go:build !windows

package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func unixSocketEndpoint(path string) *EndpointInfo {
	return &EndpointInfo{URL: "ws://localhost/", SocketPath: filepath.Clean(path)}
}

func defaultCLIEndpoint() (*EndpointInfo, error) {
	socketPath := strings.TrimSpace(os.Getenv("MCODEX_CODEX_APP_SERVER_SOCKET"))
	if socketPath == "" {
		cacheDir, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user cache directory for Codex socket: %w", err)
		}
		socketPath = filepath.Join(cacheDir, "mcg", "codex-app-server.sock")
	}
	if !filepath.IsAbs(socketPath) {
		return nil, fmt.Errorf("Codex app-server socket path must be absolute: %q", socketPath)
	}
	ep := unixSocketEndpoint(socketPath)
	ep.Source = "mcg-managed-cli"
	ep.ManagedCLI = true
	return ep, nil
}
