package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"antigravity-mobile/internal/inspector"
	"antigravity-mobile/internal/opencode"

	"github.com/gorilla/websocket"
)

type openCodeModelLimitCacheEntry struct {
	limits    map[string]int64
	updatedAt time.Time
}

var (
	openCodeModelLimitCacheMu sync.Mutex
	openCodeModelLimitCache   = make(map[string]openCodeModelLimitCacheEntry)
)

func (p *Proxy) tryHandleOpenCodeBackend(w http.ResponseWriter, r *http.Request) bool {
	if currentRequestEngine(r) != "opencode" {
		return false
	}
	// These settings and update APIs are owned by the local MCG gateway, not by
	// OpenCode. Let the shared handlers serve them instead of returning
	// OpenCode's 501 fallback (and keep them available when OpenCode is down).
	switch r.URL.Path {
	case "/gateway/hooks", "/gateway/hooks/toggle",
		"/gateway/ai-assist/prefs", "/gateway/ai-assist/models",
		"/gateway/ai-assist/translate", "/gateway/ai-assist/logs":
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/gateway/desktop/") || strings.HasPrefix(r.URL.Path, "/gateway/self/") {
		return false
	}
	client, err := opencode.NewClientFromEnv()
	if err != nil {
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "OpenCode server URL is invalid"})
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	info, err := client.ServerInfo(ctx)
	if err != nil {
		if r.URL.Path == "/gateway/status" {
			writeJSONResponse(w, http.StatusOK, GatewayStatus{Status: "ok", GatewayName: "MCG", GatewayVersion: p.GatewayVersion(), UpstreamReason: "opencode_server_not_connected", Timestamp: time.Now()})
		} else {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "OpenCode 尚未连接，请检查本机 OpenCode 服务"})
		}
		return true
	}
	if r.URL.Path == "/gateway/status" {
		writeJSONResponse(w, http.StatusOK, GatewayStatus{Status: "ok", GatewayName: "MCG", GatewayVersion: p.GatewayVersion(), Upstream: &inspector.InstanceInfo{IsHealthy: true, Version: "opencode-server"}, Timestamp: time.Now()})
		return true
	}
	if r.URL.Path == "/gateway/bootstrap" {
		writeJSONResponse(w, http.StatusOK, map[string]any{"status": map[string]any{"status": "ok", "gateway_name": "MCG", "gateway_version": p.GatewayVersion(), "upstream": map[string]any{"is_healthy": true, "version": "opencode-server"}}, "version": p.GatewayVersion(), "opencode": json.RawMessage(info)})
		return true
	}
	if r.URL.Path == "/gateway/slash-commands" {
		p.handleOpenCodeSlashCommands(w, r, client)
		return true
	}
	if r.URL.Path == "/api/exa.language_server_pb.LanguageServerService/GetAllCascadeTrajectories" {
		p.handleOpenCodeGetAllTrajectories(w, r, client)
		return true
	}
	if r.URL.Path == "/api/exa.language_server_pb.LanguageServerService/DeleteCascadeTrajectory" {
		p.handleOpenCodeDeleteTrajectory(w, r, client)
		return true
	}
	if r.URL.Path == "/api/exa.language_server_pb.LanguageServerService/SendUserCascadeMessage" {
		p.handleOpenCodeSendMessage(w, r, client)
		return true
	}
	if r.URL.Path == "/api/exa.language_server_pb.LanguageServerService/CancelCascadeInvocation" ||
		r.URL.Path == "/api/exa.language_server_pb.LanguageServerService/ForceStopCascadeTree" {
		p.handleOpenCodeStop(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/messages" && r.Method == http.MethodGet {
		p.handleOpenCodeMessages(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/changes" && r.Method == http.MethodPost {
		p.handleOpenCodeCascadeChanges(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/interaction" {
		p.handleOpenCodeInteraction(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/stream" {
		p.handleOpenCodeStream(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/events" {
		p.handleOpenCodeEvents(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/projects" && r.Method == http.MethodGet {
		p.handleOpenCodeProjects(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/models" && (r.Method == http.MethodGet || r.Method == http.MethodPost) {
		p.handleOpenCodeModels(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/mcp" && r.Method == http.MethodGet {
		p.handleOpenCodeMCP(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/skills" && r.Method == http.MethodGet {
		p.handleOpenCodeSkills(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/plugins" && r.Method == http.MethodGet {
		p.handleOpenCodePlugins(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/mcp/connect" && r.Method == http.MethodPost {
		p.handleOpenCodeMCPConnection(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/automations" && r.Method == http.MethodGet {
		p.handleOpenCodeSchedules(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/automations/create" && r.Method == http.MethodPost {
		p.handleOpenCodeScheduleCreate(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/opencode/automations/manage" && r.Method == http.MethodPost {
		p.handleOpenCodeScheduleAction(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/tasks/background" && r.Method == http.MethodGet {
		p.handleOpenCodeJobs(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/new" {
		p.handleOpenCodeCreateCascade(w, r, client)
		return true
	}
	if r.URL.Path == "/gateway/cascade/task/stop" {
		p.handleOpenCodeStop(w, r, client)
		return true
	}
	writeJSONResponse(w, http.StatusNotImplemented, map[string]any{"error": "OpenCode route is not yet mapped to the shared gateway contract"})
	return true
}

// handleOpenCodeSlashCommands adapts OpenCode's native command and skill
// registries to the mobile gateway contract. OpenCode keeps these registries
// location-scoped, so an active conversation is resolved before listing them.
func (p *Proxy) handleOpenCodeSlashCommands(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var request struct {
		CascadeID    string `json:"cascadeId"`
		WorkspaceURI string `json:"workspaceUri"`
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
	if request.CascadeID == "" {
		request.CascadeID = strings.TrimSpace(r.URL.Query().Get("conversationId"))
	}
	if request.WorkspaceURI == "" {
		request.WorkspaceURI = strings.TrimSpace(r.URL.Query().Get("workspaceUri"))
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	directory := openCodeConversationDirectory(ctx, client, request.CascadeID)
	if directory == "" && strings.HasPrefix(request.WorkspaceURI, "file:") {
		if localPath, err := fileURIToLocalPath(request.WorkspaceURI); err == nil {
			directory = localPath
		}
	}

	commandsRaw, commandsErr := client.Commands(ctx, directory)
	skillsRaw, skillsErr := client.Skills(ctx, directory)
	if commandsErr != nil && skillsErr != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode commands unavailable"})
		return
	}
	type commandInfo struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	type skillInfo struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Path        string `json:"path"`
	}
	var commandsResponse struct {
		Data []commandInfo `json:"data"`
	}
	var skillsResponse struct {
		Data []skillInfo `json:"data"`
	}
	if commandsErr == nil {
		_ = json.Unmarshal(commandsRaw, &commandsResponse)
	}
	if skillsErr == nil {
		_ = json.Unmarshal(skillsRaw, &skillsResponse)
	}
	options := make([]SlashCommandOption, 0, len(commandsResponse.Data)+len(skillsResponse.Data)+1)
	seen := make(map[string]bool)
	for _, command := range commandsResponse.Data {
		name := strings.TrimSpace(command.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		options = append(options, SlashCommandOption{Name: name, Title: name, Description: command.Description, Icon: "terminal", Kind: "system"})
	}
	if !seen["compact"] {
		options = append(options, SlashCommandOption{Name: "compact", Title: "compact", Description: "Compact the current session context", Icon: "collapse_all", Kind: "system"})
	}
	for _, skill := range skillsResponse.Data {
		name := strings.TrimSpace(skill.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		options = append(options, SlashCommandOption{Name: name, Title: name, Description: skill.Description, Icon: "auto_awesome", Kind: "skill", DefinitionPath: skill.Path})
	}
	sort.SliceStable(options, func(i, j int) bool {
		if options[i].Kind != options[j].Kind {
			return options[i].Kind == "system"
		}
		return strings.ToLower(options[i].Name) < strings.ToLower(options[j].Name)
	})
	writeJSONResponse(w, http.StatusOK, map[string]any{"commands": options})
}

func (p *Proxy) handleOpenCodeDeleteTrajectory(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var request struct {
		CascadeID string `json:"cascadeId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&request); err != nil || strings.TrimSpace(request.CascadeID) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "cascadeId is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := client.DeleteSession(ctx, request.CascadeID); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode could not delete the session"})
		return
	}
	p.invalidateAllTrajectories()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleOpenCodeMCP(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	directory := openCodeConversationDirectory(ctx, client, r.URL.Query().Get("conversationId"))
	raw, err := client.MCPServers(ctx, directory)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode MCP status unavailable"})
		return
	}
	var response struct {
		Data []struct {
			Name          string          `json:"name"`
			Status        json.RawMessage `json:"status"`
			IntegrationID string          `json:"integrationID"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode MCP status response is invalid"})
		return
	}
	states := make([]map[string]any, 0, len(response.Data))
	for _, server := range response.Data {
		var statusName, statusError string
		if len(server.Status) > 0 && server.Status[0] == '"' {
			_ = json.Unmarshal(server.Status, &statusName)
		} else {
			var status struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			}
			_ = json.Unmarshal(server.Status, &status)
			statusName, statusError = status.Status, status.Error
		}
		gatewayStatus := "MCP_SERVER_STATUS_ERROR"
		needsSignIn := false
		switch strings.ToLower(statusName) {
		case "connected":
			gatewayStatus = "MCP_SERVER_STATUS_READY"
		case "pending":
			gatewayStatus = "MCP_SERVER_STATUS_STARTING"
		case "disabled":
			gatewayStatus = "MCP_SERVER_STATUS_DISABLED"
		case "needs_auth":
			gatewayStatus = "MCP_SERVER_STATUS_ERROR"
			needsSignIn = true
		case "failed":
			gatewayStatus = "MCP_SERVER_STATUS_ERROR"
		}
		state := map[string]any{
			"spec":              map[string]any{"serverName": server.Name},
			"status":            gatewayStatus,
			"needsPluginSignIn": needsSignIn,
		}
		if statusError != "" {
			state["error"] = statusError
		}
		states = append(states, state)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"states": states})
}

func (p *Proxy) handleOpenCodeSkills(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	directory := openCodeConversationDirectory(ctx, client, r.URL.Query().Get("conversationId"))
	raw, err := client.Skills(ctx, directory)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode skills unavailable"})
		return
	}
	var response struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Location    string `json:"location"`
			Content     string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode skills response is invalid"})
		return
	}
	skills := make([]map[string]any, 0, len(response.Data))
	for _, skill := range response.Data {
		path := skill.Path
		if path == "" {
			path = skill.Location
		}
		name := skill.Name
		if name == "" {
			name = skill.ID
		}
		skills = append(skills, map[string]any{
			"name": name, "description": skill.Description, "path": path, "content": skill.Content,
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"skills": skills})
}

func (p *Proxy) handleOpenCodePlugins(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.Plugins(ctx)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode plugins unavailable"})
		return
	}
	var response struct {
		Data []struct {
			ID     string `json:"id"`
			Source struct {
				Type    string `json:"type"`
				Target  string `json:"target"`
				Version string `json:"version"`
				Path    string `json:"path"`
			} `json:"source"`
			State struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode plugins response is invalid"})
		return
	}
	plugins := make([]map[string]any, 0, len(response.Data))
	for _, plugin := range response.Data {
		id := plugin.ID
		if id == "" {
			id = plugin.Source.Target
		}
		if id == "" {
			id = plugin.Source.Path
		}
		if id == "" {
			continue
		}
		plugins = append(plugins, map[string]any{
			"id": id, "name": id, "version": plugin.Source.Version,
			"kind": plugin.Source.Type, "installed": true,
			"enabled":    strings.EqualFold(plugin.State.Status, "active"),
			"authStatus": plugin.State.Status, "authReason": plugin.State.Error,
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"plugins": plugins, "providers": []any{}, "permissionGrants": []any{}, "marketplaceDisabled": true, "pluginsDisabled": false})
}

func (p *Proxy) handleOpenCodeMCPConnection(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	var request struct {
		Name      string `json:"name"`
		Connected bool   `json:"connected"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&request); err != nil || strings.TrimSpace(request.Name) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "MCP server name is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := client.SetMCPConnection(ctx, request.Name, request.Connected); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode MCP connection change failed"})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func openCodeMillisTime(value int64) string {
	if value <= 0 {
		return ""
	}
	return time.UnixMilli(value).UTC().Format(time.RFC3339Nano)
}

func (p *Proxy) handleOpenCodeSchedules(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.Schedules(ctx)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode schedules unavailable"})
		return
	}
	var response struct {
		Data []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			SessionID string `json:"sessionID"`
			When      struct {
				Type  string          `json:"type"`
				Cron  string          `json:"cron"`
				At    string          `json:"at"`
				In    json.RawMessage `json:"in"`
				Every json.RawMessage `json:"every"`
			} `json:"when"`
			Timezone string `json:"tz"`
			Action   struct {
				Prompt string `json:"prompt"`
			} `json:"action"`
			Status      string `json:"status"`
			NextDueAt   int64  `json:"nextDueAt"`
			LastFiredAt int64  `json:"lastFiredAt"`
			LastOutput  string `json:"lastOutput"`
			RunCount    int64  `json:"runCount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode schedules response is invalid"})
		return
	}
	items := make([]map[string]any, 0, len(response.Data))
	for _, schedule := range response.Data {
		cron := schedule.When.Cron
		if cron == "" {
			switch schedule.When.Type {
			case "at":
				cron = "at " + schedule.When.At
			case "every":
				cron = "every " + string(schedule.When.Every)
			case "in":
				cron = "in " + string(schedule.When.In)
			}
		}
		status := "STOPPED"
		if strings.EqualFold(schedule.Status, "active") {
			status = "READY"
		}
		items = append(items, map[string]any{
			"id": schedule.ID, "name": schedule.Name, "description": "OpenCode 原生定时任务",
			"status": status, "enabled": status == "READY", "cronExpression": cron,
			"timeZone": schedule.Timezone, "prompt": schedule.Action.Prompt,
			"lastRunAt": openCodeMillisTime(schedule.LastFiredAt), "nextRunAt": openCodeMillisTime(schedule.NextDueAt),
			"lastError": "", "sessionID": schedule.SessionID, "runCount": schedule.RunCount,
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"automations": items, "events": []any{}})
}

func (p *Proxy) handleOpenCodeScheduleAction(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	var request struct {
		SidecarID string `json:"sidecarId"`
		Action    string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&request); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid schedule action"})
		return
	}
	action := map[string]string{"start": "resume", "stop": "pause", "resume": "resume", "pause": "pause"}[request.Action]
	if request.Action == "delete" {
		action = "delete"
	}
	if action == "" {
		writeJSONResponse(w, http.StatusNotImplemented, map[string]any{"error": "OpenCode does not expose this schedule action"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := client.ScheduleAction(ctx, request.SidecarID, action); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode schedule action failed"})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleOpenCodeScheduleCreate(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	var request struct {
		Name      string `json:"name"`
		Cron      string `json:"cron"`
		Prompt    string `json:"prompt"`
		SessionID string `json:"sessionId"`
		TimeZone  string `json:"timeZone"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&request); err != nil || strings.TrimSpace(request.SessionID) == "" || strings.TrimSpace(request.Prompt) == "" || strings.TrimSpace(request.Cron) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "OpenCode schedule requires a session, prompt, and cron expression"})
		return
	}
	when := map[string]any{"cron": request.Cron}
	if strings.TrimSpace(request.TimeZone) != "" {
		when["tz"] = request.TimeZone
	}
	payload := map[string]any{"sessionID": request.SessionID, "name": strings.TrimSpace(request.Name), "when": when, "prompt": request.Prompt}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.CreateSchedule(ctx, payload)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode schedule creation failed"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (p *Proxy) handleOpenCodeJobs(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.Jobs(ctx)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode jobs unavailable"})
		return
	}
	var response struct {
		Data []struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			SessionID string `json:"sessionID"`
			Status    string `json:"status"`
			Title     string `json:"title"`
			Command   string `json:"command"`
			Started   int64  `json:"time.started"`
			Time      struct {
				Started int64 `json:"started"`
			} `json:"time"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Model       string `json:"model"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode jobs response is invalid"})
		return
	}
	tasks := make([]map[string]any, 0, len(response.Data))
	for _, job := range response.Data {
		if !strings.EqualFold(job.Status, "running") {
			continue
		}
		title := job.Title
		if title == "" {
			title = job.Description
		}
		command := job.Command
		if command == "" {
			command = job.Description
		}
		if command == "" && job.Path != "" {
			command = job.Path
			if job.Model != "" {
				command += " · " + job.Model
			}
		}
		started := job.Time.Started
		tasks = append(tasks, map[string]any{
			"conversationId": job.SessionID, "conversationTitle": job.SessionID,
			"taskId": job.ID, "toolName": job.Kind, "toolSummary": title,
			"commandLine": command, "startTime": openCodeMillisTime(started), "logUri": "",
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func openCodeConversationDirectory(ctx context.Context, client *opencode.Client, conversationID string) string {
	if strings.TrimSpace(conversationID) == "" {
		return ""
	}
	raw, err := client.Session(ctx, conversationID)
	if err != nil {
		return ""
	}
	var response struct {
		Data struct {
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return ""
	}
	return strings.TrimSpace(response.Data.Location.Directory)
}

func (p *Proxy) handleOpenCodeProjects(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.Projects(ctx)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode project list unavailable"})
		return
	}
	var projects []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Canonical string `json:"canonical"`
	}
	if err := json.Unmarshal(raw, &projects); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode returned an invalid project list"})
		return
	}
	result := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		path := strings.TrimSpace(project.Canonical)
		if project.ID == "" || path == "" {
			continue
		}
		name := strings.TrimSpace(project.Name)
		if name == "" {
			name = filepath.Base(path)
		}
		result = append(result, map[string]any{
			"id": project.ID, "name": name, "path": path,
			"uri": pathToFileURI(path), "sessionCount": 0, "backend": "opencode",
		})
	}
	writeJSONResponse(w, http.StatusOK, result)
}

func (p *Proxy) handleOpenCodeStop(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		CascadeID string `json:"cascadeId"`
	}
	if json.NewDecoder(body).Decode(&req) != nil || strings.TrimSpace(req.CascadeID) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing cascadeId"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	response, err := client.InterruptSession(ctx, req.CascadeID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode could not stop the session"})
		return
	}
	var interruptResult struct {
		Interrupted *bool `json:"interrupted"`
		Data        *struct {
			Interrupted *bool `json:"interrupted"`
		} `json:"data"`
	}
	if json.Unmarshal(response, &interruptResult) == nil {
		interrupted := interruptResult.Interrupted
		if interrupted == nil && interruptResult.Data != nil {
			interrupted = interruptResult.Data.Interrupted
		}
		if interrupted != nil && !*interrupted {
			writeJSONResponse(w, http.StatusConflict, map[string]any{"error": "OpenCode session has no active execution"})
			return
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "result": response})
}

func (p *Proxy) handleOpenCodeCreateCascade(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		if ref := r.Header.Get("Referer"); ref != "" {
			if parsed, err := url.Parse(ref); err == nil {
				origin = parsed.Scheme + "://" + parsed.Host
			}
		}
	}
	if origin != "" && !IsAllowedOrigin(origin, r.Host) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "untrusted origin"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req CreateCascadeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid create-session payload"})
		return
	}
	clientMsgID := strings.TrimSpace(r.Header.Get("X-Client-Message-Id"))
	if clientMsgID == "" {
		clientMsgID = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if clientMsgID != "" {
		if existingID := p.getCascadeDedup(clientMsgID, 60*time.Second); existingID != "" {
			writeJSONResponse(w, http.StatusOK, CreateCascadeResponse{CascadeID: existingID, Status: "ok"})
			return
		}
	}

	projectID := strings.TrimSpace(req.ProjectID)
	workspace := strings.TrimSpace(req.WorkspaceURI)
	if strings.HasPrefix(workspace, "project://") {
		if projectID == "" {
			projectID = strings.TrimSpace(strings.TrimPrefix(workspace, "project://"))
		}
		workspace = ""
	}
	var directory string
	if workspace != "" && workspace != "file://" {
		if isRemoteURI(workspace) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "OpenCode sessions require a local workspace directory"})
			return
		}
		directory = uriToPath(workspace)
	}
	if directory == "" && projectID != "" && projectID != "outside-of-project" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		projectsRaw, err := client.Projects(ctx)
		cancel()
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode project list unavailable"})
			return
		}
		var projects []struct {
			ID        string `json:"id"`
			Canonical string `json:"canonical"`
		}
		if json.Unmarshal(projectsRaw, &projects) != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode returned an invalid project list"})
			return
		}
		for _, project := range projects {
			if project.ID == projectID {
				directory = strings.TrimSpace(project.Canonical)
				break
			}
		}
		if directory == "" {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"error": "OpenCode project was not found"})
			return
		}
	}
	if directory != "" {
		validated, err := validateWorkspaceDir(directory, false)
		if err != nil {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		directory = validated
	}

	payload := map[string]any{}
	if directory != "" {
		payload["location"] = map[string]string{"directory": directory}
	}
	if modelRef := strings.TrimSpace(req.Model); modelRef != "" {
		providerID, modelID, variant, ok := parseOpenCodeModelRef(modelRef)
		if !ok {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid OpenCode model ID"})
			return
		}
		model := map[string]string{"providerID": providerID, "id": modelID}
		if variant != "" {
			model["variant"] = variant
		}
		payload["model"] = model
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	createdRaw, err := client.CreateSession(ctx, payload)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, CreateCascadeResponse{Status: "error", Error: "OpenCode could not create the session"})
		return
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(createdRaw, &created) != nil || strings.TrimSpace(created.Data.ID) == "" {
		writeJSONResponse(w, http.StatusBadGateway, CreateCascadeResponse{Status: "error", Error: "OpenCode returned an invalid session"})
		return
	}
	sessionID := created.Data.ID
	if clientMsgID != "" {
		p.setCascadeDedup(clientMsgID, sessionID)
	}
	if prompt := strings.TrimSpace(req.Prompt); prompt != "" {
		promptPayload := map[string]any{"text": prompt}
		if clientMsgID != "" {
			promptPayload["id"] = openCodeMessageID(clientMsgID)
		}
		if _, err := client.Prompt(ctx, sessionID, promptPayload); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, CreateCascadeResponse{CascadeID: sessionID, Status: "error", Error: "OpenCode created the session but did not accept its initial prompt"})
			return
		}
	}
	p.invalidateAllTrajectories()
	writeJSONResponse(w, http.StatusOK, CreateCascadeResponse{CascadeID: sessionID, Status: "ok"})
}

func (p *Proxy) handleOpenCodeModels(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	raw, err := client.Models(ctx)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode model list unavailable"})
		return
	}
	var response struct {
		Data []struct {
			ID           string `json:"id"`
			ModelID      string `json:"modelID"`
			ProviderID   string `json:"providerID"`
			Name         string `json:"name"`
			Enabled      bool   `json:"enabled"`
			Capabilities struct {
				Input []string `json:"input"`
			} `json:"capabilities"`
			Limit struct {
				Context int64 `json:"context"`
			} `json:"limit"`
			Variants []struct {
				ID string `json:"id"`
			} `json:"variants"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode returned an invalid model list"})
		return
	}
	models := make([]ModelOption, 0, len(response.Data))
	for _, model := range response.Data {
		providerID, modelID := strings.TrimSpace(model.ProviderID), strings.TrimSpace(model.ModelID)
		if providerID == "" || modelID == "" || !model.Enabled {
			continue
		}
		name := strings.TrimSpace(model.Name)
		if name == "" {
			name = modelID
		}
		supportsImages := false
		for _, modality := range model.Capabilities.Input {
			if strings.EqualFold(modality, "image") {
				supportsImages = true
				break
			}
		}
		base := ModelOption{ID: providerID + "/" + modelID, Name: name, Provider: "other", Tag: providerID, SupportsImages: supportsImages, MaxTokens: model.Limit.Context}
		if len(model.Variants) == 0 {
			models = append(models, base)
		}
		for _, variant := range model.Variants {
			variantID := strings.TrimSpace(variant.ID)
			if variantID == "" {
				continue
			}
			variantOption := base
			variantOption.ID += "#" + variantID
			variantOption.Name = name + " (" + variantID + ")"
			variantOption.Thinking = true
			models = append(models, variantOption)
		}
	}
	sort.SliceStable(models, func(i, j int) bool {
		leftProvider, _, _, _ := parseOpenCodeModelRef(models[i].ID)
		rightProvider, _, _, _ := parseOpenCodeModelRef(models[j].ID)
		if leftProvider != rightProvider {
			return leftProvider < rightProvider
		}
		return strings.ToLower(models[i].Name) < strings.ToLower(models[j].Name)
	})
	defaults := map[string]string{}
	for _, model := range models {
		lower := strings.ToLower(model.ID)
		kind := "other"
		switch {
		case strings.Contains(lower, "claude"):
			kind = "claude"
		case strings.Contains(lower, "gemini"):
			kind = "gemini"
		case strings.Contains(lower, "orchestrator") || strings.Contains(lower, "orch"):
			kind = "orchestrator"
		}
		if defaults[kind] == "" {
			defaults[kind] = model.ID
		}
	}
	if len(models) > 0 {
		if defaults["other"] == "" {
			defaults["other"] = models[0].ID
		}
		if defaults["gemini"] == "" {
			defaults["gemini"] = models[0].ID
		}
		if defaults["claude"] == "" {
			defaults["claude"] = models[0].ID
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"models": models, "defaults": defaults, "defaultModelId": firstOpenCodeModelID(models), "live": true})
}

func firstOpenCodeModelID(models []ModelOption) string {
	if len(models) == 0 {
		return ""
	}
	return models[0].ID
}

func (p *Proxy) handleOpenCodeEvents(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	conn, err := gatewayWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stream, err := client.EventStream(ctx)
	if err != nil {
		_ = conn.WriteJSON(eventsFrame{Type: "error", TS: time.Now().UnixMilli()})
		return
	}
	defer stream.Close()

	rev := uint64(time.Now().UnixMilli())
	if err := conn.WriteJSON(eventsFrame{Type: "hello", Rev: rev, TS: time.Now().UnixMilli(), Desktop: "ok"}); err != nil {
		return
	}
	events := make(chan struct{}, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		scanner := bufio.NewScanner(stream)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		hasData := false
		eventType := ""
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if hasData && eventType != "server.connected" {
					select {
					case events <- struct{}{}:
					default:
					}
				}
				hasData = false
				eventType = ""
				continue
			}
			if strings.HasPrefix(line, "data:") {
				hasData = true
			} else if strings.HasPrefix(line, "event:") {
				eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
		}
	}()

	beat := time.NewTicker(10 * time.Second)
	defer beat.Stop()
	var debounce *time.Timer
	var debounceCh <-chan time.Time
	for {
		select {
		case <-r.Context().Done():
			return
		case <-readDone:
			return
		case <-events:
			if debounce == nil {
				debounce = time.NewTimer(250 * time.Millisecond)
				debounceCh = debounce.C
			} else {
				if !debounce.Stop() {
					select {
					case <-debounce.C:
					default:
					}
				}
				debounce.Reset(250 * time.Millisecond)
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			rev = uint64(nextEngineRev())
			if conn.WriteJSON(eventsFrame{Type: "changed", Rev: rev, TS: time.Now().UnixMilli(), Desktop: "ok"}) != nil {
				return
			}
		case <-beat.C:
			if conn.WriteJSON(eventsFrame{Type: "beat", Rev: rev, TS: time.Now().UnixMilli(), Desktop: "ok"}) != nil {
				return
			}
		}
	}
}

func (p *Proxy) handleOpenCodeStream(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("cascadeId"))
	if sessionID == "" {
		http.Error(w, "missing cascadeId", http.StatusBadRequest)
		return
	}
	conn, err := gatewayWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stream, streamErr := client.EventStream(ctx)
	if streamErr == nil {
		defer stream.Close()
	}
	events := make(chan struct{}, 1)
	readDone := make(chan struct{})
	if streamErr == nil {
		go func() {
			defer close(readDone)
			scanner := bufio.NewScanner(stream)
			scanner.Buffer(make([]byte, 4096), 1<<20)
			var dataLines []string
			eventType := ""
			for scanner.Scan() {
				line := scanner.Text()
				if line == "" {
					if len(dataLines) > 0 && openCodeEventMatchesSession(strings.Join(dataLines, "\n"), eventType, sessionID) {
						select {
						case events <- struct{}{}:
						default:
						}
					}
					dataLines = dataLines[:0]
					eventType = ""
					continue
				}
				if strings.HasPrefix(line, "data:") {
					dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
				} else if strings.HasPrefix(line, "event:") {
					eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				}
			}
		}()
	} else {
		readDone = nil
	}

	sendSnapshot := func(frameType string) error {
		snapshotCtx, snapshotCancel := context.WithTimeout(ctx, 8*time.Second)
		defer snapshotCancel()
		payload, err := buildOpenCodeSnapshot(snapshotCtx, client, sessionID)
		if err != nil {
			return conn.WriteJSON(map[string]any{"type": "retry", "cascadeId": sessionID})
		}
		applyOpenCodeMessageWindow(payload, r.URL.Query())
		payload["type"] = frameType
		return conn.WriteJSON(payload)
	}
	if err := sendSnapshot("init"); err != nil {
		return
	}

	refreshTicker := time.NewTicker(250 * time.Millisecond)
	defer refreshTicker.Stop()
	pollTicker := time.NewTicker(2 * time.Second)
	defer pollTicker.Stop()
	pingTicker := time.NewTicker(20 * time.Second)
	defer pingTicker.Stop()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			readDone = nil
			stream = nil
		case <-events:
			dirty = true
		case <-refreshTicker.C:
			if dirty {
				dirty = false
				if err := sendSnapshot("update"); err != nil {
					return
				}
			}
		case <-pollTicker.C:
			if err := sendSnapshot("update"); err != nil {
				return
			}
		case <-pingTicker.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

func openCodeEventMatchesSession(data, eventType, sessionID string) bool {
	var event map[string]any
	if json.Unmarshal([]byte(data), &event) != nil {
		return strings.HasPrefix(eventType, "session.")
	}
	typ, _ := event["type"].(string)
	if typ == "" {
		typ = eventType
	}
	properties, _ := event["properties"].(map[string]any)
	if properties == nil {
		properties = event
	}
	var scan func(any, bool) bool
	scan = func(value any, sessionScope bool) bool {
		switch node := value.(type) {
		case map[string]any:
			for key, child := range node {
				lower := strings.ToLower(key)
				if (lower == "sessionid" || lower == "session_id") && child == sessionID {
					return true
				}
				if sessionScope && lower == "id" && child == sessionID {
					return true
				}
				childScope := sessionScope || lower == "info" || lower == "session"
				if scan(child, childScope) {
					return true
				}
			}
		case []any:
			for _, child := range node {
				if scan(child, sessionScope) {
					return true
				}
			}
		}
		return false
	}
	return strings.HasPrefix(typ, "session.") && scan(properties, true) || scan(properties, false)
}

func (p *Proxy) handleOpenCodeSendMessage(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	const maxPromptBodyBytes = 32 << 20
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPromptBodyBytes+1))
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid message payload"})
		return
	}
	if len(body) > maxPromptBodyBytes {
		writeJSONResponse(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "OpenCode message attachments are too large"})
		return
	}
	var req struct {
		CascadeID       string `json:"cascadeId"`
		ClientMessageID string `json:"clientMessageId"`
		Model           string `json:"model"`
		Delivery        int    `json:"deliveryStrategy"`
		Media           []any  `json:"media"`
		AttachmentIDs   []any  `json:"mediaAttachmentIds"`
		Attachments     []any  `json:"attachments"`
		Items           []struct {
			Text string `json:"text"`
			Item *struct {
				SlashCommand *struct {
					Info *struct {
						Name string `json:"name"`
					} `json:"info"`
				} `json:"slashCommand"`
			} `json:"item"`
		} `json:"items"`
		CascadeConfig struct {
			PlannerConfig struct {
				RequestedModel struct {
					Model string `json:"model"`
				} `json:"requestedModel"`
			} `json:"plannerConfig"`
		} `json:"cascadeConfig"`
	}
	if json.Unmarshal(body, &req) != nil || strings.TrimSpace(req.CascadeID) == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid SendUserCascadeMessage payload"})
		return
	}
	files, err := openCodePromptFiles(req.Media, req.AttachmentIDs, req.Attachments)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var parts []string
	var slashNames []string
	for _, item := range req.Items {
		if sc := item.Item; sc != nil && sc.SlashCommand != nil && sc.SlashCommand.Info != nil && strings.TrimSpace(sc.SlashCommand.Info.Name) != "" {
			name := strings.TrimSpace(sc.SlashCommand.Info.Name)
			slashNames = append(slashNames, name)
			parts = append(parts, "/"+name)
		}
		if text := strings.TrimSpace(item.Text); text != "" {
			parts = append(parts, text)
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" && len(files) == 0 {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "message text is empty"})
		return
	}
	payload := map[string]any{"text": text, "delivery": "steer", "files": files}
	if req.Delivery == 2 {
		payload["delivery"] = "queue"
	}
	if strings.TrimSpace(req.ClientMessageID) != "" {
		payload["id"] = openCodeMessageID(req.ClientMessageID)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	modelRef := strings.TrimSpace(req.Model)
	if modelRef == "" {
		modelRef = strings.TrimSpace(req.CascadeConfig.PlannerConfig.RequestedModel.Model)
	}
	if modelRef != "" {
		providerID, modelID, variant, ok := parseOpenCodeModelRef(modelRef)
		if !ok {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid OpenCode model ID"})
			return
		}
		if err := client.SwitchModel(ctx, req.CascadeID, providerID, modelID, variant); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode could not switch the session model"})
			return
		}
	}
	if len(slashNames) > 1 {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "请每次选择一个 OpenCode 命令或技能"})
		return
	}
	if len(slashNames) == 1 {
		name := slashNames[0]
		arguments := openCodeSlashArguments(text, name)
		if strings.EqualFold(name, "compact") && strings.TrimSpace(arguments) == "" && len(files) == 0 {
			if _, err := client.CompactSession(ctx, req.CascadeID, map[string]any{"id": nil, "delivery": "steer"}); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode could not compact the session"})
				return
			}
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true, "compacted": true})
			return
		}
		// Resolve the native registries so custom commands use the command
		// endpoint and skills are attached to the prompt with their real ID.
		directory := openCodeConversationDirectory(ctx, client, req.CascadeID)
		var commandList struct {
			Data []struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		var skillList struct {
			Data []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		}
		if commandsRaw, listErr := client.Commands(ctx, directory); listErr == nil {
			_ = json.Unmarshal(commandsRaw, &commandList)
		}
		isNativeCommand := false
		for _, command := range commandList.Data {
			if strings.EqualFold(command.Name, name) {
				isNativeCommand = true
				break
			}
		}
		delivery := "steer"
		if req.Delivery == 2 {
			delivery = "queue"
		}
		if isNativeCommand {
			if err := client.RunCommand(ctx, req.CascadeID, map[string]any{"name": name, "text": arguments, "files": files, "delivery": delivery}); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode did not accept the command"})
				return
			}
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true})
			return
		}
		if skillsRaw, listErr := client.Skills(ctx, directory); listErr == nil {
			_ = json.Unmarshal(skillsRaw, &skillList)
		}
		for _, skill := range skillList.Data {
			if !strings.EqualFold(skill.Name, name) && !strings.EqualFold(skill.ID, name) {
				continue
			}
			if strings.TrimSpace(arguments) == "" && len(files) == 0 {
				if err := client.ActivateSkill(ctx, req.CascadeID, map[string]any{"id": skill.ID}); err != nil {
					writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode did not activate the skill"})
					return
				}
			} else {
				payload["text"] = arguments
				payload["skills"] = []map[string]any{{"id": skill.ID}}
				if _, err := client.Prompt(ctx, req.CascadeID, payload); err != nil {
					writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode did not accept the skill prompt"})
					return
				}
			}
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true})
			return
		}
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "OpenCode command or skill is no longer available: " + name})
		return
	}
	if _, err := client.Prompt(ctx, req.CascadeID, payload); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode did not accept the message"})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true})
}

func openCodeSlashArguments(text, name string) string {
	trimmed := strings.TrimSpace(text)
	prefix := "/" + strings.TrimSpace(name)
	if len(trimmed) < len(prefix) || !strings.EqualFold(trimmed[:len(prefix)], prefix) {
		return trimmed
	}
	if len(trimmed) == len(prefix) {
		return ""
	}
	if !strings.ContainsAny(trimmed[len(prefix):len(prefix)+1], " \t\r\n") {
		return trimmed
	}
	return strings.TrimSpace(trimmed[len(prefix):])
}

func openCodePromptFiles(media, attachmentIDs, attachments []any) ([]map[string]any, error) {
	const maxInlineImageBytes = 20 << 20
	files := make([]map[string]any, 0, len(media)+len(attachmentIDs)+len(attachments))
	for i, raw := range media {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("图片附件格式无效")
		}
		inlineData, _ := item["inlineData"].(string)
		mimeType, _ := item["mimeType"].(string)
		inlineData = strings.TrimSpace(inlineData)
		mimeType = strings.TrimSpace(mimeType)
		if inlineData == "" || !strings.HasPrefix(strings.ToLower(mimeType), "image/") {
			return nil, fmt.Errorf("图片附件格式无效")
		}
		if len(inlineData) > base64.StdEncoding.EncodedLen(maxInlineImageBytes)+4 {
			return nil, fmt.Errorf("图片附件超过 20 MiB 限制")
		}
		decoded, err := base64.StdEncoding.DecodeString(inlineData)
		if err != nil || len(decoded) == 0 {
			return nil, fmt.Errorf("图片数据无效")
		}
		if len(decoded) > maxInlineImageBytes {
			return nil, fmt.Errorf("图片附件超过 20 MiB 限制")
		}
		name := fmt.Sprintf("image-%d", i+1)
		switch strings.ToLower(mimeType) {
		case "image/jpeg", "image/jpg":
			name += ".jpg"
		case "image/png":
			name += ".png"
		case "image/gif":
			name += ".gif"
		case "image/webp":
			name += ".webp"
		}
		files = append(files, map[string]any{
			"uri":  "data:" + mimeType + ";base64," + inlineData,
			"name": name,
		})
	}

	ids := make([]string, 0, len(attachmentIDs)+len(attachments))
	for _, raw := range attachmentIDs {
		id, ok := raw.(string)
		if !ok || strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("附件 ID 格式无效")
		}
		ids = append(ids, strings.TrimSpace(id))
	}
	for _, raw := range attachments {
		var id string
		switch item := raw.(type) {
		case string:
			id = item
		case map[string]any:
			id, _ = item["id"].(string)
		}
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("附件 ID 格式无效")
		}
		ids = append(ids, strings.TrimSpace(id))
	}
	resolved, err := resolveAttachmentRefs(ids)
	if err != nil {
		return nil, err
	}
	for _, attachment := range resolved {
		files = append(files, map[string]any{
			"uri":  openCodeAttachmentFileURI(attachment.Path),
			"name": attachment.Name,
		})
	}
	return files, nil
}

func openCodeAttachmentFileURI(path string) string {
	clean := filepath.ToSlash(strings.TrimSpace(path))
	if len(clean) >= 2 && clean[1] == ':' {
		clean = "/" + clean
	}
	return (&url.URL{Scheme: "file", Path: clean}).String()
}

func parseOpenCodeModelRef(raw string) (providerID, modelID, variant string, ok bool) {
	base, variant, _ := strings.Cut(strings.TrimSpace(raw), "#")
	providerID, modelID, ok = strings.Cut(base, "/")
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	variant = strings.TrimSpace(variant)
	return providerID, modelID, variant, ok && providerID != "" && modelID != ""
}

func openCodeMessageID(raw string) string {
	id := strings.TrimSpace(raw)
	if id != "" && !strings.HasPrefix(id, "msg_") {
		return "msg_" + id
	}
	return id
}

func (p *Proxy) handleOpenCodeMessages(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("cascadeId"))
	if sessionID == "" {
		sessionID = strings.TrimSpace(r.URL.Query().Get("cascade_id"))
	}
	if sessionID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing cascadeId"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	payload, err := buildOpenCodeSnapshot(ctx, client, sessionID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode conversation history unavailable"})
		return
	}
	applyOpenCodeMessageWindow(payload, r.URL.Query())
	writeJSONResponse(w, http.StatusOK, payload)
}

func (p *Proxy) handleOpenCodeCascadeChanges(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req CascadeChangesRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid cascade changes request"})
		return
	}
	req.CascadeID = strings.TrimSpace(req.CascadeID)
	if req.CascadeID == "" || !cascadeIDRe.MatchString(req.CascadeID) {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "cascadeId is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	raw, err := client.SessionDiff(ctx, req.CascadeID)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode session diff unavailable"})
		return
	}
	var response struct {
		Data []struct {
			File      string `json:"file"`
			Before    string `json:"before"`
			After     string `json:"after"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode returned an invalid session diff"})
		return
	}
	result := CascadeChangesResponse{CascadeID: req.CascadeID, Files: make([]CascadeChangesFile, 0, len(response.Data))}
	for _, change := range response.Data {
		file := strings.TrimSpace(change.File)
		if file == "" {
			continue
		}
		filePath := file
		if !filepath.IsAbs(filePath) {
			if sessionRaw, sessionErr := client.Session(ctx, req.CascadeID); sessionErr == nil {
				var session struct {
					Data struct {
						Location struct {
							Directory string `json:"directory"`
						} `json:"location"`
					} `json:"data"`
				}
				if json.Unmarshal(sessionRaw, &session) == nil && session.Data.Location.Directory != "" {
					filePath = filepath.Join(session.Data.Location.Directory, filePath)
				}
			}
		}
		action := "MODIFY"
		if change.Before == "" && change.After != "" {
			action = "CREATE"
		} else if change.After == "" && change.Before != "" {
			action = "DELETE"
		}
		adds, dels := change.Additions, change.Deletions
		lines := openCodeDiffLines(change.Before, change.After)
		if adds == 0 && dels == 0 {
			for _, line := range lines {
				switch line.Type {
				case "INSERT":
					adds++
				case "DELETE":
					dels++
				}
			}
		}
		result.Files = append(result.Files, CascadeChangesFile{
			FileURI: pathToFileURI(filePath), FileName: filepath.Base(filePath), ActionType: action,
			Additions: adds, Deletions: dels, DiffLines: lines,
		})
		result.Additions += adds
		result.Deletions += dels
	}
	result.FileCount = len(result.Files)
	result.HasChanges = result.FileCount > 0
	if req.SummaryOnly {
		writeJSONResponse(w, http.StatusOK, CascadeChangesSummaryResponse{
			CascadeID: result.CascadeID, FromStepIndex: req.FromStepIndex, HasChanges: result.HasChanges,
			FileCount: result.FileCount, Additions: result.Additions, Deletions: result.Deletions,
		})
		return
	}
	applyCascadeChangesPagination(&result, req.Offset, req.Limit)
	writeJSONResponse(w, http.StatusOK, result)
}

func openCodeDiffLines(before, after string) []RevertDiffLine {
	if before == after {
		return nil
	}
	oldLines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(before, "\r\n", "\n"), "\n"), "\n")
	newLines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(after, "\r\n", "\n"), "\n"), "\n")
	if before == "" {
		oldLines = nil
	}
	if after == "" {
		newLines = nil
	}
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd, newEnd := len(oldLines), len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}
	lines := make([]RevertDiffLine, 0, (oldEnd-prefix)+(newEnd-prefix)+2)
	if prefix > 0 {
		lines = append(lines, RevertDiffLine{Type: "UNCHANGED", Text: oldLines[prefix-1]})
	}
	for _, line := range oldLines[prefix:oldEnd] {
		lines = append(lines, RevertDiffLine{Type: "DELETE", Text: line})
	}
	for _, line := range newLines[prefix:newEnd] {
		lines = append(lines, RevertDiffLine{Type: "INSERT", Text: line})
	}
	if oldEnd < len(oldLines) {
		lines = append(lines, RevertDiffLine{Type: "UNCHANGED", Text: oldLines[oldEnd]})
	}
	return lines
}

// OpenCode cursors are consumed server-side; expose the shared offset window so
// Android can load older messages incrementally when the user reaches the top.
func applyOpenCodeMessageWindow(payload map[string]any, query url.Values) {
	windowQuery := make(url.Values, len(query)+1)
	for key, values := range query {
		windowQuery[key] = append([]string(nil), values...)
	}
	if windowQuery.Get("limit") == "" {
		windowQuery.Set("limit", "100")
	}
	steps, hadSteps := payload["steps"]
	applyMessageWindow(payload, windowQuery, nil)
	if hadSteps {
		payload["steps"] = steps
	}
}

func buildOpenCodeSnapshot(ctx context.Context, client *opencode.Client, sessionID string) (map[string]any, error) {
	sessionRaw, err := client.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var sessionResponse struct {
		Data struct {
			Cost   float64 `json:"cost"`
			Title  string  `json:"title"`
			Tokens struct {
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     struct {
					Read int64 `json:"read"`
				} `json:"cache"`
			} `json:"tokens"`
			Time struct {
				Created int64 `json:"created"`
				Updated int64 `json:"updated"`
			} `json:"time"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
			Model struct {
				ID       string `json:"id"`
				Provider string `json:"providerID"`
				Variant  string `json:"variant"`
			} `json:"model"`
		} `json:"data"`
	}
	if err := json.Unmarshal(sessionRaw, &sessionResponse); err != nil {
		return nil, err
	}
	messages := make([]CascadeMessageItem, 0, 100)
	var latestAssistant map[string]any
	var latestAssistantWithUsage map[string]any
	var latestAssistantHasError bool
	cursor := ""
	seenCursors := map[string]bool{}
	const pageSize, maxPages = 100, 100
	for pageIndex := 0; pageIndex < maxPages; pageIndex++ {
		messagesRaw, pageErr := client.MessagesPage(ctx, sessionID, pageSize, cursor)
		if pageErr != nil {
			return nil, pageErr
		}
		var response struct {
			Data   []map[string]any `json:"data"`
			Cursor struct {
				Next string `json:"next"`
			} `json:"cursor"`
		}
		if err := json.Unmarshal(messagesRaw, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			if typ, _ := item["type"].(string); typ == "assistant" {
				latestAssistant = item
				if openCodeMessageHasTokenUsage(item) {
					latestAssistantWithUsage = item
				}
				latestAssistantHasError, _ = openCodeMessageError(item)
			}
			messages = append(messages, mapOpenCodeMessages(item)...)
		}
		if response.Cursor.Next == "" || len(response.Data) == 0 {
			break
		}
		if seenCursors[response.Cursor.Next] {
			return nil, fmt.Errorf("OpenCode repeated a message cursor")
		}
		seenCursors[response.Cursor.Next] = true
		cursor = response.Cursor.Next
		if pageIndex == maxPages-1 {
			return nil, fmt.Errorf("OpenCode conversation exceeds the message history limit")
		}
	}
	active := false
	if activeRaw, activeErr := client.ActiveSessions(ctx); activeErr == nil {
		var activeResponse struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		if json.Unmarshal(activeRaw, &activeResponse) == nil {
			_, active = activeResponse.Data[sessionID]
		}
	}
	status := "CASCADE_RUN_STATUS_IDLE"
	if active {
		status = "CASCADE_RUN_STATUS_RUNNING"
	}
	if !active && latestAssistantHasError {
		status = "CASCADE_RUN_STATUS_ERROR"
	}
	steps := openCodeMessagesToSteps(messages, active)
	turnOutline := buildTurnOutline(messages)
	meterMessage := openCodeMeterMessage(latestAssistant, latestAssistantWithUsage)
	modelData := map[string]any{}
	if model, ok := meterMessage["model"].(map[string]any); ok {
		for key, value := range model {
			modelData[key] = value
		}
	}
	if modelData["providerID"] == nil && sessionResponse.Data.Model.Provider != "" {
		modelData["providerID"] = sessionResponse.Data.Model.Provider
	}
	if modelData["modelID"] == nil && modelData["id"] == nil && sessionResponse.Data.Model.ID != "" {
		modelData["modelID"] = sessionResponse.Data.Model.ID
	}
	meterMessage["model"] = modelData
	if meterMessage["tokens"] == nil {
		meterMessage["tokens"] = map[string]any{}
	}
	title := strings.TrimSpace(sessionResponse.Data.Title)
	if title == "" {
		title = "New session"
	}
	workspaceURI := ""
	if directory := strings.TrimSpace(sessionResponse.Data.Location.Directory); directory != "" {
		workspaceURI = pathToFileURI(directory)
	}
	payload := map[string]any{
		"type": "init", "cascadeId": sessionID, "trajectoryId": sessionID,
		"title": title, "status": status, "hasError": latestAssistantHasError, "isRunning": active,
		"workspaceUri": workspaceURI, "messages": messages, "steps": steps,
		"turnOutline": turnOutline,
		"totalSteps":  len(steps), "stepsOffset": 0, "hasMoreSteps": false,
		"stepCount": len(steps), "rev": nextEngineRev(), "pendingInteraction": openCodePendingInteraction(ctx, client, sessionID),
	}
	model := sessionResponse.Data.Model
	if model.Provider != "" && model.ID != "" {
		modelID := model.Provider + "/" + model.ID
		if model.Variant != "" {
			modelID += "#" + model.Variant
		}
		payload["activeModel"] = modelID
		payload["activeModelName"] = modelID
	}
	usageCtx, usageCancel := context.WithTimeout(ctx, 2*time.Second)
	usageRaw, usageErr := client.SessionContextUsage(usageCtx, sessionID, 3)
	usageCancel()
	meter := buildOpenCodeContextMeter(ctx, client, meterMessage)
	if meter == nil && usageErr == nil {
		meter = &ContextMeterItem{}
	}
	if meter != nil {
		meter.SessionCostUSD = sessionResponse.Data.Cost
		if sessionResponse.Data.Tokens.Input+sessionResponse.Data.Tokens.Output+sessionResponse.Data.Tokens.Reasoning+sessionResponse.Data.Tokens.Cache.Read > 0 {
			meter.SessionInputTokens = sessionResponse.Data.Tokens.Input
			meter.SessionOutputTokens = sessionResponse.Data.Tokens.Output
			meter.SessionThinkingTokens = sessionResponse.Data.Tokens.Reasoning
			meter.SessionCacheReadTokens = sessionResponse.Data.Tokens.Cache.Read
			meter.SessionTotalTokens = meter.SessionInputTokens + meter.SessionOutputTokens + meter.SessionThinkingTokens + meter.SessionCacheReadTokens
			meter.SessionSteps = 0
			for _, message := range messages {
				if message.Type == "agent" {
					meter.SessionSteps++
				}
			}
		}
		if sessionResponse.Data.Time.Created > 0 && sessionResponse.Data.Time.Updated >= sessionResponse.Data.Time.Created {
			meter.SessionDuration = float64(sessionResponse.Data.Time.Updated-sessionResponse.Data.Time.Created) / 1000
		}
		if usageErr == nil && !applyOpenCodeContextUsage(meter, usageRaw) {
			meter.Breakdown = buildMessageContextBreakdown(meter.UsedTokens, messages)
		}
		if usageErr != nil {
			meter.Breakdown = buildMessageContextBreakdown(meter.UsedTokens, messages)
		}
		payload["contextMeter"] = meter
	}
	return payload, nil
}

func openCodeMessageHasTokenUsage(message map[string]any) bool {
	tokens, _ := message["tokens"].(map[string]any)
	if len(tokens) == 0 {
		return false
	}
	cache, _ := tokens["cache"].(map[string]any)
	return openCodeNumber(tokens["input"]) > 0 ||
		openCodeNumber(tokens["output"]) > 0 ||
		openCodeNumber(tokens["reasoning"]) > 0 ||
		openCodeNumber(cache["read"]) > 0 ||
		openCodeNumber(cache["write"]) > 0
}

func openCodeMeterMessage(latest, latestWithUsage map[string]any) map[string]any {
	if latest == nil {
		return make(map[string]any)
	}
	if openCodeMessageHasTokenUsage(latest) || latestWithUsage == nil {
		return latest
	}
	// OpenCode omits usage on an in-flight assistant message. Keep the last
	// completed usage snapshot so polling during a new turn does not zero the ring.
	merged := make(map[string]any, len(latestWithUsage)+2)
	for key, value := range latestWithUsage {
		merged[key] = value
	}
	if model, exists := latest["model"]; exists {
		merged["model"] = model
	}
	return merged
}

func buildOpenCodeContextMeter(ctx context.Context, client *opencode.Client, message map[string]any) *ContextMeterItem {
	if len(message) == 0 {
		return nil
	}
	tokens, _ := message["tokens"].(map[string]any)
	model, _ := message["model"].(map[string]any)
	providerID, _ := model["providerID"].(string)
	modelID, _ := model["modelID"].(string)
	if modelID == "" {
		modelID, _ = model["id"].(string)
	}
	maxTokens := openCodeModelContextLimit(ctx, client, providerID, modelID)
	if maxTokens <= 0 {
		return nil
	}
	inputTokens := openCodeNumber(tokens["input"])
	outputTokens := openCodeNumber(tokens["output"])
	reasoningTokens := openCodeNumber(tokens["reasoning"])
	cache, _ := tokens["cache"].(map[string]any)
	cacheReadTokens := openCodeNumber(cache["read"])
	usedTokens := inputTokens + cacheReadTokens
	percentage := float64(usedTokens) * 100 / float64(maxTokens)
	createdAt := ""
	if timeInfo, ok := message["time"].(map[string]any); ok {
		if created := openCodeNumber(timeInfo["created"]); created > 0 {
			createdAt = time.UnixMilli(created).UTC().Format(time.RFC3339)
		}
	}
	var timeToFirstToken, streamingDuration float64
	if timeInfo, ok := message["time"].(map[string]any); ok {
		created := openCodeNumber(timeInfo["created"])
		firstToken := openCodeNumber(timeInfo["firstToken"])
		streamed := openCodeNumber(timeInfo["streamed"])
		completed := openCodeNumber(timeInfo["completed"])
		if firstToken > 0 {
			if created > 0 && firstToken >= created {
				timeToFirstToken = float64(firstToken-created) / 1000
			}
			streamEnd := streamed
			if streamEnd <= 0 {
				streamEnd = completed
			}
			if streamEnd > firstToken {
				streamingDuration = float64(streamEnd-firstToken) / 1000
			}
		} else {
			// Older OpenCode servers omit firstToken; streamed marks the first token.
			if created > 0 && streamed >= created {
				timeToFirstToken = float64(streamed-created) / 1000
			}
			if streamed > 0 && completed > streamed {
				streamingDuration = float64(completed-streamed) / 1000
			}
		}
	}
	tokensPerSecond := 0.0
	if streamingDuration > 0 && outputTokens > 0 {
		tokensPerSecond = float64(outputTokens) / streamingDuration
	}
	return &ContextMeterItem{
		UsedTokens: usedTokens, MaxTokens: maxTokens, Percentage: percentage,
		InputTokens: inputTokens, OutputTokens: outputTokens, CacheReadTokens: cacheReadTokens,
		ThinkingTokens: reasoningTokens, SessionSteps: 1,
		TimeToFirstToken: timeToFirstToken, StreamingDuration: streamingDuration, TokensPerSecond: tokensPerSecond,
		SessionInputTokens: inputTokens, SessionOutputTokens: outputTokens,
		SessionCacheReadTokens: cacheReadTokens, SessionThinkingTokens: reasoningTokens,
		SessionTotalTokens: usedTokens + outputTokens + reasoningTokens,
		ModelName:          modelID, RequestedModel: modelID, ResponseModel: modelID,
		LastActivityAt: createdAt, IsOverflow: usedTokens > maxTokens,
	}
}

func applyOpenCodeContextUsage(meter *ContextMeterItem, raw json.RawMessage) bool {
	if meter == nil {
		return false
	}
	var response struct {
		Data struct {
			EstimatedTotal int64 `json:"estimatedTotal"`
			Window         struct {
				Measured      int64 `json:"measured"`
				Limit         int64 `json:"limit"`
				LastOutput    int64 `json:"lastOutput"`
				LastReasoning int64 `json:"lastReasoning"`
			} `json:"window"`
			Cache struct {
				Last struct {
					Input     int64 `json:"input"`
					CacheRead int64 `json:"cacheRead"`
				} `json:"last"`
			} `json:"cache"`
			Buckets []struct {
				ID     string `json:"id"`
				Tokens int64  `json:"tokens"`
				Items  []struct {
					Label  string `json:"label"`
					Tokens int64  `json:"tokens"`
					Ref    struct {
						MessageID string `json:"messageID"`
						Kind      string `json:"kind"`
					} `json:"ref"`
				} `json:"items"`
			} `json:"buckets"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Data.Window.Measured <= 0 {
		return false
	}
	used := response.Data.Window.Measured
	maxTokens := response.Data.Window.Limit
	if maxTokens <= 0 {
		maxTokens = meter.MaxTokens
	}
	if maxTokens <= 0 {
		return false
	}
	meter.UsedTokens = used
	meter.MaxTokens = maxTokens
	meter.Percentage = float64(used) * 100 / float64(maxTokens)
	meter.IsOverflow = used > maxTokens
	if meter.InputTokens == 0 {
		meter.InputTokens = response.Data.Cache.Last.Input
		meter.CacheReadTokens = response.Data.Cache.Last.CacheRead
		meter.OutputTokens = response.Data.Window.LastOutput
		meter.ThinkingTokens = response.Data.Window.LastReasoning
	}

	totals := map[string]int64{"tools": 0, "conversation": 0, "thinking": 0, "system_attachments": 0}
	var consumers []ContextTopConsumer
	categoryFor := func(id string) string {
		switch id {
		case "chat":
			return "conversation"
		case "reasoning":
			return "thinking"
		case "baseline", "notices", "compaction", "cm_catalog", "media":
			return "system_attachments"
		default:
			return "tools"
		}
	}
	for _, bucket := range response.Data.Buckets {
		category := categoryFor(bucket.ID)
		tokens := bucket.Tokens
		if tokens < 0 {
			tokens = 0
		}
		totals[category] += tokens
		for _, item := range bucket.Items {
			if item.Tokens <= 0 || item.Label == "" {
				continue
			}
			kind := "tool"
			if item.Ref.Kind == "message" || item.Ref.Kind == "part" {
				kind = "agent"
			}
			consumers = append(consumers, ContextTopConsumer{
				MessageID: item.Ref.MessageID, Kind: kind, Label: item.Label, Tokens: item.Tokens,
			})
		}
	}
	categorySum := totals["tools"] + totals["conversation"] + totals["thinking"] + totals["system_attachments"]
	if categorySum < used {
		totals["system_attachments"] += used - categorySum
	} else if categorySum > used && categorySum > 0 {
		scale := float64(used) / float64(categorySum)
		for key, value := range totals {
			totals[key] = int64(math.Round(float64(value) * scale))
		}
		for i := range consumers {
			consumers[i].Tokens = int64(math.Round(float64(consumers[i].Tokens) * scale))
		}
	}
	order := []string{"tools", "conversation", "thinking", "system_attachments"}
	categories := make([]ContextBreakdownCategory, 0, len(order))
	for _, key := range order {
		if tokens := totals[key]; tokens > 0 {
			categories = append(categories, ContextBreakdownCategory{
				Key: key, Tokens: tokens, Percent: math.Round(float64(tokens)/float64(used)*1000) / 10,
			})
		}
	}
	sort.SliceStable(consumers, func(i, j int) bool { return consumers[i].Tokens > consumers[j].Tokens })
	if len(consumers) > topConsumerMaxItems {
		consumers = consumers[:topConsumerMaxItems]
	}
	meter.Breakdown = &ContextBreakdownSummary{Categories: categories, TopConsumers: consumers}
	return true
}

func openCodeNumber(value any) int64 {
	switch n := value.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		parsed, _ := n.Int64()
		return parsed
	default:
		return 0
	}
}

func openCodeModelContextLimit(ctx context.Context, client *opencode.Client, providerID, modelID string) int64 {
	if client == nil || strings.TrimSpace(modelID) == "" {
		return 0
	}
	serverURL := strings.TrimRight(strings.TrimSpace(os.Getenv(opencode.ServerURLEnv)), "/")
	if serverURL == "" {
		serverURL = opencode.DefaultServerURL
	}
	cacheKey := strings.ToLower(serverURL)
	modelKey := strings.ToLower(strings.TrimSpace(providerID) + "/" + strings.TrimSpace(modelID))
	now := time.Now()
	openCodeModelLimitCacheMu.Lock()
	entry, cached := openCodeModelLimitCache[cacheKey]
	if cached && now.Sub(entry.updatedAt) < 5*time.Minute {
		limit := entry.limits[modelKey]
		openCodeModelLimitCacheMu.Unlock()
		return limit
	}
	openCodeModelLimitCacheMu.Unlock()

	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := client.Models(fetchCtx)
	if err != nil {
		return 0
	}
	var response struct {
		Data []struct {
			ID         string `json:"id"`
			ModelID    string `json:"modelID"`
			ProviderID string `json:"providerID"`
			Limit      struct {
				Context int64 `json:"context"`
			} `json:"limit"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return 0
	}
	limits := make(map[string]int64, len(response.Data))
	for _, item := range response.Data {
		id := strings.TrimSpace(item.ModelID)
		if id == "" {
			id = strings.TrimSpace(item.ID)
		}
		if id == "" || item.Limit.Context <= 0 {
			continue
		}
		limits[strings.ToLower(strings.TrimSpace(item.ProviderID)+"/"+id)] = item.Limit.Context
	}
	openCodeModelLimitCacheMu.Lock()
	openCodeModelLimitCache[cacheKey] = openCodeModelLimitCacheEntry{limits: limits, updatedAt: now}
	limit := limits[modelKey]
	openCodeModelLimitCacheMu.Unlock()
	return limit
}

func openCodeMessagesToSteps(messages []CascadeMessageItem, active bool) []map[string]any {
	steps := make([]map[string]any, 0, len(messages))
	for i, message := range messages {
		metadata := map[string]any{}
		if message.Timestamp != "" {
			metadata["createdAt"] = message.Timestamp
		}
		if message.Type == "user" {
			step := map[string]any{
				"type": "CORTEX_STEP_TYPE_USER_INPUT", "status": "CORTEX_STEP_STATUS_DONE",
				"userInput": map[string]any{"userResponse": message.Text, "items": []map[string]any{{"text": message.Text}}},
			}
			if len(metadata) > 0 {
				step["metadata"] = metadata
			}
			steps = append(steps, step)
			continue
		}
		stepStatus := "CORTEX_STEP_STATUS_DONE"
		if strings.EqualFold(message.Status, "error") {
			stepStatus = "CORTEX_STEP_STATUS_ERROR"
		} else if active && i == len(messages)-1 && message.Role == "assistant" {
			stepStatus = "CORTEX_STEP_STATUS_RUNNING"
		}
		plannerResponse := map[string]any{"response": message.Text, "modifiedResponse": message.Text}
		if message.Thinking != "" {
			plannerResponse["thinking"] = message.Thinking
		}
		step := map[string]any{"type": "CORTEX_STEP_TYPE_PLANNER_RESPONSE", "status": stepStatus, "plannerResponse": plannerResponse}
		if len(metadata) > 0 {
			step["metadata"] = metadata
		}
		steps = append(steps, step)
	}
	return steps
}

func mapOpenCodeMessages(item map[string]any) []CascadeMessageItem {
	id, _ := item["id"].(string)
	typ, _ := item["type"].(string)
	timeMap, _ := item["time"].(map[string]any)
	created, _ := timeMap["created"].(float64)
	timestamp := ""
	if created > 0 {
		timestamp = time.UnixMilli(int64(created)).UTC().Format(time.RFC3339)
	}
	switch typ {
	case "user":
		text, _ := item["text"].(string)
		if id == "" {
			return nil
		}
		return []CascadeMessageItem{{ID: id, Type: "user", Role: "user", Text: text, Content: text, Timestamp: timestamp}}
	case "assistant":
		if id == "" {
			return nil
		}
		content, _ := item["content"].([]any)
		isError, errorText := openCodeMessageError(item)
		// OpenCode may retain an error/finish marker on an assistant message even
		// when the message contains usable visible text (for example, a tool
		// failure followed by the assistant's explanation). A visible answer must
		// stay an assistant message; otherwise mobile renders the whole answer as
		// the red execution-error card.
		hasVisibleText := false
		var mapped []CascadeMessageItem
		var textParts, thinkingParts []string
		var toolDetails []ToolDetailItem
		model, _ := item["model"].(map[string]any)
		modelID, _ := model["modelID"].(string)
		messagePartID := func() string {
			if len(mapped) == 0 {
				return id
			}
			return fmt.Sprintf("%s_mgy_part_%d", id, len(mapped))
		}
		flushText := func() {
			text := strings.Join(textParts, "\n")
			if text == "" && isError && !hasVisibleText {
				text = errorText
			}
			if text == "" {
				return
			}
			mapped = append(mapped, CascadeMessageItem{
				ID: messagePartID(), Type: "agent", Role: "assistant", Text: text, Content: text,
				Timestamp: timestamp, Model: modelID,
				Status: openCodeErrorStatus(isError && !hasVisibleText),
			})
			textParts = nil
		}
		flushTools := func() {
			if len(toolDetails) == 0 && len(thinkingParts) == 0 {
				return
			}
			thinking := strings.Join(thinkingParts, "\n")
			mapped = append(mapped, CascadeMessageItem{
				ID: messagePartID(), Type: "tools", Role: "assistant", Thinking: thinking,
				ToolDetails: append([]ToolDetailItem(nil), toolDetails...), ToolCount: len(toolDetails),
				Timestamp: timestamp, Model: modelID,
			})
			toolDetails = nil
			thinkingParts = nil
		}
		for _, rawPart := range content {
			part, _ := rawPart.(map[string]any)
			switch part["type"] {
			case "text":
				if text, _ := part["text"].(string); text != "" {
					hasVisibleText = true
					textParts = append(textParts, text)
				}
			case "reasoning":
				if text, _ := part["text"].(string); text != "" {
					thinkingParts = append(thinkingParts, text)
				}
			case "tool":
				name, _ := part["name"].(string)
				state, _ := part["state"].(map[string]any)
				input, _ := state["input"].(map[string]any)
				toolStatus, _ := state["status"].(string)
				title, _ := state["title"].(string)
				command, _ := input["command"].(string)
				if strings.TrimSpace(command) == "" {
					command, _ = input["cmd"].(string)
				}
				if strings.TrimSpace(command) == "" {
					command, _ = input["code"].(string)
				}
				output := openCodeToolText(state["output"])
				if output == "" {
					output = openCodeToolText(state["content"])
				}
				status := "running"
				if toolStatus == "completed" {
					status = "done"
				}
				if toolStatus == "error" {
					status = "error"
				}
				kind := openCodeToolKind(name, command)
				// OpenCode's edit tool commonly returns a structured "Success"
				// acknowledgement. It is an operation acknowledgement, not terminal
				// output; keeping it makes the mobile edit row look like a terminal
				// card and exposes raw JSON in the expanded view.
				if kind == "edit" {
					output = ""
				}
				detailTitle := strings.TrimSpace(title)
				if detailTitle == "" && strings.TrimSpace(command) == "" {
					detailTitle = name
				}
				detail := ToolDetailItem{Name: name, Title: detailTitle, Summary: strings.TrimSpace(title), Command: strings.TrimSpace(command), Status: status, Kind: kind, Output: output}
				if kind == "read" || kind == "edit" || kind == "list" {
					if target := openCodeToolFileTarget(input); target != "" {
						detail.FileName = filepath.Base(strings.ReplaceAll(target, `\`, "/"))
						if filepath.IsAbs(target) {
							detail.FileURI = openCodeAttachmentFileURI(target)
						}
					}
				}
				if metadata, ok := state["metadata"].(map[string]any); ok {
					if additions, exists := metadata["additions"]; exists {
						detail.Additions = int(openCodeNumber(additions))
						detail.HasDiffStats = true
					}
					deletions, exists := metadata["deletions"]
					if !exists {
						deletions, exists = metadata["removals"]
					}
					if exists {
						detail.Deletions = int(openCodeNumber(deletions))
						detail.HasDiffStats = true
					}
				}
				if detail.Title == "" {
					detail.Title = name
				}
				toolDetails = append(toolDetails, detail)
			}
		}
		flushTools()
		flushText()
		return mapped
	default:
		return nil
	}
}

func openCodeToolKind(name, command string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch {
	case command != "", name == "bash", name == "shell", name == "execute", name == "run_command":
		return "terminal"
	case name == "edit", name == "write", name == "patch", name == "apply_patch", name == "edit_file", name == "write_file", strings.Contains(name, "replace_file"):
		return "edit"
	case name == "read", name == "read_file", name == "view_file", name == "webfetch", name == "web_fetch":
		return "read"
	case name == "glob", name == "list", name == "list_dir", name == "list_directory":
		return "list"
	case name == "grep", name == "search", strings.Contains(name, "grep"), strings.Contains(name, "search"):
		return "search"
	case strings.HasPrefix(name, "mcp_") || name == "call_mcp_tool" || name == "mcp_tool":
		return "mcp"
	default:
		return "other"
	}
}

func openCodeToolFileTarget(input map[string]any) string {
	for _, key := range []string{"filePath", "path", "file_path", "target", "filename"} {
		if target, ok := input[key].(string); ok && strings.TrimSpace(target) != "" {
			return strings.TrimSpace(target)
		}
	}
	if patch, ok := input["patchText"].(string); ok {
		for _, line := range strings.Split(patch, "\n") {
			line = strings.TrimSpace(line)
			for _, prefix := range []string{"*** Update File:", "*** Add File:", "*** Delete File:"} {
				if strings.HasPrefix(line, prefix) {
					return strings.TrimSpace(strings.TrimPrefix(line, prefix))
				}
			}
		}
	}
	return ""
}

func openCodeErrorStatus(isError bool) string {
	if isError {
		return "error"
	}
	return ""
}

func openCodeMessageError(message map[string]any) (bool, string) {
	if finish, _ := message["finish"].(string); strings.EqualFold(finish, "error") || strings.EqualFold(finish, "failed") {
		return true, "OpenCode assistant response failed"
	}
	rawError, exists := message["error"]
	if !exists || rawError == nil {
		return false, ""
	}
	if raw, ok := rawError.(json.RawMessage); ok && (len(raw) == 0 || string(raw) == "null") {
		return false, ""
	}
	if obj, ok := rawError.(map[string]any); ok {
		if len(obj) == 0 {
			return false, ""
		}
		if text, _ := obj["message"].(string); strings.TrimSpace(text) != "" {
			return true, strings.TrimSpace(text)
		}
		if text, _ := obj["name"].(string); strings.TrimSpace(text) != "" {
			return true, strings.TrimSpace(text)
		}
	}
	if text, ok := rawError.(string); ok && strings.TrimSpace(text) != "" {
		return true, strings.TrimSpace(text)
	}
	return false, ""
}

func openCodeToolText(value any) string {
	var text string
	switch typed := value.(type) {
	case string:
		text = typed
	case nil:
		return ""
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if part := openCodeToolTextStructured(item); strings.TrimSpace(part) != "" {
				parts = append(parts, strings.TrimSpace(part))
			}
		}
		if len(parts) > 0 {
			text = strings.Join(parts, "\n")
		} else {
			encoded, err := json.Marshal(typed)
			if err != nil {
				return ""
			}
			text = string(encoded)
		}
	default:
		if structured := openCodeToolTextStructured(typed); structured != "" {
			text = structured
		} else {
			encoded, err := json.Marshal(typed)
			if err != nil {
				return ""
			}
			text = string(encoded)
		}
	}
	const maxOutput = 6000
	if len(text) > maxOutput {
		text = text[:maxOutput] + "…"
	}
	return text
}

func openCodeToolTextStructured(value any) string {
	obj, ok := value.(map[string]any)
	if !ok {
		if raw, ok := value.(string); ok {
			return raw
		}
		return ""
	}
	for _, key := range []string{"text", "message", "stdout", "stderr"} {
		if text, ok := obj[key].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	for _, key := range []string{"content", "output", "result"} {
		if nested, exists := obj[key]; exists {
			if text := openCodeToolText(nested); strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

func (p *Proxy) handleOpenCodeGetAllTrajectories(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	type sessionRecord struct {
		ID        string `json:"id"`
		ProjectID string `json:"projectID"`
		Title     string `json:"title"`
		Time      struct {
			Created float64 `json:"created"`
			Updated float64 `json:"updated"`
		} `json:"time"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	}
	type sessionPage struct {
		Data   []sessionRecord `json:"data"`
		Cursor struct {
			Next string `json:"next"`
		} `json:"cursor"`
	}
	const maxSessionPages = 100
	sessions := make([]sessionRecord, 0)
	cursor := ""
	seenCursors := make(map[string]struct{})
	seenSessions := make(map[string]struct{})
	for pageIndex := 0; pageIndex < maxSessionPages; pageIndex++ {
		var raw json.RawMessage
		raw, err := client.SessionsPage(ctx, limit, cursor)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode session list unavailable"})
			return
		}
		var page sessionPage
		if err := json.Unmarshal(raw, &page); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode returned an invalid session list"})
			return
		}
		for _, session := range page.Data {
			if session.ID == "" {
				continue
			}
			if _, exists := seenSessions[session.ID]; exists {
				continue
			}
			seenSessions[session.ID] = struct{}{}
			sessions = append(sessions, session)
		}
		nextCursor := strings.TrimSpace(page.Cursor.Next)
		if nextCursor == "" {
			break
		}
		if _, exists := seenCursors[nextCursor]; exists {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode repeated a session cursor"})
			return
		}
		seenCursors[nextCursor] = struct{}{}
		cursor = nextCursor
		if pageIndex == maxSessionPages-1 {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "OpenCode session list exceeds the pagination limit"})
			return
		}
	}

	active := map[string]bool{}
	if raw, activeErr := client.ActiveSessions(ctx); activeErr == nil {
		var response struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &response) == nil {
			for id := range response.Data {
				active[id] = true
			}
		}
	}
	projectNames := map[string]string{}
	if raw, projectErr := client.Projects(ctx); projectErr == nil {
		var projects []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &projects) == nil {
			for _, project := range projects {
				projectNames[project.ID] = project.Name
			}
		}
	}

	stepCounts := make(map[string]int, len(sessions))
	errorStates := make(map[string]bool, len(sessions))
	var countsMu sync.Mutex
	var countsWG sync.WaitGroup
	countSlots := make(chan struct{}, 6)
	for _, session := range sessions {
		if session.ID == "" {
			continue
		}
		countsWG.Add(1)
		go func(sessionID string) {
			defer countsWG.Done()
			select {
			case countSlots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-countSlots }()
			raw, err := client.LatestMessages(ctx, sessionID, 100)
			if err != nil {
				return
			}
			var response struct {
				Data []map[string]any `json:"data"`
			}
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			count := 0
			for _, message := range response.Data {
				if typ, _ := message["type"].(string); typ == "assistant" {
					count++
				}
			}
			hasError := false
			if len(response.Data) > 0 {
				latest := response.Data[0]
				if typ, _ := latest["type"].(string); typ == "assistant" {
					hasError, _ = openCodeMessageError(latest)
				}
			}
			countsMu.Lock()
			stepCounts[sessionID] = count
			errorStates[sessionID] = hasError
			countsMu.Unlock()
		}(session.ID)
	}
	countsWG.Wait()

	summaries := make(map[string]any, len(sessions))
	for _, session := range sessions {
		if session.ID == "" {
			continue
		}
		title := strings.TrimSpace(session.Title)
		if title == "" {
			title = "New session"
		}
		status := "CASCADE_RUN_STATUS_IDLE"
		if active[session.ID] {
			status = "CASCADE_RUN_STATUS_RUNNING"
		} else if errorStates[session.ID] {
			status = "CASCADE_RUN_STATUS_ERROR"
		}
		created := time.UnixMilli(int64(session.Time.Created)).UTC().Format(time.RFC3339)
		updated := time.UnixMilli(int64(session.Time.Updated)).UTC().Format(time.RFC3339)
		var workspaces []map[string]any
		if session.Location.Directory != "" {
			workspaces = []map[string]any{{"workspaceFolderAbsoluteUri": pathToFileURI(session.Location.Directory)}}
		}
		annotations := map[string]any{"archived": false, "title": title}
		if session.ProjectID != "" {
			annotations["projectId"] = session.ProjectID
		}
		summaries[session.ID] = map[string]any{
			"summary": title, "status": status, "hasError": errorStates[session.ID], "stepCount": stepCounts[session.ID],
			"lastModifiedTime": updated, "createdTime": created,
			"workspaces": workspaces, "annotations": annotations,
			"trajectoryMetadata": map[string]any{"projectId": session.ProjectID, "workspaceName": projectNames[session.ProjectID]},
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"trajectorySummaries": summaries})
}

// tryHandleCodexBackend intercepts gateway & RPC routes when the active engine is "codex".
