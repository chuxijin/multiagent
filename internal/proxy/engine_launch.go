package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"antigravity-mobile/internal/opencode"
)

type engineLaunchRequest struct {
	Engine string `json:"engine"`
}

type engineLaunchResponse struct {
	Engine        string `json:"engine"`
	LaunchStarted bool   `json:"launchStarted"`
	Connected     bool   `json:"connected"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
}

// handleEngineLaunch starts only a fixed, locally installed desktop application.
// Antigravity uses the existing upstream-launch flow with its additional safety
// checks; this endpoint is reserved for Codex and OpenCode.
func (p *Proxy) handleEngineLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	defer r.Body.Close()
	var req engineLaunchRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, engineLaunchResponse{Error: "invalid request"})
		return
	}
	engine := strings.ToLower(strings.TrimSpace(req.Engine))
	if engine != "codex" && engine != "opencode" {
		writeJSONResponse(w, http.StatusBadRequest, engineLaunchResponse{Engine: engine, Error: "unsupported engine"})
		return
	}
	installed := readInstalledDesktopVersions(r.Context())
	if !desktopEngineLaunchSupported(engine, installed[engine]) {
		writeJSONResponse(w, http.StatusNotImplemented, engineLaunchResponse{Engine: engine, Error: "desktop launch is not supported on this computer"})
		return
	}
	if installed[engine] == "" {
		writeJSONResponse(w, http.StatusNotFound, engineLaunchResponse{Engine: engine, Error: "desktop application is not installed"})
		return
	}
	// Codex's app-server can remain connected after its desktop window exits.
	// A launch request from mobile must still reopen the desktop application.
	if engine != "codex" && engineConnected(engine) {
		writeJSONResponse(w, http.StatusOK, engineLaunchResponse{
			Engine: engine, Connected: true, Message: "desktop engine is already connected",
		})
		return
	}
	if engine == "codex" && engineConnected(engine) {
		writeJSONResponse(w, http.StatusOK, engineLaunchResponse{
			Engine: engine, Connected: true, Message: "Codex app-server is already connected",
		})
		return
	}
	if err := launchDesktopEngine(engine); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, engineLaunchResponse{Engine: engine, Error: err.Error()})
		return
	}
	deadline := time.NewTimer(15 * time.Second)
	ticker := time.NewTicker(750 * time.Millisecond)
	defer deadline.Stop()
	defer ticker.Stop()
	for {
		if engineConnected(engine) {
			writeJSONResponse(w, http.StatusOK, engineLaunchResponse{
				Engine: engine, LaunchStarted: true, Connected: true,
				Message: "desktop engine connected",
			})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			writeJSONResponse(w, http.StatusAccepted, engineLaunchResponse{
				Engine: engine, LaunchStarted: true,
				Message: "desktop application started, but the gateway connection is not confirmed",
			})
			return
		case <-ticker.C:
		}
	}
}

func engineConnected(engine string) bool {
	switch engine {
	case "codex":
		connected, _ := getCodexClient().Status()
		return connected
	case "opencode":
		client, err := opencode.NewClientFromEnv()
		if err != nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err = client.ServerInfo(ctx)
		return err == nil
	default:
		return false
	}
}

func waitForTCPListener(ctx context.Context, address string) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		conn, err := (&net.Dialer{Timeout: 250 * time.Millisecond}).DialContext(ctx, "tcp", address)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return fmt.Errorf("timed out waiting for local app-server at %s: %w", address, lastErr)
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
