package codex

import (
	"context"
	"runtime"
	"testing"
)

func TestDiscoverEndpointUsesDesktopSharedWebSocket(t *testing.T) {
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "")
	t.Setenv("MCODEX_CODEX_APP_SERVER_SOCKET", "")
	t.Setenv("MCODEX_CODEX_CLI_PATH", "")
	t.Setenv("CODEX_APP_SERVER_WS_URL", "ws://127.0.0.1:13987/rpc")

	ep, err := DiscoverEndpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ep.URL != "ws://127.0.0.1:13987/rpc" || ep.Port != 13987 {
		t.Fatalf("unexpected shared Desktop endpoint: %+v", ep)
	}
}

func TestDiscoverEndpointMcodexOverrideTakesPrecedence(t *testing.T) {
	t.Setenv("MCODEX_CODEX_APP_SERVER_SOCKET", "")
	t.Setenv("MCODEX_CODEX_CLI_PATH", "")
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "ws://127.0.0.1:10001")
	t.Setenv("CODEX_APP_SERVER_WS_URL", "ws://127.0.0.1:13987/rpc")

	ep, err := DiscoverEndpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ep.URL != "ws://127.0.0.1:10001" {
		t.Fatalf("explicit MCG endpoint should take precedence, got %q", ep.URL)
	}
}

func TestDiscoverEndpointUsesManagedCLISocket(t *testing.T) {
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "")
	t.Setenv("CODEX_APP_SERVER_WS_URL", "")
	t.Setenv("MCODEX_CODEX_CLI_PATH", "/opt/codex/bin/codex")
	t.Setenv("MCODEX_CODEX_APP_SERVER_SOCKET", "/run/user/1000/mcg/codex.sock")

	ep, err := DiscoverEndpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ep.SocketPath != "/run/user/1000/mcg/codex.sock" || !ep.ManagedCLI {
		t.Fatalf("unexpected managed CLI socket endpoint: %+v", ep)
	}
	if ep.URL != "ws://localhost/" {
		t.Fatalf("unexpected Unix-socket WebSocket URL: %q", ep.URL)
	}
}

func TestDiscoverEndpointDefaultsManagedCLISocket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("managed Codex CLI app-server is Linux-only")
	}
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "")
	t.Setenv("CODEX_APP_SERVER_WS_URL", "")
	t.Setenv("MCODEX_CODEX_APP_SERVER_SOCKET", "")
	t.Setenv("MCODEX_CODEX_CLI_PATH", "/opt/codex/bin/codex")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	ep, err := DiscoverEndpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !ep.ManagedCLI || ep.SocketPath == "" {
		t.Fatalf("expected default managed CLI socket endpoint, got %+v", ep)
	}
}

func TestIsCodexDesktopPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`C:\Program Files\WindowsApps\OpenAI.Codex_26.1212.5555.0_x64__2p2nqsd0c76g0\app\resources\codex.exe`, true},
		{`D:\tools\node_modules\@openai\codex\vendor\codex.exe`, false},
		{`C:\Users\user\AppData\Local\Programs\Codex\codex.exe`, false},
	}
	for _, tt := range tests {
		if got := isCodexDesktopPath(tt.path); got != tt.want {
			t.Errorf("isCodexDesktopPath(%q) = %t, want %t", tt.path, got, tt.want)
		}
	}
}
