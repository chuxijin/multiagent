//go:build !windows

package codex

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestConnectOnceUsesUnixSocketWebSocket(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "codex.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	upgrader := websocket.Upgrader{}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		if err := conn.ReadJSON(&request); err != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{}})
		_, _, _ = conn.ReadMessage() // initialized notification
	})}
	go func() { _ = server.Serve(listener) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()

	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "")
	t.Setenv("CODEX_APP_SERVER_WS_URL", "")
	t.Setenv("MCODEX_CODEX_CLI_PATH", "")
	t.Setenv("MCODEX_CODEX_APP_SERVER_SOCKET", socketPath)

	client := NewClient()
	if err := client.connectOnce(); err != nil {
		t.Fatal(err)
	}
	defer client.Stop()
	if connected, ep := client.Status(); !connected || ep == nil || ep.SocketPath != socketPath {
		t.Fatalf("expected connected Unix socket endpoint, connected=%t endpoint=%+v", connected, ep)
	}
}
