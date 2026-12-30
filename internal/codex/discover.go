package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// EndpointInfo describes a discovered local Codex app-server WebSocket endpoint.
type EndpointInfo struct {
	URL        string
	SocketPath string
	CLIPath    string
	Source     string
	Home       string
	ManagedCLI bool
	PID        int
	Port       int
}

var listenWSRegex = regexp.MustCompile(`--listen(?:=|\s+)(wss?://[^\s"']+)`)

// DiscoverEndpoint locates a running local Codex app-server WebSocket endpoint.
// Priority:
//  1. Explicit MCODEX_DESKTOP_APP_SERVER_URL override
//  2. CODEX_APP_SERVER_WS_URL shared by Codex Desktop and MCG
//  3. The active codex-bridge AF_UNIX socket
//  4. A Codex Desktop-owned `app-server --listen ws://...` process
func DiscoverEndpoint(ctx context.Context) (*EndpointInfo, error) {
	if socketPath := strings.TrimSpace(os.Getenv("MCODEX_CODEX_APP_SERVER_SOCKET")); socketPath != "" {
		ep := unixSocketEndpoint(socketPath)
		ep.Source = "configured-socket"
		ep.ManagedCLI = runtime.GOOS != "windows"
		return ep, nil
	}
	if socketPath := discoverManagedSocket(); socketPath != "" {
		ep := unixSocketEndpoint(socketPath)
		ep.Source = "mcg-desktop-bridge"
		ep.ManagedCLI = runtime.GOOS != "windows"
		return ep, nil
	}
	// Prefer the active shared socket over a stale user-level WebSocket URL.
	// The shared launch path creates a fresh socket for the exact Desktop
	// process that the mobile gateway is meant to control.
	for _, name := range []string{"MCODEX_DESKTOP_APP_SERVER_URL", "CODEX_APP_SERVER_WS_URL"} {
		envURL := strings.TrimSpace(os.Getenv(name))
		if envURL == "" {
			continue
		}
		port := extractPort(envURL)
		return &EndpointInfo{URL: envURL, Port: port, Source: "configured-websocket"}, nil
	}
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("MCODEX_CODEX_MODE")))
	if mode == "cli" {
		return defaultCLIEndpoint()
	}

	if runtime.GOOS == "windows" {
		preferredHome := strings.TrimSpace(os.Getenv("MCODEX_CODEX_HOME"))
		if ep, err := discoverWindows(ctx, mode, preferredHome); err == nil && ep != nil {
			return ep, nil
		}
		if mode != "desktop" && preferredHome == "" {
			if ep, err := defaultCLIEndpoint(); err == nil && ep != nil {
				return ep, nil
			}
		}
	} else {
		if ep, err := discoverPOSIX(ctx); err == nil && ep != nil {
			return ep, nil
		}
		if mode == "cli" || strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH")) != "" {
			if ep, err := defaultCLIEndpoint(); err == nil && ep != nil {
				return ep, nil
			}
		}
	}

	return nil, fmt.Errorf("no running codex app-server found")
}

// DiscoverEndpoints returns every distinct app-server that should participate in
// the mobile Codex view. MCODEX_CODEX_HOME controls preference for new threads;
// it does not hide other active Codex homes from the merged session list.
func DiscoverEndpoints(ctx context.Context) ([]*EndpointInfo, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("MCODEX_CODEX_MODE")))
	preferredHome := strings.TrimSpace(os.Getenv("MCODEX_CODEX_HOME"))
	var endpoints []*EndpointInfo
	add := func(ep *EndpointInfo) {
		if ep == nil {
			return
		}
		key := endpointKey(ep)
		for _, existing := range endpoints {
			if endpointKey(existing) == key {
				return
			}
		}
		endpoints = append(endpoints, ep)
	}

	if socket := strings.TrimSpace(os.Getenv("MCODEX_CODEX_APP_SERVER_SOCKET")); socket != "" {
		ep := unixSocketEndpoint(socket)
		ep.Source = "configured-socket"
		add(ep)
	}
	if socket := discoverManagedSocket(); socket != "" {
		ep := unixSocketEndpoint(socket)
		ep.Source = "mcg-desktop-bridge"
		add(ep)
	}
	for _, name := range []string{"MCODEX_DESKTOP_APP_SERVER_URL", "CODEX_APP_SERVER_WS_URL"} {
		if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
			add(&EndpointInfo{URL: raw, Port: extractPort(raw), Source: "configured-websocket"})
		}
	}

	if runtime.GOOS == "windows" {
		found, err := discoverWindowsEndpoints(ctx)
		if err == nil {
			for _, ep := range found {
				if mode == "desktop" && ep.Source != "codex-desktop" {
					continue
				}
				if mode == "cli" && ep.Source == "codex-desktop" {
					continue
				}
				add(ep)
			}
		}
	} else {
		if ep, err := discoverPOSIX(ctx); err == nil {
			add(ep)
		}
	}

	if preferredHome != "" {
		sort.SliceStable(endpoints, func(i, j int) bool {
			return strings.EqualFold(filepath.Clean(endpoints[i].Home), filepath.Clean(preferredHome)) &&
				!strings.EqualFold(filepath.Clean(endpoints[j].Home), filepath.Clean(preferredHome))
		})
	}
	if len(endpoints) == 0 && mode != "desktop" && preferredHome == "" {
		if runtime.GOOS == "windows" || mode == "cli" || strings.TrimSpace(os.Getenv("MCODEX_CODEX_CLI_PATH")) != "" {
			if ep, err := defaultCLIEndpoint(); err == nil {
				add(ep)
			}
		}
	}
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("no running Codex app-server found")
	}
	return endpoints, nil
}

func endpointKey(ep *EndpointInfo) string {
	if ep.SocketPath != "" {
		return "unix:" + strings.ToLower(filepath.Clean(ep.SocketPath))
	}
	return strings.ToLower(strings.TrimRight(ep.URL, "/"))
}

// discoverManagedSocket finds the newest run socket created by codex-bridge.
// The directory is selected by MCG and inherited by the official Desktop, so
// this keeps the mobile gateway on the same App Server without a guessed TCP
// port or a second daemon.
func discoverManagedSocket() string {
	roots := make([]string, 0, 3)
	if root := strings.TrimSpace(os.Getenv("MCODEX_CODEX_RUNTIME_DIR")); root != "" {
		roots = append(roots, root)
	}
	if data := strings.TrimSpace(os.Getenv("MULTIGRAVITY_DATA_DIR")); data != "" {
		roots = append(roots, filepath.Join(data, "codex", "run"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(home, ".multiagent", "codex", "run"),
			filepath.Join(home, ".multigravity", "codex", "run"),
		)
	}
	seen := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		root = filepath.Clean(root)
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		paths, err := filepath.Glob(filepath.Join(root, "run-*", "rpc.sock"))
		if err != nil || len(paths) == 0 {
			continue
		}
		sort.Slice(paths, func(i, j int) bool {
			a, aErr := os.Stat(paths[i])
			b, bErr := os.Stat(paths[j])
			if aErr != nil || bErr != nil {
				return paths[i] > paths[j]
			}
			return a.ModTime().After(b.ModTime())
		})
		for _, path := range paths {
			if managedSocketAlive(path) {
				return path
			}
		}
	}
	return ""
}

func managedSocketAlive(path string) bool {
	conn, err := net.DialTimeout("unix", path, 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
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

func discoverWindows(ctx context.Context, mode, preferredHome string) (*EndpointInfo, error) {
	endpoints, err := discoverWindowsEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	if preferredHome != "" {
		for _, ep := range endpoints {
			if strings.EqualFold(filepath.Clean(ep.Home), filepath.Clean(preferredHome)) {
				return ep, nil
			}
		}
		return nil, fmt.Errorf("no running Codex app-server daemon for configured CODEX_HOME %s", preferredHome)
	}
	if mode != "cli" {
		for _, ep := range endpoints {
			if ep.Source == "codex-desktop" {
				return ep, nil
			}
		}
	}
	if mode != "desktop" {
		for _, ep := range endpoints {
			if ep.Source != "codex-desktop" {
				return ep, nil
			}
		}
	}
	return nil, fmt.Errorf("no matching Codex app-server found")
}

func discoverWindowsEndpoints(ctx context.Context) ([]*EndpointInfo, error) {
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

	var endpoints []*EndpointInfo
	for _, r := range rows {
		if home := managedDaemonHome(r.ExecutablePath, r.CommandLine); home != "" {
			socketPath := filepath.Join(home, "app-server-control", "app-server-control.sock")
			if managedSocketAlive(socketPath) {
				endpoints = append(endpoints, &EndpointInfo{
					URL: "ws://localhost/", SocketPath: socketPath, Source: "codex-cli-daemon", Home: home, PID: r.ProcessID,
				})
			}
			continue
		}
		if !strings.Contains(r.CommandLine, "app-server") {
			continue
		}
		if m := listenWSRegex.FindStringSubmatch(r.CommandLine); len(m) > 1 {
			wsURL := strings.TrimSpace(m[1])
			source := "codex-cli"
			if isCodexDesktopPath(r.ExecutablePath) {
				source = "codex-desktop"
			} else if !strings.Contains(strings.ToLower(r.ExecutablePath), "codex") {
				continue
			}
			endpoints = append(endpoints, &EndpointInfo{
				URL: wsURL, Source: source, PID: r.ProcessID, Port: extractPort(wsURL),
			})
		}
	}

	if len(endpoints) == 0 {
		return nil, fmt.Errorf("no Codex app-server process found")
	}
	return endpoints, nil
}

func managedDaemonHome(executablePath, commandLine string) string {
	command := strings.ToLower(commandLine)
	if !strings.Contains(command, "app-server") || !strings.Contains(command, "--managed-daemon") {
		return ""
	}
	path := strings.ToLower(strings.ReplaceAll(executablePath, "/", `\`))
	const marker = `\packages\app-server-daemon\`
	idx := strings.Index(path, marker)
	if idx <= 1 {
		return ""
	}
	return filepath.Clean(executablePath[:idx])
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
