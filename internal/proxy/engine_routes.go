package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"antigravity-mobile/internal/codex"
	"antigravity-mobile/internal/opencode"
	"antigravity-mobile/internal/updater"
)

func currentRequestEngine(r *http.Request) string {
	if h := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Mgy-Engine"))); h == "codex" || h == "antigravity" || h == "opencode" {
		return h
	}
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("engine"))); q == "codex" || q == "antigravity" || q == "opencode" {
		return q
	}
	if ck, err := r.Cookie("mgy_engine"); err == nil {
		v := strings.ToLower(strings.TrimSpace(ck.Value))
		if v == "codex" || v == "antigravity" || v == "opencode" {
			return v
		}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MGY_BACKEND")), "codex") {
		return "codex"
	}
	return "antigravity"
}

func (p *Proxy) handleEngineSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		var req struct {
			Engine string `json:"engine"`
		}
		_ = json.Unmarshal(body, &req)
		eng := strings.ToLower(strings.TrimSpace(req.Engine))
		if eng != "codex" && eng != "antigravity" && eng != "opencode" {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "engine must be antigravity, codex, or opencode"})
			return
		}
		if eng == "codex" {
			ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
			defer cancel()
			if err := getCodexClient().WaitReady(ctx); err != nil {
				writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "Codex 尚未连接，请检查电脑端后重试"})
				return
			}
		} else if eng == "opencode" {
			client, err := opencode.NewClientFromEnv()
			if err != nil {
				writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "OpenCode server URL is invalid"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if _, err := client.ServerInfo(ctx); err != nil {
				writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "OpenCode 尚未连接，请检查本机 OpenCode 服务"})
				return
			}
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "mgy_engine",
			Value:    eng,
			Path:     "/",
			MaxAge:   86400 * 365,
			SameSite: http.SameSiteLaxMode,
		})
		writeJSONResponse(w, http.StatusOK, map[string]any{"engine": eng})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"engine":  currentRequestEngine(r),
		"engines": []string{"antigravity", "codex", "opencode"},
	})
}

// handleEngineVersions reports installed Desktop versions and live connections,
// independent of the currently selected engine.
func (p *Proxy) handleEngineVersions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	type engineVersion struct {
		Version         string `json:"version,omitempty"`
		LatestVersion   string `json:"latestVersion,omitempty"`
		UpdateAvailable bool   `json:"updateAvailable"`
		Connected       bool   `json:"connected"`
		ConnectionType  string `json:"connectionType,omitempty"`
		LaunchSupported bool   `json:"launchSupported"`
		Error           string `json:"error,omitempty"`
	}
	result := map[string]engineVersion{}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	var installed map[string]string
	var openCodeVersion engineVersion
	var openCodeLatestVersion string
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		installed = readInstalledDesktopVersions(ctx)
	}()
	go func() {
		defer wg.Done()
		openCtx, openCancel := context.WithTimeout(ctx, 3*time.Second)
		defer openCancel()
		if client, err := opencode.NewClientFromEnv(); err == nil {
			if raw, err := client.ServerInfo(openCtx); err == nil {
				var info map[string]any
				_ = json.Unmarshal(raw, &info)
				openCodeVersion.Version, _ = info["version"].(string)
				openCodeVersion.Connected = true
			}
		}
	}()
	go func() {
		defer wg.Done()
		latestCtx, latestCancel := context.WithTimeout(ctx, 2*time.Second)
		defer latestCancel()
		openCodeLatestVersion, _ = fetchOpenCodeDesktopLatestVersion(latestCtx)
	}()
	wg.Wait()
	openCodeVersion.LatestVersion = openCodeLatestVersion
	port, _ := p.ActiveUpstream()
	result["antigravity"] = engineVersion{
		Version: installed["antigravity"], Connected: port > 0,
		LaunchSupported: p.inspectUpstreamLaunchCapability(true).CanLaunch,
	}
	if p.insp != nil {
		if cur := p.insp.Current(); cur != nil && cur.Version != "" {
			v := result["antigravity"]
			v.Version = cur.Version
			result["antigravity"] = v
		}
	}
	codexClient := getCodexClient()
	connected, endpoint := codexClient.Status()
	if !connected {
		// The first status request starts the client asynchronously. Wait briefly
		// for the initial WebSocket handshake so mobile clients do not cache a
		// transient offline state immediately after gateway startup.
		readyCtx, readyCancel := context.WithTimeout(ctx, 3*time.Second)
		_ = codexClient.WaitReady(readyCtx)
		readyCancel()
		connected, endpoint = codexClient.Status()
	}
	result["codex"] = engineVersion{
		Version: installed["codex"], Connected: connected,
		ConnectionType:  codexConnectionType(endpoint),
		LaunchSupported: desktopEngineLaunchSupported("codex", installed["codex"]),
	}
	if installed["opencode"] != "" {
		openCodeVersion.Version = installed["opencode"]
	}
	openCodeVersion.UpdateAvailable = isSafeNewerDesktopVersion(openCodeVersion.LatestVersion, openCodeVersion.Version)
	openCodeVersion.LaunchSupported = desktopEngineLaunchSupported("opencode", installed["opencode"])
	result["opencode"] = openCodeVersion
	writeJSONResponse(w, http.StatusOK, map[string]any{"engines": result})
}

func codexConnectionType(endpoint *codex.EndpointInfo) string {
	if endpoint == nil {
		return "offline"
	}
	if endpoint.Source != "" {
		return endpoint.Source
	}
	if endpoint.SocketPath != "" {
		return "unix-socket"
	}
	return "websocket"
}

// fetchOpenCodeDesktopLatestVersion reads OpenCode's official desktop update feed.
func fetchOpenCodeDesktopLatestVersion(ctx context.Context) (string, error) {
	manifest, err := fetchOpenCodeDesktopManifest(ctx)
	return manifest.Version, err
}

func parseOpenCodeDesktopManifestVersion(body []byte) (string, error) {
	manifest, err := parseOpenCodeDesktopManifest(body)
	return manifest.Version, err
}

func isSafeNewerDesktopVersion(latest, current string) bool {
	latest = updater.NormalizeVersion(latest)
	current = updater.NormalizeVersion(current)
	return latest != "" && current != "" && safeDesktopVersionRe.MatchString(latest) && safeDesktopVersionRe.MatchString(current) && updater.IsNewer(latest, current)
}
