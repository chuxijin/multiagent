//go:build windows

package codex

import "fmt"

func unixSocketEndpoint(path string) *EndpointInfo {
	return &EndpointInfo{URL: "ws://localhost/", SocketPath: path}
}

func defaultCLIEndpoint() (*EndpointInfo, error) {
	return nil, fmt.Errorf("managed Codex CLI app-server is supported on Linux; use the Desktop WebSocket on Windows")
}
