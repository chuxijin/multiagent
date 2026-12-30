//go:build windows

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
	cliPath := strings.TrimSpace(ep.CLIPath)
	if cliPath == "" {
		var err error
		cliPath, err = resolveWindowsCodexCLI()
		if err != nil {
			return err
		}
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

	cmd := exec.Command(cliPath, "app-server", "--listen", ep.URL)
	cmd.Stdout, cmd.Stderr = nil, nil
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = filteredCodexCLIEnvironment()
	cmd.Env = append(cmd.Env, "PATH="+filepath.Dir(cliPath)+string(filepath.ListSeparator)+getPath())
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Codex CLI app-server: %w", err)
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

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		conn, err := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(ctx, "tcp", strings.TrimPrefix(strings.TrimPrefix(ep.URL, "ws://"), "wss://"))
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-done:
			return fmt.Errorf("Codex CLI app-server exited before opening %s", ep.URL)
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for Codex CLI app-server at %s", ep.URL)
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

func filteredCodexCLIEnvironment() []string {
	env := make([]string, 0, len(os.Environ()))
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch strings.ToUpper(key) {
		case "PATH", "CODEX_CLI_PATH", "CODEX_APP_SERVER_WS_URL", "CODEX_APP_RUNTIME_CLI_PATH", "MCODEX_CODEX_BRIDGE":
			continue
		}
		env = append(env, value)
	}
	return env
}

func getPath() string { return os.Getenv("PATH") }
