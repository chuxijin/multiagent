package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"antigravity-mobile/internal/codex"
)

var (
	codexPermMu             sync.RWMutex
	codexGlobalPermExplicit bool
	codexGlobalPermMode     = "auto" // "strict" | "default" | "auto" | "turbo"
	codexThreadPermModes    = make(map[string]string)
)

func codexHomeDir() string {
	if h := strings.TrimSpace(os.Getenv("CODEX_HOME")); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func codexPermissionLabel(mode string) string {
	switch mode {
	case "strict":
		return "严格审批 (只读沙箱)"
	case "default":
		return "按需审批 (工作区写入)"
	case "turbo":
		return "全自动 (无沙箱)"
	default:
		return "智能审批 (工作区写入)"
	}
}

func codexPermissionPreset(mode string) string {
	switch mode {
	case "strict":
		return "strict"
	case "default":
		return "sandbox"
	case "turbo":
		return "auto"
	default:
		return "smart_auto"
	}
}

func normalizeCodexPermMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strict", "review":
		return "strict"
	case "default", "sandbox":
		return "default"
	case "turbo", "full", "danger", "danger-full-access":
		return "turbo"
	case "auto", "smart_auto", "smart":
		return "auto"
	default:
		return ""
	}
}

func getCodexEffectivePermMode(threadID string) (mode string, isOverride bool, globalMode string) {
	codexPermMu.RLock()
	defer codexPermMu.RUnlock()
	globalMode = codexGlobalPermMode
	if threadID != "" {
		if m, ok := codexThreadPermModes[threadID]; ok && m != "" {
			return m, true, globalMode
		}
	}
	return globalMode, false, globalMode
}

// codexTurnPolicyForThread maps our UI permission mode into Codex turn/start approvalPolicy + sandboxPolicy.
func codexTurnPolicyForThread(threadID string) (approvalPolicy string, sandboxPolicy map[string]any) {
	mode, _, _ := getCodexEffectivePermMode(threadID)
	switch mode {
	case "strict":
		return "on-request", map[string]any{"type": "readOnly"}
	case "turbo":
		return "never", map[string]any{"type": "dangerFullAccess"}
	default:
		return "on-request", map[string]any{"type": "workspaceWrite"}
	}
}

// --- 1. Permissions (Global & Per-Conversation) ---

func (p *Proxy) handleCodexPermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		var req struct {
			Mode   string `json:"mode"`
			Preset string `json:"preset"`
		}
		_ = json.Unmarshal(body, &req)
		m := normalizeCodexPermMode(req.Mode)
		if m == "" {
			m = normalizeCodexPermMode(req.Preset)
		}
		if m == "" {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid permission mode"})
			return
		}
		codexPermMu.Lock()
		codexGlobalPermMode = m
		codexGlobalPermExplicit = true
		codexPermMu.Unlock()
	}
	mode, _, _ := getCodexEffectivePermMode("")
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"mode":                mode,
		"preset":              codexPermissionPreset(mode),
		"label":               codexPermissionLabel(mode),
		"isUnlocked":          mode != "strict",
		"consolidatedPresets": true,
	})
}

func (p *Proxy) handleCodexCascadePermissions(w http.ResponseWriter, r *http.Request) {
	cid := strings.TrimSpace(r.URL.Query().Get("cascadeId"))
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		var req struct {
			CascadeID string `json:"cascadeId"`
			Mode      string `json:"mode"`
			Preset    string `json:"preset"`
			Reset     bool   `json:"reset"`
		}
		_ = json.Unmarshal(body, &req)
		if req.CascadeID != "" {
			cid = strings.TrimSpace(req.CascadeID)
		}
		m := normalizeCodexPermMode(req.Mode)
		if m == "" {
			m = normalizeCodexPermMode(req.Preset)
		}
		codexPermMu.Lock()
		if req.Reset || (req.Mode == "" && req.Preset == "") {
			delete(codexThreadPermModes, cid)
		} else if m != "" && cid != "" {
			codexThreadPermModes[cid] = m
		}
		codexPermMu.Unlock()
	}
	mode, isOverride, globalMode := getCodexEffectivePermMode(cid)
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"cascadeId":           cid,
		"mode":                mode,
		"preset":              codexPermissionPreset(mode),
		"label":               codexPermissionLabel(mode),
		"globalMode":          globalMode,
		"globalLabel":         codexPermissionLabel(globalMode),
		"isCascadeOverride":   isOverride,
		"isUnlocked":          mode != "strict",
		"consolidatedPresets": true,
	})
}

// --- 2. MCP Tab (/gateway/mcp/states, /refresh, /toggle) ---

var codexMCPHeaderRe = regexp.MustCompile(`^\s*\[mcp_servers\.([^\.\]]+)\]\s*$`)

type codexConfigMCP struct {
	Name     string
	Command  string
	URL      string
	Disabled bool
}

func parseCodexConfigMCPs() []codexConfigMCP {
	home := codexHomeDir()
	if home == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return nil
	}
	var result []codexConfigMCP
	var cur *codexConfigMCP
	for _, line := range strings.Split(string(raw), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") {
			if m := codexMCPHeaderRe.FindStringSubmatch(trim); len(m) == 2 {
				name := strings.Trim(strings.TrimSpace(m[1]), `"'`)
				result = append(result, codexConfigMCP{Name: name})
				cur = &result[len(result)-1]
			} else {
				cur = nil
			}
			continue
		}
		if cur == nil {
			continue
		}
		eq := strings.IndexByte(trim, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trim[:eq])
		v := strings.TrimSpace(trim[eq+1:])
		v = strings.Trim(v, `"'`)
		switch k {
		case "command":
			cur.Command = v
		case "url", "http_url":
			cur.URL = v
		case "enabled":
			if strings.EqualFold(v, "false") {
				cur.Disabled = true
			}
		case "disabled":
			if strings.EqualFold(v, "true") {
				cur.Disabled = true
			}
		}
	}
	return result
}

func (p *Proxy) handleCodexMCPStates(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()

	var rpcResp struct {
		Data []struct {
			Name       string         `json:"name"`
			Tools      map[string]any `json:"tools"`
			AuthStatus string         `json:"authStatus"`
		} `json:"data"`
	}
	_ = c.Call(ctx, "mcpServerStatus/list", map[string]any{}, &rpcResp)

	liveByName := make(map[string]map[string]any, len(rpcResp.Data))
	for _, sv := range rpcResp.Data {
		tools := make([]map[string]any, 0, len(sv.Tools))
		for tn := range sv.Tools {
			tools = append(tools, map[string]any{"name": tn})
		}
		status := "MCP_SERVER_STATUS_READY"
		if strings.Contains(strings.ToLower(sv.AuthStatus), "not_logged_in") {
			status = "MCP_SERVER_STATUS_PENDING"
		}
		liveByName[sv.Name] = map[string]any{
			"serverName": sv.Name,
			"name":       sv.Name,
			"status":     status,
			"tools":      tools,
			"toolCount":  len(tools),
			"enabled":    true,
		}
	}

	cfgList := parseCodexConfigMCPs()
	states := make([]map[string]any, 0, len(cfgList)+len(liveByName))
	seen := make(map[string]bool)

	for _, cfg := range cfgList {
		seen[cfg.Name] = true
		entry := map[string]any{
			"serverName": cfg.Name,
			"name":       cfg.Name,
			"status":     "MCP_SERVER_STATUS_READY",
			"disabled":   cfg.Disabled,
			"enabled":    !cfg.Disabled,
			"spec": map[string]any{
				"serverName": cfg.Name,
				"command":    cfg.Command,
				"serverUrl":  cfg.URL,
				"disabled":   cfg.Disabled,
			},
		}
		if cfg.Disabled {
			entry["status"] = "MCP_SERVER_STATUS_DISABLED"
		}
		if live, ok := liveByName[cfg.Name]; ok {
			entry["tools"] = live["tools"]
			entry["toolCount"] = live["toolCount"]
			if !cfg.Disabled {
				entry["status"] = live["status"]
			}
		}
		states = append(states, entry)
	}
	for name, live := range liveByName {
		if seen[name] {
			continue
		}
		states = append(states, live)
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{"states": states, "servers": states})
}

func (p *Proxy) handleCodexMCPRefresh(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := c.Call(ctx, "config/mcpServer/reload", map[string]any{}, nil); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleCodexMCPToggle(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		ServerName string `json:"serverName"`
		Enabled    bool   `json:"enabled"`
	}
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.ServerName) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing serverName"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	err := c.Call(ctx, "config/value/write", map[string]any{
		"keyPath":       "mcp_servers." + req.ServerName + ".enabled",
		"value":         req.Enabled,
		"mergeStrategy": "replace",
	}, nil)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = c.Call(ctx, "config/mcpServer/reload", map[string]any{}, nil)
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// --- 3. Skills & Memories Tab (/gateway/slash-commands, /gateway/memories) ---

func (p *Proxy) handleCodexSkills(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var request struct {
		CascadeID    string `json:"cascadeId"`
		WorkspaceURI string `json:"workspaceUri"`
		ForceReload  bool   `json:"forceReload"`
	}
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&request); err != nil && err != io.EOF {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid slash command request"})
			return
		}
	}
	if request.CascadeID == "" {
		request.CascadeID = strings.TrimSpace(r.URL.Query().Get("cascadeId"))
	}
	if request.WorkspaceURI == "" {
		request.WorkspaceURI = strings.TrimSpace(r.URL.Query().Get("workspaceUri"))
	}
	request.ForceReload = request.ForceReload || r.URL.Query().Get("refresh") == "1"
	skills, err := codexSkillsForThread(ctx, c, request.CascadeID, request.WorkspaceURI, request.ForceReload)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "Codex skills unavailable"})
		return
	}
	seen := make(map[string]bool)
	commands := make([]map[string]any, 0, len(skills)+2)
	for _, command := range []map[string]any{
		{"name": "compact", "title": "compact", "description": "Compact the current thread context", "icon": "collapse_all", "kind": "system"},
		{"name": "review", "title": "review", "description": "Review the current working tree", "icon": "rate_review", "kind": "system"},
	} {
		seen[strings.ToLower(command["name"].(string))] = true
		commands = append(commands, command)
	}
	for _, sk := range skills {
		if !sk.Enabled || strings.TrimSpace(sk.Name) == "" || seen[strings.ToLower(sk.Name)] {
			continue
		}
		seen[strings.ToLower(sk.Name)] = true
		commands = append(commands, map[string]any{
			"name":           sk.Name,
			"title":          sk.Name,
			"description":    sk.Description,
			"kind":           "skill",
			"type":           "skill",
			"definitionPath": pathToFileURI(sk.Path),
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"commands": commands})
}

type codexSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Scope       string `json:"scope"`
	Enabled     bool   `json:"enabled"`
}

func codexSkillsForThread(ctx context.Context, c *codex.Client, cascadeID, workspaceURI string, forceReload bool) ([]codexSkill, error) {
	cwd := ""
	if strings.HasPrefix(workspaceURI, "file:") {
		cwd, _ = fileURIToLocalPath(workspaceURI)
	}
	if cwd == "" && strings.TrimSpace(cascadeID) != "" {
		var thread struct {
			Thread codex.ThreadSummary `json:"thread"`
		}
		if err := c.Call(ctx, "thread/read", map[string]any{"threadId": cascadeID, "includeTurns": false}, &thread); err == nil {
			cwd = thread.Thread.EffectiveCwd()
		}
	}
	params := map[string]any{}
	if cwd != "" {
		params["cwds"] = []string{cwd}
	}
	if forceReload {
		params["forceReload"] = true
	}
	var response struct {
		Data []struct {
			Skills []codexSkill `json:"skills"`
		} `json:"data"`
	}
	if err := c.Call(ctx, "skills/list", params, &response); err != nil {
		return nil, err
	}
	var skills []codexSkill
	for _, group := range response.Data {
		skills = append(skills, group.Skills...)
	}
	return skills, nil
}

func (p *Proxy) handleCodexMemories(w http.ResponseWriter, r *http.Request) {
	home := codexHomeDir()
	wsPath := ""
	if wsURI := strings.TrimSpace(r.URL.Query().Get("workspaceUri")); wsURI != "" {
		if lp, err := fileURIToLocalPath(wsURI); err == nil {
			wsPath = lp
		}
	}

	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var req struct {
			Action        string `json:"action"`
			Path          string `json:"path"`
			Scope         string `json:"scope"`
			WorkspacePath string `json:"workspacePath"`
			Title         string `json:"title"`
			Content       string `json:"content"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if req.Action == "delete" && req.Path != "" {
			// Safety: only allow deleting files inside ~/.codex/memories or workspace AGENTS.md
			clean := filepath.Clean(req.Path)
			memDir := filepath.Join(home, "memories")
			if strings.HasPrefix(strings.ToLower(clean), strings.ToLower(memDir)) {
				_ = os.Remove(clean)
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
				return
			}
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "cannot delete protected rule file"})
			return
		}
		if req.Action == "upsert" {
			target := strings.TrimSpace(req.Path)
			if target == "" {
				safeTitle := regexp.MustCompile(`[^\p{L}\p{N}_-]+`).ReplaceAllString(strings.TrimSpace(req.Title), "-")
				if safeTitle == "" {
					safeTitle = fmt.Sprintf("memory-%d", time.Now().Unix())
				}
				memDir := filepath.Join(home, "memories")
				_ = os.MkdirAll(memDir, 0o755)
				target = filepath.Join(memDir, safeTitle+".md")
			}
			if err := os.WriteFile(target, []byte(req.Content), 0o644); err != nil {
				writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "path": target})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	items := make([]map[string]any, 0)
	addFile := func(title, scope, fpath string) {
		raw, err := os.ReadFile(fpath)
		if err != nil {
			return
		}
		items = append(items, map[string]any{
			"title":   title,
			"scope":   scope,
			"path":    fpath,
			"content": string(raw),
		})
	}
	if home != "" {
		addFile("Codex Global AGENTS.md", "global", filepath.Join(home, "AGENTS.md"))
		if entries, err := os.ReadDir(filepath.Join(home, "memories")); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					continue
				}
				addFile(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), "memory", filepath.Join(home, "memories", e.Name()))
			}
		}
	}
	if wsPath != "" {
		addFile("Workspace AGENTS.md", "workspace", filepath.Join(wsPath, "AGENTS.md"))
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"items": items})
}

// --- 4. Plugins Tab (/gateway/plugins, /gateway/plugins/delete) ---

func (p *Proxy) handleCodexPlugins(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var resp struct {
		Marketplaces []struct {
			Name    string `json:"name"`
			Plugins []struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				Version      string `json:"version"`
				LocalVersion string `json:"localVersion"`
				Installed    bool   `json:"installed"`
				Enabled      bool   `json:"enabled"`
			} `json:"plugins"`
		} `json:"marketplaces"`
	}
	if err := c.Call(ctx, "plugin/installed", map[string]any{}, &resp); err != nil {
		writeJSONResponse(w, http.StatusOK, map[string]any{"plugins": []any{}, "marketplaceDisabled": true})
		return
	}

	plugins := make([]map[string]any, 0)
	for _, mp := range resp.Marketplaces {
		for _, pl := range mp.Plugins {
			ver := pl.LocalVersion
			if ver == "" {
				ver = pl.Version
			}
			plugins = append(plugins, map[string]any{
				"id":      pl.ID,
				"name":    pl.Name,
				"version": ver,
				"description": mp.Name + (func() string {
					if ver != "" {
						return " · v" + ver
					}
					return ""
				})(),
				"installed": pl.Installed,
				"enabled":   pl.Enabled,
			})
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"plugins":             plugins,
		"providers":           []any{},
		"permissionGrants":    []any{},
		"marketplaceDisabled": true,
	})
}

func (p *Proxy) handleCodexPluginDelete(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		PluginID string `json:"pluginId"`
	}
	_ = json.Unmarshal(body, &req)
	if req.PluginID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing pluginId"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := c.Call(ctx, "plugin/uninstall", map[string]any{"pluginId": req.PluginID}, nil); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// --- 5. Automations & Hooks Tab (/gateway/automations, /gateway/hooks) ---

func (p *Proxy) handleCodexAutomations(w http.ResponseWriter, r *http.Request) {
	home := codexHomeDir()
	schedules := make([]map[string]any, 0)
	if home != "" {
		autoDir := filepath.Join(home, "automations")
		if entries, err := os.ReadDir(autoDir); err == nil {
			for _, e := range entries {
				var cfgPath string
				if e.IsDir() {
					cfgPath = filepath.Join(autoDir, e.Name(), "automation.toml")
					if _, err := os.Stat(cfgPath); err != nil {
						cfgPath = filepath.Join(autoDir, e.Name(), "config.json")
					}
				} else if strings.HasSuffix(strings.ToLower(e.Name()), ".json") || strings.HasSuffix(strings.ToLower(e.Name()), ".toml") {
					cfgPath = filepath.Join(autoDir, e.Name())
				}
				if cfgPath == "" {
					continue
				}
				raw, err := os.ReadFile(cfgPath)
				if err != nil {
					continue
				}
				var m map[string]any
				if strings.HasSuffix(strings.ToLower(cfgPath), ".json") && json.Unmarshal(raw, &m) == nil {
					id, _ := m["id"].(string)
					if id == "" {
						id = e.Name()
					}
					name, _ := m["name"].(string)
					if name == "" {
						name = id
					}
					schedules = append(schedules, map[string]any{
						"id":             id,
						"name":           name,
						"cronExpression": m["cron"],
						"prompt":         m["prompt"],
						"enabled":        m["enabled"] != false,
						"status":         "running",
					})
				} else {
					schedules = append(schedules, map[string]any{
						"id":          e.Name(),
						"name":        e.Name(),
						"description": strings.TrimSpace(string(raw)),
						"enabled":     true,
						"status":      "running",
					})
				}
			}
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"schedules":   schedules,
		"automations": schedules,
		"events":      []any{},
	})
}

func (p *Proxy) handleCodexHooks(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	var resp struct {
		Data []struct {
			Hooks []struct {
				Key       string `json:"key"`
				EventName string `json:"eventName"`
				Command   string `json:"command"`
				Matcher   string `json:"matcher"`
				Enabled   bool   `json:"enabled"`
				Source    string `json:"source"`
			} `json:"hooks"`
		} `json:"data"`
	}
	_ = c.Call(ctx, "hooks/list", map[string]any{}, &resp)
	hooks := make([]map[string]any, 0)
	for _, grp := range resp.Data {
		for _, hk := range grp.Hooks {
			hooks = append(hooks, map[string]any{
				"id":        hk.Key,
				"eventName": hk.EventName,
				"command":   hk.Command,
				"matcher":   hk.Matcher,
				"enabled":   hk.Enabled,
				"source":    hk.Source,
			})
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"hooks": hooks})
}

// --- 6. Tasks Tab (/gateway/tasks/background) ---

func (p *Proxy) handleCodexBackgroundTasks(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	threads, _ := fetchCodexThreadListCached(ctx, c, false)
	tasks := make([]map[string]any, 0)
	for _, t := range threads {
		isActive := strings.EqualFold(t.Status.Type, "active")
		hasApproval := c.PendingApprovalFor(t.ID) != nil
		if !isActive && !hasApproval {
			continue
		}
		cmdLine := "Codex 任务执行中"
		if hasApproval {
			if pa := c.PendingApprovalFor(t.ID); pa != nil && pa.Command != "" {
				cmdLine = "待审批: " + cleanCodexCommandLine(pa.Command)
			} else {
				cmdLine = "等待用户审批"
			}
		}
		tasks = append(tasks, map[string]any{
			"id":             t.ID,
			"conversationId": t.ID,
			"title":          t.EffectiveTitle(),
			"toolName":       "Codex",
			"commandLine":    cmdLine,
			"status":         "running",
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"tasks":        tasks,
		"runningCount": len(tasks),
		"totalCount":   len(tasks),
	})
}

// --- 7. Changes Diff (/gateway/cascade/changes) ---

func parseCodexDiffLines(diff string) ([]RevertDiffLine, int, int) {
	if diff == "" {
		return nil, 0, 0
	}
	rawLines := strings.Split(diff, "\n")
	lines := make([]RevertDiffLine, 0, len(rawLines))
	adds, dels := 0, 0
	for _, ln := range rawLines {
		if strings.HasPrefix(ln, "+++") || strings.HasPrefix(ln, "---") || strings.HasPrefix(ln, "@@") {
			continue
		}
		switch {
		case strings.HasPrefix(ln, "+"):
			adds++
			lines = append(lines, RevertDiffLine{Type: "INSERT", Text: ln[1:]})
		case strings.HasPrefix(ln, "-"):
			dels++
			lines = append(lines, RevertDiffLine{Type: "DELETE", Text: ln[1:]})
		case strings.HasPrefix(ln, " "):
			lines = append(lines, RevertDiffLine{Type: "UNCHANGED", Text: ln[1:]})
		default:
			lines = append(lines, RevertDiffLine{Type: "UNCHANGED", Text: ln})
		}
	}
	return lines, adds, dels
}

func (p *Proxy) handleCodexCascadeChanges(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req CascadeChangesRequest
	_ = json.Unmarshal(body, &req)
	if req.CascadeID == "" {
		req.CascadeID = r.URL.Query().Get("cascadeId")
	}
	if req.CascadeID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing cascadeId"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	ct, err := getOrFetchCodexThread(ctx, c, req.CascadeID, false)
	if err != nil {
		writeJSONResponse(w, http.StatusOK, CascadeChangesResponse{CascadeID: req.CascadeID, Files: []CascadeChangesFile{}})
		return
	}

	byURI := make(map[string]*CascadeChangesFile)
	order := make([]string, 0)
	for _, turn := range ct.thread.Turns {
		for _, item := range turn.Items {
			if item.Type != "fileChange" {
				continue
			}
			for _, ch := range item.Changes {
				if ch.Path == "" {
					continue
				}
				uri := pathToFileURI(ch.Path)
				action := "MODIFY"
				if km, ok := ch.Kind.(map[string]any); ok {
					if kt, ok := km["type"].(string); ok {
						switch strings.ToLower(kt) {
						case "add", "create":
							action = "CREATE"
						case "delete", "remove":
							action = "DELETE"
						}
					}
				}
				diffLines, adds, dels := parseCodexDiffLines(ch.Diff)
				if existing, ok := byURI[uri]; ok {
					existing.Additions += adds
					existing.Deletions += dels
					if !req.SummaryOnly {
						existing.DiffLines = append(existing.DiffLines, diffLines...)
					}
				} else {
					entry := &CascadeChangesFile{
						FileURI:    uri,
						FileName:   filepath.Base(ch.Path),
						ActionType: action,
						Additions:  adds,
						Deletions:  dels,
					}
					if !req.SummaryOnly {
						entry.DiffLines = diffLines
					}
					byURI[uri] = entry
					order = append(order, uri)
				}
			}
		}
	}

	files := make([]CascadeChangesFile, 0, len(order))
	totalAdds, totalDels := 0, 0
	for _, uri := range order {
		f := byURI[uri]
		totalAdds += f.Additions
		totalDels += f.Deletions
		files = append(files, *f)
	}

	if req.SummaryOnly {
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"cascadeId":  req.CascadeID,
			"fileCount":  len(files),
			"additions":  totalAdds,
			"deletions":  totalDels,
			"hasChanges": len(files) > 0,
		})
		return
	}

	writeJSONResponse(w, http.StatusOK, CascadeChangesResponse{
		CascadeID:      req.CascadeID,
		Files:          files,
		FileCount:      len(files),
		TotalFileCount: len(files),
		Additions:      totalAdds,
		Deletions:      totalDels,
		HasChanges:     len(files) > 0,
	})
}

// --- 8. Git Status / Commit / Push (reusing git_actions.go local git helpers) ---

func resolveCodexThreadRepoRoot(ctx context.Context, c *codex.Client, cascadeID string) (string, error) {
	if cascadeID == "" {
		return "", fmt.Errorf("cascadeId is required")
	}
	cwd := ""
	if ct, err := getOrFetchCodexThread(ctx, c, cascadeID, false); err == nil && ct != nil {
		cwd = ct.thread.EffectiveCwd()
	}
	if cwd == "" {
		if threads, err := fetchCodexThreadListCached(ctx, c, false); err == nil {
			for _, t := range threads {
				if t.ID == cascadeID {
					cwd = t.EffectiveCwd()
					break
				}
			}
		}
	}
	if cwd == "" {
		return "", fmt.Errorf("未找到该 Codex 会话的工作区目录")
	}
	return gitRepoRoot(ctx, cwd)
}

func (p *Proxy) handleCodexGitStatus(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID string `json:"cascadeId"`
		Force     bool   `json:"force"`
	}
	_ = json.Unmarshal(body, &req)
	ctx, cancel := context.WithTimeout(r.Context(), gitStatusTimeout)
	defer cancel()
	repoRoot, err := resolveCodexThreadRepoRoot(ctx, c, req.CascadeID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st, err := gitStatusCached(ctx, repoRoot, req.Force)
	if err != nil {
		writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (p *Proxy) handleCodexGitCommit(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req struct {
		CascadeID string   `json:"cascadeId"`
		Message   string   `json:"message"`
		Paths     []string `json:"paths"`
		Push      bool     `json:"push"`
	}
	_ = json.Unmarshal(body, &req)
	ctx, cancel := context.WithTimeout(r.Context(), gitCommitTimeout)
	defer cancel()
	repoRoot, err := resolveCodexThreadRepoRoot(ctx, c, req.CascadeID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	res, err := gitCommit(ctx, repoRoot, req.Message, req.Paths)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Push && res.Committed {
		if _, pushErr := gitPush(ctx, repoRoot); pushErr != nil {
			res.PushError = pushErr.Error()
		} else {
			res.Pushed = true
		}
	}
	invalidateGitStatusCache(repoRoot)
	writeJSONResponse(w, http.StatusOK, res)
}

func (p *Proxy) handleCodexGitPush(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID string `json:"cascadeId"`
	}
	_ = json.Unmarshal(body, &req)
	ctx, cancel := context.WithTimeout(r.Context(), gitPushTimeout)
	defer cancel()
	repoRoot, err := resolveCodexThreadRepoRoot(ctx, c, req.CascadeID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	out, err := gitPush(ctx, repoRoot)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	invalidateGitStatusCache(repoRoot)
	writeJSONResponse(w, http.StatusOK, map[string]any{"pushed": true, "output": out})
}

// --- 9. Context Meter (Token Usage & Cache Hit Rate) & Rescan ---

func readLastRolloutTokenUsage(rolloutPath string) *codex.ThreadTokenUsageSnapshot {
	if strings.TrimSpace(rolloutPath) == "" {
		return nil
	}
	f, err := os.Open(rolloutPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return nil
	}
	const tailBytes int64 = 256 * 1024
	offset := int64(0)
	if st.Size() > tailBytes {
		offset = st.Size() - tailBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil
	}
	buf, err := io.ReadAll(io.LimitReader(f, tailBytes))
	if err != nil || len(buf) == 0 {
		return nil
	}
	lines := strings.Split(string(buf), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if ln == "" || !strings.Contains(ln, `"token_count"`) {
			continue
		}
		var row struct {
			Payload struct {
				Type string `json:"type"`
				Info *struct {
					ModelContextWindow int64 `json:"model_context_window"`
					TotalTokenUsage    struct {
						InputTokens           int64 `json:"input_tokens"`
						CachedInputTokens     int64 `json:"cached_input_tokens"`
						CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
						OutputTokens          int64 `json:"output_tokens"`
						ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
						TotalTokens           int64 `json:"total_tokens"`
					} `json:"total_token_usage"`
					LastTokenUsage struct {
						InputTokens           int64 `json:"input_tokens"`
						CachedInputTokens     int64 `json:"cached_input_tokens"`
						CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
						OutputTokens          int64 `json:"output_tokens"`
						ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
						TotalTokens           int64 `json:"total_tokens"`
					} `json:"last_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(ln), &row) == nil && row.Payload.Type == "token_count" && row.Payload.Info != nil {
			info := row.Payload.Info
			return &codex.ThreadTokenUsageSnapshot{
				ModelContextWindow: info.ModelContextWindow,
				Total: codex.TokenUsageBreakdown{
					InputTokens:           info.TotalTokenUsage.InputTokens,
					CachedInputTokens:     info.TotalTokenUsage.CachedInputTokens,
					CacheWriteInputTokens: info.TotalTokenUsage.CacheWriteInputTokens,
					OutputTokens:          info.TotalTokenUsage.OutputTokens,
					ReasoningOutputTokens: info.TotalTokenUsage.ReasoningOutputTokens,
					TotalTokens:           info.TotalTokenUsage.TotalTokens,
				},
				Last: codex.TokenUsageBreakdown{
					InputTokens:           info.LastTokenUsage.InputTokens,
					CachedInputTokens:     info.LastTokenUsage.CachedInputTokens,
					CacheWriteInputTokens: info.LastTokenUsage.CacheWriteInputTokens,
					OutputTokens:          info.LastTokenUsage.OutputTokens,
					ReasoningOutputTokens: info.LastTokenUsage.ReasoningOutputTokens,
					TotalTokens:           info.LastTokenUsage.TotalTokens,
				},
			}
		}
	}
	return nil
}

func buildCodexContextMeter(c *codex.Client, tr codex.ThreadSummary, activeModelName string) map[string]any {
	snap := c.TokenUsageFor(tr.ID)
	if snap == nil && tr.Path != "" {
		snap = readLastRolloutTokenUsage(tr.Path)
	}
	if snap == nil {
		return nil
	}
	maxTok := snap.ModelContextWindow
	if maxTok <= 0 {
		maxTok = 200000
	}
	// Codex reports the current turn's prompt usage in Last.InputTokens. TotalTokens
	// also includes generated output, which is not part of the context window
	// currently being measured. Keep the fallback for older rollout snapshots.
	usedTok := snap.Last.InputTokens
	if usedTok <= 0 {
		usedTok = snap.Last.TotalTokens - snap.Last.OutputTokens
	}
	if usedTok < 0 {
		usedTok = 0
	}
	pct := float64(usedTok) * 100.0 / float64(maxTok)
	if pct > 100 {
		pct = 100
	}
	// Codex exposes whole-turn duration here, not output-stream duration. Keep
	// the turn duration separate and leave TPS unset instead of dividing by the
	// full duration (which includes tool execution and wait time).
	var durSec float64
	if len(tr.Turns) > 0 {
		lastTurn := tr.Turns[len(tr.Turns)-1]
		if lastTurn.DurationMs > 0 {
			durSec = float64(lastTurn.DurationMs) / 1000.0
		}
	}
	var cacheHitRate, sessionCacheHitRate *float64
	if denom := snap.Last.InputTokens; denom > 0 {
		rate := float64(snap.Last.CachedInputTokens) * 100 / float64(denom)
		cacheHitRate = &rate
	}
	if denom := snap.Total.InputTokens; denom > 0 {
		rate := float64(snap.Total.CachedInputTokens) * 100 / float64(denom)
		sessionCacheHitRate = &rate
	}
	sessionTotalTokens := snap.Total.TotalTokens
	if sessionTotalTokens <= 0 {
		sessionTotalTokens = snap.Total.InputTokens + snap.Total.OutputTokens
	}
	return map[string]any{
		"usedTokens":             usedTok,
		"maxTokens":              maxTok,
		"percentage":             pct,
		"isOverflow":             pct >= 98,
		"inputTokens":            snap.Last.InputTokens,
		"cacheReadTokens":        snap.Last.CachedInputTokens,
		"cacheHitRate":           cacheHitRate,
		"outputTokens":           snap.Last.OutputTokens,
		"thinkingTokens":         snap.Last.ReasoningOutputTokens,
		"sessionSteps":           len(tr.Turns),
		"sessionInputTokens":     snap.Total.InputTokens,
		"sessionCacheReadTokens": snap.Total.CachedInputTokens,
		"sessionOutputTokens":    snap.Total.OutputTokens,
		"sessionThinkingTokens":  snap.Total.ReasoningOutputTokens,
		"sessionTotalTokens":     sessionTotalTokens,
		"sessionCacheHitRate":    sessionCacheHitRate,
		"turnDurationSec":        durSec,
		"tokensPerSecond":        0,
		"modelName":              activeModelName,
	}
}

func (p *Proxy) handleCodexRescan(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	c.ForceReconnect()
	markCodexListDirty()
	// Give maintainLoop a brief moment to reconnect to Codex Desktop / app-server.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := c.Status(); ok {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	p.handleCodexStatus(w, r, c)
}

type rolloutStepCountEntry struct {
	size    int64
	modNano int64
	steps   int
}

var (
	rolloutStepCountMu    sync.RWMutex
	rolloutStepCountCache = make(map[string]rolloutStepCountEntry)
	markerItemCompleted   = []byte(`"type":"item_completed"`)
	markerResponseItem    = []byte(`"type":"response_item"`)
)

// countCodexRolloutSteps quickly counts step events from a local rollout .jsonl file,
// caching by (size, modTime) so conversation lists immediately show real non-zero step counts
// without issuing thread/read RPCs for every thread.
func countCodexRolloutSteps(rolloutPath string) int {
	if strings.TrimSpace(rolloutPath) == "" {
		return 0
	}
	st, err := os.Stat(rolloutPath)
	if err != nil || st.Size() == 0 {
		return 0
	}
	modNano := st.ModTime().UnixNano()

	rolloutStepCountMu.RLock()
	if cached, ok := rolloutStepCountCache[rolloutPath]; ok && cached.size == st.Size() && cached.modNano == modNano {
		rolloutStepCountMu.RUnlock()
		return cached.steps
	}
	rolloutStepCountMu.RUnlock()

	f, err := os.Open(rolloutPath)
	if err != nil {
		return 0
	}
	defer f.Close()

	buf := make([]byte, 64*1024)
	var carry []byte
	itemCnt := 0
	respCnt := 0
	for {
		n, rErr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if len(carry) > 0 {
				combined := make([]byte, len(carry)+n)
				copy(combined, carry)
				copy(combined[len(carry):], chunk)
				chunk = combined
			}
			itemCnt += bytes.Count(chunk, markerItemCompleted)
			respCnt += bytes.Count(chunk, markerResponseItem)
			if len(chunk) > 32 {
				carry = append(carry[:0], chunk[len(chunk)-32:]...)
			} else {
				carry = append(carry[:0], chunk...)
			}
		}
		if rErr != nil {
			break
		}
	}
	steps := itemCnt
	if steps == 0 {
		steps = respCnt
	}

	rolloutStepCountMu.Lock()
	rolloutStepCountCache[rolloutPath] = rolloutStepCountEntry{
		size:    st.Size(),
		modNano: modNano,
		steps:   steps,
	}
	rolloutStepCountMu.Unlock()
	return steps
}

func notifyCodexListUpdated() {
	codexListNotifyMu.Lock()
	for ch := range codexListNotifiers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	codexListNotifyMu.Unlock()
}

// warmCodexMissingStepCounts concurrently pre-populates exact step counts (and thread cache)
// for threads whose rollout files didn't yield a step count (e.g. SQLite-migrated paginated threads).
func warmCodexMissingStepCounts(c *codex.Client, ids []string) {
	var todo []string
	codexStepWarmingMu.Lock()
	for _, id := range ids {
		if id == "" || codexStepWarming[id] {
			continue
		}
		codexStepWarming[id] = true
		todo = append(todo, id)
	}
	codexStepWarmingMu.Unlock()
	if len(todo) == 0 {
		return
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var updated atomic.Int64
	for _, id := range todo {
		wg.Add(1)
		go func(tid string) {
			defer wg.Done()
			defer func() {
				codexStepWarmingMu.Lock()
				delete(codexStepWarming, tid)
				codexStepWarmingMu.Unlock()
			}()
			sem <- struct{}{}
			defer func() { <-sem }()

			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if ct, err := getOrFetchCodexThread(ctx, c, tid, false); err == nil && ct != nil && len(ct.steps) > 0 {
				updated.Add(1)
			}
		}(id)
	}
	wg.Wait()
	if updated.Load() > 0 {
		notifyCodexListUpdated()
	}
}
