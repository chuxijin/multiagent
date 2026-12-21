package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// EndpointInfo describes a discovered local Codex app-server WebSocket endpoint.
type EndpointInfo struct {
	URL        string
	SocketPath string
	ManagedCLI bool
	PID        int
	Port       int
}

var listenWSRegex = regexp.MustCompile(`--listen(?:=|\s+)(wss?://[^\s"']+)`)

// DiscoverEndpoint locates a running local Codex app-server WebSocket endpoint.
// Priority:
//  1. Explicit MCODEX_DESKTOP_APP_SERVER_URL override
//  2. CODEX_APP_SERVER_WS_URL shared by Codex Desktop and MCG
//  3. A Codex Desktop-owned `app-server --listen ws://...` process
func DiscoverEndpoint(ctx context.Context) (*EndpointInfo, error) {
	for _, name := range []string{"MCODEX_DESKTOP_APP_SERVER_URL", "CODEX_APP_SERVER_WS_URL"} {
		envURL := strings.TrimSpace(os.Getenv(name))
		if envURL == "" {
			continue
		}
		port := extractPort(envURL)
		return &EndpointInfo{URL: envURL, Port: port}, nil
	}
	if socketPath := strings.TrimSpace(os.Getenv("MCODEX_CODEX_APP_SERVER_SOCKET")); socketPath != "" {
		ep := unixSocketEndpoint(socketPath)
		ep.ManagedCLI = strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH")) != ""
		return ep, nil
	}
	if cliPath := strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH")); cliPath != "" {
		return defaultCLIEndpoint()
	}

	if runtime.GOOS == "windows" {
		if ep, err := discoverWindows(ctx); err == nil && ep != nil {
			return ep, nil
		}
	} else {
		if ep, err := discoverPOSIX(ctx); err == nil && ep != nil {
			return ep, nil
		}
	}

	return nil, fmt.Errorf("no running codex app-server found")
}

func extractPort(rawURL string) int {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			return n
		}
	}
	return 0
}

type winProcRow struct {
	ProcessID      int    `json:"ProcessId"`
	Name           string `json:"Name"`
	ExecutablePath string `json:"ExecutablePath"`
	CommandLine    string `json:"CommandLine"`
}

func discoverWindows(ctx context.Context) (*EndpointInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	ps := `$ProgressPreference='SilentlyContinue'; [Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Get-CimInstance Win32_Process -Filter "Name LIKE '%codex%'" | Select-Object ProcessId,Name,ExecutablePath,CommandLine | ConvertTo-Json -Compress`
	cmd := exec.CommandContext(cmdCtx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "null" {
		return nil, fmt.Errorf("no codex process")
	}

	var rows []winProcRow
	if strings.HasPrefix(trimmed, "[") {
		_ = json.Unmarshal([]byte(trimmed), &rows)
	} else if strings.HasPrefix(trimmed, "{") {
		var one winProcRow
		if err := json.Unmarshal([]byte(trimmed), &one); err == nil {
			rows = append(rows, one)
		}
	}

	for _, r := range rows {
		if !strings.Contains(r.CommandLine, "app-server") || !isCodexDesktopPath(r.ExecutablePath) {
			continue
		}
		m := listenWSRegex.FindStringSubmatch(r.CommandLine)
		if len(m) > 1 {
			wsURL := strings.TrimSpace(m[1])
			return &EndpointInfo{
				URL:  wsURL,
				PID:  r.ProcessID,
				Port: extractPort(wsURL),
			}, nil
		}
	}
	return nil, fmt.Errorf("no codex app-server with --listen ws:// found")
}

func isCodexDesktopPath(path string) bool {
	path = strings.ToLower(strings.ReplaceAll(path, "/", `\`))
	return strings.Contains(path, `\windowsapps\openai.codex_`) && strings.Contains(path, `\app\resources\codex.exe`)
}

func discoverPOSIX(ctx context.Context) (*EndpointInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "ps", "-ax", "-o", "pid=,args=")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "Codex.app/Contents/Resources/codex") || !strings.Contains(line, "app-server") {
			continue
		}
		m := listenWSRegex.FindStringSubmatch(line)
		if len(m) > 1 {
			fields := strings.Fields(line)
			pid := 0
			if len(fields) > 0 {
				pid, _ = strconv.Atoi(fields[0])
			}
			wsURL := strings.TrimSpace(m[1])
			return &EndpointInfo{
				URL:  wsURL,
				PID:  pid,
				Port: extractPort(wsURL),
			}, nil
		}
	}
	return nil, fmt.Errorf("no codex app-server with --listen ws:// found")
}
