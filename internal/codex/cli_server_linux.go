//go:build linux

package codex

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func (c *Client) ensureCLIAppServer(ep *EndpointInfo) error {
	cliPath := strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH"))
	if cliPath == "" {
		return fmt.Errorf("MCODEX_CODEX_CLI_PATH is empty")
	}
	if !filepath.IsAbs(cliPath) {
		resolved, err := exec.LookPath(cliPath)
		if err != nil {
			return fmt.Errorf("locate Codex CLI %q: %w", cliPath, err)
		}
		cliPath = resolved
	}

	c.mu.Lock()
	if c.cliProcess != nil {
		select {
		case <-c.cliProcessDone:
			c.cliProcess, c.cliProcessDone = nil, nil
		default:
			c.mu.Unlock()
			return nil
		}
	}
	c.mu.Unlock()

	// Reuse a healthy server left by an earlier MCG process. Never remove a
	// live socket or take ownership of a server that MCG did not start.
	probeCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	probe, err := (&net.Dialer{}).DialContext(probeCtx, "unix", ep.SocketPath)
	cancel()
	if err == nil {
		_ = probe.Close()
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(ep.SocketPath), 0700); err != nil {
		return fmt.Errorf("create Codex socket directory: %w", err)
	}
	if info, statErr := os.Lstat(ep.SocketPath); statErr == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to replace non-socket at %s", ep.SocketPath)
		}
		if err := os.Remove(ep.SocketPath); err != nil {
			return fmt.Errorf("remove stale Codex socket: %w", err)
		}
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("inspect Codex socket path: %w", statErr)
	}

	cmd := exec.Command(cliPath, "app-server", "--listen", "unix://"+ep.SocketPath)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(cliPath)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("execute %s: %w", cliPath, err)
	}
	done := make(chan struct{})
	c.mu.Lock()
	if c.cliProcess != nil {
		c.mu.Unlock()
		_ = cmd.Process.Kill()
		go func() { _ = cmd.Wait() }()
		return nil
	}
	c.cliProcess, c.cliProcessDone = cmd, done
	c.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		probeCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		probe, err := (&net.Dialer{}).DialContext(probeCtx, "unix", ep.SocketPath)
		cancel()
		if err == nil {
			_ = probe.Close()
			return nil
		}
		select {
		case <-done:
			return fmt.Errorf("Codex app-server exited before opening its socket")
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for Codex app-server socket %s", ep.SocketPath)
		case <-ticker.C:
		}
	}
}

func (c *Client) stopCLIAppServer() {
	c.mu.Lock()
	cmd, done := c.cliProcess, c.cliProcessDone
	c.cliProcess, c.cliProcessDone = nil, nil
	c.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
