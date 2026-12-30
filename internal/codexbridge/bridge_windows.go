//go:build windows

// Package codexbridge adapts Codex Desktop's CLI process interface to a private
// local WebSocket while keeping ordinary Codex CLI commands transparent.
package codexbridge

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const maxMessage = 100 << 20

// Run handles one invocation of mcg.exe made by Codex Desktop as its CLI.
func Run() error {
	cli, err := realCodexCLI()
	if err != nil {
		return err
	}
	if !isDefaultServer(os.Args[1:]) {
		return runTransparent(cli, os.Args[1:])
	}

	runtimeRoot := strings.TrimSpace(os.Getenv("MCODEX_CODEX_RUNTIME_DIR"))
	if runtimeRoot == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return fmt.Errorf("resolve user home for Codex runtime directory: %w", homeErr)
		}
		runtimeRoot = filepath.Join(home, ".multiagent", "codex", "run")
	}
	if !filepath.IsAbs(runtimeRoot) {
		return errors.New("MCODEX_CODEX_RUNTIME_DIR must be absolute")
	}
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return fmt.Errorf("create Codex runtime directory: %w", err)
	}
	if err := makePrivateDirectory(runtimeRoot); err != nil {
		return err
	}

	dir, err := os.MkdirTemp(runtimeRoot, "run-")
	if err != nil {
		return fmt.Errorf("create Codex run directory: %w", err)
	}
	defer os.RemoveAll(dir)
	if err := makePrivateDirectory(dir); err != nil {
		return err
	}
	socketPath := filepath.Join(dir, "rpc.sock")
	if len(socketPath) > 102 {
		return errors.New("Codex Windows socket path is too long; choose a shorter MCG data directory")
	}

	args := append([]string(nil), os.Args[1:]...)
	args = append(args, "--listen", "unix://"+socketPath)
	cmd := exec.Command(cli, args...)
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = bridgeEnvironment(cli)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Codex app-server: %w", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ws, err := connect(ctx, socketPath)
	if err != nil {
		return fmt.Errorf("connect to Codex app-server: %w", err)
	}
	defer ws.Close()

	done := make(chan error, 2)
	go func() { done <- bridgeInput(ws, os.Stdin) }()
	go func() { done <- bridgeOutput(ws, os.Stdout) }()
	err = <-done
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func realCodexCLI() (string, error) {
	self, _ := os.Executable()
	for _, candidate := range []string{
		os.Getenv("MCODEX_REAL_CODEX_CLI"),
		os.Getenv("CODEX_APP_RUNTIME_CLI_PATH"),
	} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && !samePath(candidate, self) {
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'; $pkg=Get-AppxPackage -Name OpenAI.Codex | Sort-Object Version -Descending | Select-Object -First 1; if(-not $pkg){throw 'Codex Desktop is not installed for this user'}; $exe=Join-Path $pkg.InstallLocation 'app\resources\codex.exe'; if(-not (Test-Path -LiteralPath $exe)){throw 'Codex CLI executable was not found'}; [Console]::Out.Write($exe)`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("find official Codex CLI: %w", err)
	}
	cli := strings.TrimSpace(string(out))
	if cli == "" || samePath(cli, self) {
		return "", errors.New("official Codex CLI path is invalid")
	}
	if _, err := os.Stat(cli); err != nil {
		return "", fmt.Errorf("official Codex CLI is unavailable: %w", err)
	}
	return cli, nil
}

func runTransparent(cli string, args []string) error {
	cmd := exec.Command(cli, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = bridgeEnvironment(cli)
	return cmd.Run()
}

func bridgeEnvironment(cli string) []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch strings.ToUpper(key) {
		case "CODEX_CLI_PATH", "CODEX_APP_SERVER_WS_URL", "CODEX_APP_RUNTIME_CLI_PATH", "MCODEX_CODEX_BRIDGE":
			continue
		}
		env = append(env, value)
	}
	env = append(env, "CODEX_APP_RUNTIME_CLI_PATH="+cli)
	env = append(env, "PATH="+filepath.Dir(cli)+";"+os.Getenv("PATH"))
	return env
}

func isDefaultServer(argv []string) bool {
	found := false
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "app-server" && !found:
			found = true
		case arg == "--mcp-launch-cwd" || arg == "--plugin-mcp-launch-cwd":
			i += 3
			if i >= len(argv) {
				return false
			}
		case arg == "-c" || arg == "--config" || arg == "--enable" || arg == "--disable" || arg == "--log-dir" || arg == "--forced-login-method":
			i++
			if i >= len(argv) {
				return false
			}
		case strings.HasPrefix(arg, "--config=") || strings.HasPrefix(arg, "--enable=") || strings.HasPrefix(arg, "--disable="):
		case arg == "--analytics-default-enabled" || arg == "--strict-config":
		default:
			return false
		}
	}
	return found
}

func bridgeInput(ws *websocket.Conn, in io.Reader) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), maxMessage+2)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(line) > maxMessage {
			return errors.New("oversize Codex JSONL frame")
		}
		if err := ws.WriteMessage(websocket.TextMessage, line); err != nil {
			return err
		}
	}
	return sc.Err()
}

func bridgeOutput(ws *websocket.Conn, out io.Writer) error {
	ws.SetReadLimit(maxMessage)
	for {
		kind, payload, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		if kind != websocket.TextMessage || bytes.ContainsAny(payload, "\r\n") {
			return errors.New("unexpected Codex WebSocket frame")
		}
		if _, err := out.Write(append(payload, '\n')); err != nil {
			return err
		}
	}
}

func connect(ctx context.Context, path string) (*websocket.Conn, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 2 * time.Second,
		NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}
	for {
		ws, _, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
		if err == nil {
			return ws, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	left, err1 := filepath.Abs(a)
	right, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}

// Windows ignores the Unix 0700 mode passed to MkdirAll. Codex validates the
// runtime directory ACL before accepting a Unix socket, so apply a protected
// DACL explicitly and grant only the current user.
func makePrivateDirectory(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sidCmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "[System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value")
	sidCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	sidOutput, err := sidCmd.Output()
	if err != nil {
		return fmt.Errorf("resolve current Windows user SID: %w", err)
	}
	sid := strings.TrimSpace(string(sidOutput))
	if !strings.HasPrefix(sid, "S-") {
		return errors.New("could not resolve current Windows user SID")
	}
	grant := "*" + sid + ":(OI)(CI)F"
	reset := exec.CommandContext(ctx, "icacls.exe", path, "/reset")
	reset.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if output, err := reset.CombinedOutput(); err != nil {
		return fmt.Errorf("reset Codex runtime directory ACL: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	cmd := exec.CommandContext(ctx, "icacls.exe", path, "/inheritance:r", "/grant:r", grant)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("protect Codex runtime directory: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	return nil
}
