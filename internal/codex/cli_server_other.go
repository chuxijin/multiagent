//go:build !linux && !windows

package codex

import "fmt"

func (c *Client) ensureCLIAppServer(*EndpointInfo) error {
	return fmt.Errorf("managed Codex CLI app-server is supported on Linux only")
}

func (c *Client) stopCLIAppServer() {}
