package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"antigravity-mobile/internal/codex"
	"antigravity-mobile/internal/inspector"

	"github.com/gorilla/websocket"
)

type codexCachedThread struct {
	thread    codex.ThreadSummary
	steps     []map[string]any
	messages  []CascadeMessageItem
	rev       int64
	fetchedAt time.Time
	dirty     bool
}

type codexCachedModels struct {
	payload   map[string]any
	fetchedAt time.Time
}

type codexCachedList struct {
	threads   []codex.ThreadSummary
	fetchedAt time.Time
	dirty     bool
}

var (
	codexOnce           sync.Once
	codexClient         *codex.Client
	codexRevGen         atomic.Int64
	codexStepCountMu    sync.RWMutex
	codexStepCountCache = make(map[string]int)
	codexStepWarmingMu  sync.Mutex
	codexStepWarming    = make(map[string]bool)
	codexListNotifyMu   sync.Mutex
	codexListNotifiers  = make(map[chan struct{}]struct{})

	codexThreadCacheMu sync.RWMutex
	codexThreadCache   = make(map[string]*codexCachedThread)
	codexThreadFetchMu sync.Mutex
	codexThreadFetches = make(map[string]*sync.Mutex)

	codexListCacheMu sync.RWMutex
	codexListCache   codexCachedList

	codexModelsCacheMu sync.RWMutex
	codexModelsCache   codexCachedModels
)

const (
	codexListCacheTTL   = 15 * time.Second
	codexThreadCacheTTL = 5 * time.Minute
	codexModelsCacheTTL = 5 * time.Minute
)

// IsCodexBackendEnabled reports whether Codex dual-engine support is enabled.
// Set MGY_BACKEND=antigravity to completely disable Codex integration.
func IsCodexBackendEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MGY_BACKEND")))
	return v != "antigravity"
}

// IsCodexRequest reports whether the incoming HTTP request is targeting the Codex engine.
func IsCodexRequest(r *http.Request) bool {
	return IsCodexBackendEnabled() && currentRequestEngine(r) == "codex"
}

func nextEngineRev() int64 {
	n := codexRevGen.Add(1)
	if n < 1000 {
		base := time.Now().Unix() * 1000
		if codexRevGen.CompareAndSwap(n, base) {
			return base
		}
		return codexRevGen.Add(1)
	}
	return n
}

func getCodexClient() *codex.Client {
	codexOnce.Do(func() {
		codexClient = codex.NewFederatedClient()
		codexClient.Start()
		go watchCodexCacheInvalidation(codexClient)
	})
	return codexClient
}

func watchCodexCacheInvalidation(c *codex.Client) {
	ch, unsub := c.Subscribe()
	defer unsub()
	for ev := range ch {
		switch ev.Method {
		case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
			if ev.ThreadID != "" {
				codexThreadCacheMu.Lock()
				if ct := codexThreadCache[ev.ThreadID]; ct != nil {
					ct.rev = nextEngineRev()
				}
				codexThreadCacheMu.Unlock()
			}
		case "turn/started", "turn/completed", "item/started", "item/completed", "thread/queue/changed", "item/fileChange/patchUpdated",
			"thread/started", "thread/status/changed", "thread/name/updated",
			"thread/archived", "thread/unarchived", "thread/deleted", "thread/reverted",
			"thread/tokenUsage/updated", "approval/resolved", "serverRequest/resolved",
			"item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/tool/requestUserInput":
			if ev.ThreadID != "" {
				markCodexThreadDirty(ev.ThreadID)
			}
			markCodexListDirty()
		}
	}
}

func markCodexThreadDirty(threadID string) {
	if threadID == "" {
		return
	}
	codexThreadCacheMu.Lock()
	if ct := codexThreadCache[threadID]; ct != nil {
		ct.dirty = true
		ct.rev = nextEngineRev()
	}
	codexThreadCacheMu.Unlock()
}

func markCodexListDirty() {
	codexListCacheMu.Lock()
	codexListCache.dirty = true
	codexListCacheMu.Unlock()
}

func (p *Proxy) tryHandleCodexBackend(w http.ResponseWriter, r *http.Request) bool {
	if !IsCodexBackendEnabled() {
		return false
	}
	if r.URL.Path == "/gateway/engine" {
		p.handleEngineSwitch(w, r)
		return true
	}
	if currentRequestEngine(r) != "codex" {
		return false
	}
	c := getCodexClient()

	switch r.URL.Path {
	case "/gateway/status":
		p.handleCodexStatus(w, r, c)
		return true
	case "/gateway/rescan":
		p.handleCodexRescan(w, r, c)
		return true
	case "/gateway/bootstrap":
		p.handleCodexBootstrap(w, r, c)
		return true
	case "/gateway/models":
		p.handleCodexModels(w, r, c)
		return true
	case "/gateway/projects":
		p.handleCodexProjects(w, r, c)
		return true
	case "/gateway/cascade/messages":
		p.handleCodexMessages(w, r, c)
		return true
	case "/gateway/cascade/steps":
		p.handleCodexSteps(w, r, c)
		return true
	case "/gateway/cascade/stream":
		p.handleCodexStream(w, r, c)
		return true
	case "/gateway/cascade/new":
		p.handleCodexNew(w, r, c)
		return true
	case "/gateway/cascade/task/stop":
		writeJSONResponse(w, 501, map[string]any{"error": "暂不支持单独停止 Codex 后台任务"})
		return true
	case "/gateway/cascade/interaction":
		p.handleCodexInteraction(w, r, c)
		return true
	case "/gateway/cascade/archive":
		p.handleCodexArchiveThread(w, r, c)
		return true
	case "/gateway/conversations/archived":
		p.handleCodexArchivedConversations(w, r, c)
		return true
	case "/gateway/cascade/fork":
		p.handleCodexForkThread(w, r, c)
		return true
	case "/gateway/cascade/touch", "/gateway/cascade/invalidate":
		if cid := r.URL.Query().Get("cascadeId"); cid != "" {
			markCodexThreadDirty(cid)
		}
		markCodexListDirty()
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
		return true
	case "/gateway/cascade/changes":
		p.handleCodexCascadeChanges(w, r, c)
		return true
	case "/gateway/git/status":
		p.handleCodexGitStatus(w, r, c)
		return true
	case "/gateway/git/commit":
		p.handleCodexGitCommit(w, r, c)
		return true
	case "/gateway/git/push":
		p.handleCodexGitPush(w, r, c)
		return true
	case "/gateway/tasks/background":
		p.handleCodexBackgroundTasks(w, r, c)
		return true
	case "/gateway/permissions":
		p.handleCodexPermissions(w, r)
		return true
	case "/gateway/cascade/permissions":
		p.handleCodexCascadePermissions(w, r)
		return true
	case "/gateway/mcp/states":
		p.handleCodexMCPStates(w, r, c)
		return true
	case "/gateway/mcp/refresh":
		p.handleCodexMCPRefresh(w, r, c)
		return true
	case "/gateway/mcp/toggle":
		p.handleCodexMCPToggle(w, r, c)
		return true
	case "/gateway/slash-commands":
		p.handleCodexSkills(w, r, c)
		return true
	case "/gateway/memories":
		p.handleCodexMemories(w, r)
		return true
	case "/gateway/plugins":
		p.handleCodexPlugins(w, r, c)
		return true
	case "/gateway/plugins/delete":
		p.handleCodexPluginDelete(w, r, c)
		return true
	case "/gateway/automations":
		p.handleCodexAutomations(w, r)
		return true
	case "/gateway/hooks":
		p.handleCodexHooks(w, r, c)
		return true
	case "/gateway/events":
		p.handleCodexEvents(w, r, c)
		return true
	case "/api/v1/cockpit/quotas", "/api/v1/cockpit/refresh":
		p.handleCodexQuotas(w, r, c)
		return true
	case "/gateway/ui-preferences", "/gateway/diagnostics/logs", "/gateway/diagnostics/client-reports",
		"/gateway/fs/dirs", "/gateway/fs/mkdir", "/gateway/drafts", "/gateway/file-limits":
		return false
	}

	if strings.HasPrefix(r.URL.Path, "/api/exa.language_server_pb.LanguageServerService/") {
		method := strings.TrimPrefix(r.URL.Path, "/api/exa.language_server_pb.LanguageServerService/")
		switch method {
		case "GetAllCascadeTrajectories":
			p.handleCodexGetAllTrajectories(w, r, c)
			return true
		case "StartCascade":
			p.handleCodexNew(w, r, c)
			return true
		case "SendUserCascadeMessage":
			p.handleCodexSendMessage(w, r, c)
			return true
		case "CancelCascadeInvocation", "ForceStopCascadeTree":
			p.handleCodexStop(w, r, c)
			return true
		case "DeleteCascadeTrajectory":
			p.handleCodexDeleteThread(w, r, c)
			return true
		case "UpdateConversationAnnotations":
			p.handleCodexConversationAnnotations(w, r, c)
			return true
		case "SearchConversations":
			p.handleCodexSearchConversations(w, r, c)
			return true
		default:
			writeJSONResponse(w, http.StatusNotImplemented, map[string]any{"error": "Codex 暂不支持此操作"})
			return true
		}
	}

	// Fail-closed isolation: block remaining AGY-specific /gateway/* routes.
	if strings.HasPrefix(r.URL.Path, "/gateway/") {
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"engine":       "codex",
			"items":        []any{},
			"tasks":        []any{},
			"automations":  []any{},
			"plugins":      []any{},
			"memories":     []any{},
			"hooks":        []any{},
			"commands":     []any{},
			"archived":     []any{},
			"files":        []any{},
			"changes":      []any{},
			"pullRequests": []any{},
			"templates":    []any{},
			"shortcuts":    []any{},
			"remotes":      []any{},
			"environments": []any{},
			"terminals":    []any{},
		})
		return true
	}

	return false
}

func (p *Proxy) handleCodexStatus(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	connected, ep := c.Status()
	st := GatewayStatus{
		Status:         "ok",
		OS:             runtime.GOOS,
		Platform:       runtime.GOOS,
		GatewayName:    "MCG",
		GatewayVersion: p.GatewayVersion(),
		GatewayArch:    runtime.GOARCH,
		Timestamp:      time.Now(),
	}
	if connected && ep != nil {
		scheme := ""
		version := "codex-app-server"
		if ep.Source != "" {
			version += "/" + ep.Source
		} else if ep.SocketPath != "" {
			scheme = "unix"
			version = "codex-app-server/shared-desktop"
		}
		st.Upstream = &inspector.InstanceInfo{
			PID:       ep.PID,
			Port:      ep.Port,
			Scheme:    scheme,
			IsHealthy: true,
			Version:   version,
		}
	} else {
		st.UpstreamReason = "codex_app_server_not_connected"
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (p *Proxy) handleCodexBootstrap(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	connected, ep := c.Status()
	status := map[string]any{
		"status":          "ok",
		"os":              runtime.GOOS,
		"platform":        runtime.GOOS,
		"gateway_name":    "MCG",
		"gateway_version": p.GatewayVersion(),
		"timestamp":       time.Now(),
	}
	if connected && ep != nil {
		scheme := "ws"
		version := "codex-app-server"
		if ep.SocketPath != "" {
			scheme = "unix"
			version = "codex-app-server/shared-desktop"
		}
		status["upstream"] = map[string]any{
			"pid":        ep.PID,
			"port":       ep.Port,
			"scheme":     scheme,
			"is_healthy": true,
			"version":    version,
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":  status,
		"version": p.GatewayVersion(),
	})
}

func fetchCodexThreadListCached(ctx context.Context, c *codex.Client, force bool) ([]codex.ThreadSummary, error) {
	if !force {
		codexListCacheMu.RLock()
		if !codexListCache.dirty && len(codexListCache.threads) > 0 && time.Since(codexListCache.fetchedAt) < codexListCacheTTL {
			out := append([]codex.ThreadSummary(nil), codexListCache.threads...)
			codexListCacheMu.RUnlock()
			return out, nil
		}
		codexListCacheMu.RUnlock()
	}

	threads, err := codexPages[codex.ThreadSummary](ctx, c, "thread/list", map[string]any{"sortKey": "updated_at"})
	if err != nil {
		codexListCacheMu.RLock()
		if len(codexListCache.threads) > 0 {
			out := append([]codex.ThreadSummary(nil), codexListCache.threads...)
			codexListCacheMu.RUnlock()
			return out, nil
		}
		codexListCacheMu.RUnlock()
		return nil, err
	}

	// Deduplicate repeated thread IDs returned by Codex thread/list, keeping the freshest entry.
	dedup := make([]codex.ThreadSummary, 0, len(threads))
	byID := make(map[string]int, len(threads))
	for _, t := range threads {
		if t.ID == "" {
			continue
		}
		if prevIdx, exists := byID[t.ID]; exists {
			if t.UpdatedAt > dedup[prevIdx].UpdatedAt {
				dedup[prevIdx] = t
			}
			continue
		}
		byID[t.ID] = len(dedup)
		dedup = append(dedup, t)
	}

	codexListCacheMu.Lock()
	codexListCache.threads = append([]codex.ThreadSummary(nil), dedup...)
	codexListCache.fetchedAt = time.Now()
	codexListCache.dirty = false
	codexListCacheMu.Unlock()
	return dedup, nil
}

func (p *Proxy) handleCodexGetAllTrajectories(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	force := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("force") == "1"
	threads, err := fetchCodexThreadListCached(ctx, c, force)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}

	summaries := make(map[string]any, len(threads))
	var missingStepIDs []string
	for _, t := range threads {
		statusStr := "CASCADE_RUN_STATUS_IDLE"
		if strings.EqualFold(t.Status.Type, "active") {
			statusStr = "CASCADE_RUN_STATUS_RUNNING"
		} else if codexThreadHasError(t) {
			statusStr = "CASCADE_RUN_STATUS_ERROR"
		}
		if c.PendingApprovalFor(t.ID) != nil {
			statusStr = "CASCADE_RUN_STATUS_WAITING_FOR_USER"
		}
		cwd := t.EffectiveCwd()
		var workspaces []map[string]any
		if cwd != "" {
			workspaces = []map[string]any{
				{"workspaceFolderAbsoluteUri": pathToFileURI(cwd)},
			}
		}
		codexStepCountMu.RLock()
		stepsCnt := codexStepCountCache[t.ID]
		codexStepCountMu.RUnlock()
		if stepsCnt == 0 && len(t.Turns) > 0 {
			stepsCnt = len(t.Turns) * 2
		}
		if stepsCnt == 0 && t.Path != "" {
			stepsCnt = countCodexRolloutSteps(t.Path)
		}
		if stepsCnt == 0 {
			missingStepIDs = append(missingStepIDs, t.ID)
		}
		annotations := map[string]any{"archived": false}
		if t.Name != "" {
			annotations["title"] = t.Name
		}
		if t.ProjectID != "" {
			annotations["projectId"] = t.ProjectID
		}
		summaries[t.ID] = map[string]any{
			"summary":            t.EffectiveTitle(),
			"status":             statusStr,
			"hasError":           codexThreadHasError(t),
			"stepCount":          stepsCnt,
			"lastModifiedTime":   time.Unix(t.UpdatedAt, 0).UTC().Format(time.RFC3339),
			"createdTime":        time.Unix(t.CreatedAt, 0).UTC().Format(time.RFC3339),
			"workspaces":         workspaces,
			"annotations":        annotations,
			"trajectoryMetadata": map[string]any{"projectId": t.ProjectID},
		}
	}
	if len(missingStepIDs) > 0 {
		go warmCodexMissingStepCounts(c, missingStepIDs)
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"trajectorySummaries": summaries,
	})
}

func pathToFileURI(p string) string {
	clean := strings.TrimSpace(p)
	clean = strings.Trim(clean, `"'<>`)
	if strings.HasPrefix(strings.ToLower(clean), "file://") {
		return clean
	}
	clean = strings.ReplaceAll(clean, `\`, `/`)
	// Normalize "/D:/foo" -> "D:/foo" so we always emit "file:///D:/foo"
	if len(clean) >= 3 && clean[0] == '/' && ((clean[1] >= 'A' && clean[1] <= 'Z') || (clean[1] >= 'a' && clean[1] <= 'z')) && clean[2] == ':' {
		clean = clean[1:]
	}
	if strings.HasPrefix(clean, "/") {
		return "file://" + clean
	}
	return "file:///" + clean
}

// encodeFileURIForMarkdown encodes spaces and parentheses so Markdown links stay intact.
func encodeFileURIForMarkdown(uri string) string {
	r := strings.NewReplacer(
		" ", "%20",
		"(", "%28",
		")", "%29",
	)
	return r.Replace(uri)
}

func normalizeCodexFileCitations(text string) string {
	return codexFileCitationTagRe.ReplaceAllStringFunc(text, func(tag string) string {
		attrs := strings.TrimSuffix(strings.TrimPrefix(tag, ":codex-file-citation{"), "}")
		match := codexFileCitationPathRe.FindStringSubmatch(attrs)
		if len(match) != 2 {
			return tag
		}

		rawPath := match[1]
		filePath := strings.Trim(rawPath, "'")
		if strings.HasPrefix(rawPath, `"`) {
			if decoded, err := strconv.Unquote(rawPath); err == nil {
				filePath = decoded
			}
		}
		filePath = strings.TrimSpace(filePath)
		if filePath == "" {
			return tag
		}

		fileName := filepath.Base(strings.ReplaceAll(filePath, `\`, "/"))
		if fileName == "." || fileName == "/" || fileName == "" {
			return tag
		}
		label := fileName
		if strings.Contains(attrs, `purpose="output"`) {
			label = "下载 " + label
		}
		return fmt.Sprintf("[%s](%s)", label, encodeFileURIForMarkdown(pathToFileURI(filePath)))
	})
}

var (
	// Matches Markdown links with angle-bracket local paths: [label](</D:/a b.md>) or [label](<D:/a.mp4>) or [label](</Users/...>)
	codexAngleLinkRe = regexp.MustCompile(`(\[[^\]]*\]\()<((?:/?[A-Za-z]:[/\\]|/(?:Users|home|tmp|var|opt|mnt)/)[^>]+)>(\))`)
	// Matches Markdown links with bare local paths: [label](/D:/a.md) or [label](D:/a.mp4)
	codexBareLinkRe = regexp.MustCompile(`(\[[^\]]*\]\()((?:/?[A-Za-z]:[/\\])[^)\s]+)(\))`)
	// Codex Desktop emits this custom citation syntax for generated files.
	codexFileCitationTagRe  = regexp.MustCompile(`:codex-file-citation\{[^{}\r\n]*\}`)
	codexFileCitationPathRe = regexp.MustCompile(`(?:^|\s)path\s*=\s*("(?:\\.|[^"])*"|'[^']*')`)
	// Matches Windows Codex runtime pwsh wrapper prefix for cleaner command display
	codexPwshPrefixRe = regexp.MustCompile(`^"[^"]*OpenAI\.CodexPrimaryRuntime[^"]*pwsh\.exe"\s+(?:-NoProfile\s+)?-Command\s+`)
)

// normalizeCodexMarkdownLinks converts Codex's desktop-only local file link syntax (e.g. `](</D:/foo/bar.mp4>)`)
// into standard `file:///D:/...` links that mgy's media/file viewer natively previews and plays.
func normalizeCodexMarkdownLinks(text string) string {
	if text == "" {
		return ""
	}
	out := normalizeCodexFileCitations(text)
	out = codexAngleLinkRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := codexAngleLinkRe.FindStringSubmatch(m)
		if len(sub) != 4 {
			return m
		}
		uri := encodeFileURIForMarkdown(pathToFileURI(sub[2]))
		return sub[1] + uri + sub[3]
	})
	out = codexBareLinkRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := codexBareLinkRe.FindStringSubmatch(m)
		if len(sub) != 4 {
			return m
		}
		uri := encodeFileURIForMarkdown(pathToFileURI(sub[2]))
		return sub[1] + uri + sub[3]
	})
	return out
}

// cleanCodexUserMessage formats Codex Desktop's injected `# Files mentioned by the user:` wrapper
// into clean clickable file/video links + the user's actual request text.
func cleanCodexUserMessage(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.Contains(trimmed, "# Files mentioned by the user:") {
		return normalizeCodexMarkdownLinks(normalizeCodexEscapedLineBreaks(trimmed))
	}
	var links []string
	var body string
	if idx := strings.Index(trimmed, "## My request:"); idx >= 0 {
		header := trimmed[:idx]
		body = strings.TrimSpace(trimmed[idx+len("## My request:"):])
		for _, line := range strings.Split(header, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "## ") {
				continue
			}
			rest := strings.TrimPrefix(line, "## ")
			if sep := strings.LastIndex(rest, ": "); sep > 0 {
				name := strings.TrimSpace(rest[:sep])
				path := strings.TrimSpace(rest[sep+2:])
				if path != "" {
					uri := encodeFileURIForMarkdown(pathToFileURI(path))
					links = append(links, fmt.Sprintf("[%s](%s)", name, uri))
				}
			}
		}
	} else {
		body = trimmed
	}
	if len(links) == 0 {
		return normalizeCodexMarkdownLinks(normalizeCodexEscapedLineBreaks(body))
	}
	if body == "" {
		return strings.Join(links, "\n")
	}
	return strings.Join(links, "  ") + "\n\n" + normalizeCodexMarkdownLinks(normalizeCodexEscapedLineBreaks(body))
}

// Some Codex Desktop/provider combinations persist escaped line breaks in the
// user text itself. Decode them only when there are no real line breaks and no
// fenced code block, so intentional source-code escapes remain untouched.
func normalizeCodexEscapedLineBreaks(text string) string {
	if strings.Contains(text, "\n") || strings.Contains(text, "```") {
		return text
	}
	if !strings.Contains(text, `\n`) && !strings.Contains(text, `\r`) {
		return text
	}
	text = strings.ReplaceAll(text, `\r\n`, "\n")
	text = strings.ReplaceAll(text, `\n`, "\n")
	text = strings.ReplaceAll(text, `\r`, "\n")
	return text
}

func cleanCodexCommandLine(cmd string) string {
	s := strings.TrimSpace(cmd)
	if codexPwshPrefixRe.MatchString(s) {
		s = codexPwshPrefixRe.ReplaceAllString(s, "")
		if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
			s = s[1 : len(s)-1]
		}
	}
	return strings.TrimSpace(s)
}

func countUnifiedDiffStats(diff string) (additions int, deletions int) {
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			additions++
		} else if strings.HasPrefix(line, "-") {
			deletions++
		}
	}
	return additions, deletions
}

func formatEffortLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return "Low"
	case "medium", "med":
		return "Medium"
	case "high":
		return "High"
	case "xhigh", "extra", "extra-high", "extra_high":
		return "XHigh"
	case "max":
		return "Max"
	default:
		if effort == "" {
			return ""
		}
		return strings.ToUpper(effort[:1]) + effort[1:]
	}
}

func composeCodexModelID(model, effort string) string {
	m := strings.TrimSpace(model)
	e := strings.ToLower(strings.TrimSpace(effort))
	if m == "" {
		return ""
	}
	if e == "" {
		return m
	}
	return m + "-" + e
}

func composeCodexModelDisplayName(displayName, effort string) string {
	base := strings.TrimSpace(displayName)
	el := formatEffortLabel(effort)
	if base == "" {
		return ""
	}
	if el == "" {
		return base
	}
	return fmt.Sprintf("%s (%s)", base, el)
}

var codexEffortSuffixes = []string{"-xhigh", "-medium", "-high", "-low", "-max"}

func splitCodexModelAndEffort(raw string) (model string, effort string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	lower := strings.ToLower(s)
	for _, suf := range codexEffortSuffixes {
		if strings.HasSuffix(lower, suf) && len(s) > len(suf) {
			return s[:len(s)-len(suf)], strings.TrimPrefix(suf, "-")
		}
	}
	return s, ""
}

func (p *Proxy) handleCodexModels(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	force := r.URL.Query().Get("refresh") == "1"
	if !force {
		codexModelsCacheMu.RLock()
		if codexModelsCache.payload != nil && time.Since(codexModelsCache.fetchedAt) < codexModelsCacheTTL {
			out := codexModelsCache.payload
			codexModelsCacheMu.RUnlock()
			writeJSONResponse(w, http.StatusOK, out)
			return
		}
		codexModelsCacheMu.RUnlock()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var resp struct {
		Data []codex.ModelInfo `json:"data"`
	}
	if err := c.Call(ctx, "model/list", map[string]any{}, &resp); err != nil {
		writeJSONResponse(w, http.StatusOK, map[string]any{"models": []any{}, "defaults": map[string]string{}, "live": false})
		return
	}

	models := make([]ModelOption, 0, len(resp.Data)*5)
	defaultID := ""
	defaultName := ""
	for _, m := range resp.Data {
		if m.Hidden {
			continue
		}
		baseName := m.DisplayName
		if baseName == "" {
			baseName = m.Model
		}
		supportsImg := false
		for _, mod := range m.InputModalities {
			if strings.EqualFold(mod, "image") {
				supportsImg = true
				break
			}
		}

		if len(m.SupportedReasoningEfforts) > 0 {
			for _, eff := range m.SupportedReasoningEfforts {
				e := strings.ToLower(strings.TrimSpace(eff.ReasoningEffort))
				if e == "" {
					continue
				}
				cid := composeCodexModelID(m.Model, e)
				cname := composeCodexModelDisplayName(baseName, e)
				models = append(models, ModelOption{
					ID:             cid,
					Name:           cname,
					Provider:       "other",
					SupportsImages: supportsImg,
					Thinking:       true,
				})
				if m.IsDefault && (defaultID == "" || strings.EqualFold(e, m.DefaultReasoningEffort)) {
					defaultID = cid
					defaultName = cname
				}
			}
		} else {
			cid := composeCodexModelID(m.Model, m.DefaultReasoningEffort)
			cname := composeCodexModelDisplayName(baseName, m.DefaultReasoningEffort)
			models = append(models, ModelOption{
				ID:             cid,
				Name:           cname,
				Provider:       "other",
				SupportsImages: supportsImg,
				Thinking:       m.DefaultReasoningEffort != "",
			})
			if m.IsDefault && defaultID == "" {
				defaultID = cid
				defaultName = cname
			}
		}
	}
	if defaultID == "" && len(models) > 0 {
		defaultID = models[0].ID
		defaultName = models[0].Name
	}

	out := map[string]any{
		"models": models,
		"defaults": map[string]string{
			"other":  defaultID,
			"gemini": defaultID,
			"claude": defaultID,
		},
		"defaultModelId":         defaultID,
		"desktopActiveModel":     defaultID,
		"desktopActiveModelName": defaultName,
		"live":                   true,
	}

	codexModelsCacheMu.Lock()
	codexModelsCache.payload = out
	codexModelsCache.fetchedAt = time.Now()
	codexModelsCacheMu.Unlock()

	writeJSONResponse(w, http.StatusOK, out)
}

func (p *Proxy) handleCodexProjects(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	projects, err := codexProjects(ctx, c)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, projects)
}

func stepMetadataFromMs(startedAtMs, completedAtMs int64) map[string]any {
	meta := map[string]any{}
	if startedAtMs > 0 {
		meta["createdAt"] = time.UnixMilli(startedAtMs).UTC().Format(time.RFC3339Nano)
	}
	if completedAtMs > 0 {
		meta["completedAt"] = time.UnixMilli(completedAtMs).UTC().Format(time.RFC3339Nano)
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func codexMCPMarkdown(item codex.ThreadItem) string {
	var sections []string
	if len(item.Arguments) > 0 && string(item.Arguments) != "null" {
		var args any
		if json.Unmarshal(item.Arguments, &args) == nil {
			if pretty, err := json.MarshalIndent(args, "", "  "); err == nil {
				sections = append(sections, "**Arguments**\n```json\n"+string(pretty)+"\n```")
			}
		}
	}
	if len(item.Result) > 0 && string(item.Result) != "null" {
		var result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		}
		if json.Unmarshal(item.Result, &result) == nil {
			var texts []string
			for _, part := range result.Content {
				if part.Text != "" {
					texts = append(texts, part.Text)
				}
			}
			if len(texts) > 0 {
				sections = append(sections, "**Result**\n"+strings.Join(texts, "\n\n"))
			} else if len(result.StructuredContent) > 0 && string(result.StructuredContent) != "null" {
				var value any
				if json.Unmarshal(result.StructuredContent, &value) == nil {
					if pretty, err := json.MarshalIndent(value, "", "  "); err == nil {
						sections = append(sections, "**Result**\n```json\n"+string(pretty)+"\n```")
					}
				}
			}
		}
	}
	return strings.Join(sections, "\n\n")
}

func codexMCPError(item codex.ThreadItem) string {
	if len(item.ToolError) == 0 || string(item.ToolError) == "null" {
		return ""
	}
	var errObj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(item.ToolError, &errObj) == nil && strings.TrimSpace(errObj.Message) != "" {
		return strings.TrimSpace(errObj.Message)
	}
	return strings.TrimSpace(string(item.ToolError))
}

func compactCodexJSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return string(raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return string(raw)
	}
	return string(encoded)
}

func codexDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

func codexThreadHasError(tr codex.ThreadSummary) bool {
	if len(tr.Turns) == 0 {
		return false
	}
	turn := tr.Turns[len(tr.Turns)-1]
	return strings.EqualFold(turn.Status, "failed") || strings.EqualFold(turn.Status, "error") ||
		turn.Error != nil && (strings.TrimSpace(turn.Error.Message) != "" || strings.TrimSpace(turn.Error.AdditionalDetails) != "")
}

func codexThreadRunStatus(tr codex.ThreadSummary, isRunning bool) string {
	if isRunning {
		return "CASCADE_RUN_STATUS_RUNNING"
	}
	if codexThreadHasError(tr) {
		return "CASCADE_RUN_STATUS_ERROR"
	}
	return "CASCADE_RUN_STATUS_IDLE"
}

func codexThreadErrorMessage(tr codex.ThreadSummary) string {
	if !codexThreadHasError(tr) {
		return ""
	}
	turn := tr.Turns[len(tr.Turns)-1]
	if turn.Error == nil {
		return ""
	}
	if msg := strings.TrimSpace(turn.Error.Message); msg != "" {
		return msg
	}
	if details := strings.TrimSpace(turn.Error.AdditionalDetails); details != "" {
		return details
	}
	return ""
}

func parseCodexThreadTurns(tr codex.ThreadSummary) ([]map[string]any, []CascadeMessageItem, bool) {
	messages := make([]CascadeMessageItem, 0, len(tr.Turns)*2)
	steps := make([]map[string]any, 0, len(tr.Turns)*4)
	isRunning := strings.EqualFold(tr.Status.Type, "active")
	stepIdx := 0

	for _, turn := range tr.Turns {
		if turn.Status == "inProgress" {
			isRunning = true
		}
		var thinkingParts []string
		var toolDetails []ToolDetailItem

		flushTools := func() {
			if len(toolDetails) == 0 && len(thinkingParts) == 0 {
				return
			}
			idx := stepIdx
			stepIdx++
			names := make([]string, 0, len(toolDetails))
			for _, td := range toolDetails {
				names = append(names, td.Name)
			}
			messages = append(messages, CascadeMessageItem{
				ID:          fmt.Sprintf("%s-tools-%d", turn.ID, idx),
				Type:        "tools",
				Role:        "assistant",
				StepIndex:   &idx,
				ToolCount:   len(toolDetails),
				ToolNames:   names,
				ToolDetails: toolDetails,
				Thinking:    strings.Join(thinkingParts, "\n"),
			})
			thinkingParts = nil
			toolDetails = nil
		}

		for _, item := range turn.Items {
			meta := stepMetadataFromMs(item.StartedAtMs, item.CompletedAtMs)

			switch item.Type {
			case "userMessage":
				flushTools()
				var parts []string
				var imgLinks []string
				for _, ci := range item.ParseUserContent() {
					switch ci.Type {
					case "text":
						if ci.Text != "" {
							parts = append(parts, cleanCodexUserMessage(ci.Text))
						}
					case "localImage":
						if ci.Path != "" {
							uri := encodeFileURIForMarkdown(pathToFileURI(ci.Path))
							imgLinks = append(imgLinks, fmt.Sprintf("![%s](%s)", filepath.Base(ci.Path), uri))
						}
					case "image":
						if ci.URL != "" {
							imgLinks = append(imgLinks, fmt.Sprintf("![](%s)", ci.URL))
						}
					}
				}
				if len(imgLinks) > 0 {
					parts = append(parts, strings.Join(imgLinks, "\n"))
				}
				txt := strings.Join(parts, "\n\n")
				idx := stepIdx
				stepIdx++
				messages = append(messages, CascadeMessageItem{
					ID:        item.ID,
					Type:      "user",
					Role:      "user",
					Text:      txt,
					Content:   txt,
					StepIndex: &idx,
				})
				st := map[string]any{
					"type":   "CORTEX_STEP_TYPE_USER_INPUT",
					"status": "CORTEX_STEP_STATUS_DONE",
					"userInput": map[string]any{
						"userResponse": txt,
						"items":        []map[string]any{{"text": txt}},
					},
				}
				if meta != nil {
					st["metadata"] = meta
				}
				steps = append(steps, st)

			case "reasoning":
				var rText string
				if len(item.Summary) > 0 {
					rText = strings.Join(item.Summary, "\n")
				} else if rc := item.ParseReasoningContent(); len(rc) > 0 {
					rText = strings.Join(rc, "\n")
				} else if len(item.ReasoningText) > 0 {
					rText = strings.Join(item.ReasoningText, "\n")
				}
				rText = strings.TrimSpace(rText)
				if rText != "" {
					thinkingParts = append(thinkingParts, rText)
					// Emit a thinking-only plannerResponse step so web UI folds intermediate reasoning cleanly.
					pr := map[string]any{"thinking": rText}
					if item.StartedAtMs > 0 && item.CompletedAtMs > item.StartedAtMs {
						pr["thinkingDuration"] = fmt.Sprintf("%.1fs", float64(item.CompletedAtMs-item.StartedAtMs)/1000.0)
					}
					st := map[string]any{
						"type":            "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
						"status":          "CORTEX_STEP_STATUS_DONE",
						"plannerResponse": pr,
					}
					if meta != nil {
						st["metadata"] = meta
					}
					steps = append(steps, st)
				}

			case "commandExecution":
				cleanCmd := cleanCodexCommandLine(item.Command)
				toolDetails = append(toolDetails, ToolDetailItem{
					Name:     "commandExecution",
					Kind:     "terminal",
					Prefix:   "Ran",
					Title:    cleanCmd,
					Command:  cleanCmd,
					Cwd:      item.Cwd,
					Output:   item.AggregatedOut,
					ExitCode: item.ExitCode,
					Status:   normalizeCodexStatus(item.Status),
				})
				st := map[string]any{
					"type":   "CORTEX_STEP_TYPE_RUN_COMMAND",
					"status": codexStepStatus(item.Status),
					"runCommand": map[string]any{
						"commandLine": cleanCmd,
						"cwd":         item.Cwd,
						"combinedOutput": map[string]any{
							"full": item.AggregatedOut,
						},
					},
				}
				if meta != nil {
					st["metadata"] = meta
				}
				steps = append(steps, st)

			case "fileChange":
				for _, ch := range item.Changes {
					if ch.Path == "" {
						continue
					}
					uri := pathToFileURI(ch.Path)
					adds, dels := countUnifiedDiffStats(ch.Diff)
					kindType := "update"
					if km, ok := ch.Kind.(map[string]any); ok {
						if kt, ok := km["type"].(string); ok {
							kindType = strings.ToLower(kt)
						}
					} else if ks, ok := ch.Kind.(string); ok {
						kindType = strings.ToLower(ks)
					}
					toolDetails = append(toolDetails, ToolDetailItem{
						Name:         "fileChange",
						Kind:         "edit",
						Prefix:       "Edited",
						Title:        filepath.Base(ch.Path),
						FileURI:      uri,
						FileName:     filepath.Base(ch.Path),
						Additions:    adds,
						Deletions:    dels,
						HasDiffStats: adds > 0 || dels > 0,
						Status:       normalizeCodexStatus(item.Status),
					})
					actionSpec := map[string]any{}
					pathObj := map[string]any{"absoluteUri": uri}
					switch kindType {
					case "add", "create":
						actionSpec["createFile"] = map[string]any{"path": pathObj}
					case "delete", "remove":
						actionSpec["deleteFile"] = map[string]any{"path": pathObj}
					default:
						actionSpec["editFile"] = map[string]any{"path": pathObj}
					}
					ca := map[string]any{
						"actionSpec": actionSpec,
						"actionResult": map[string]any{
							"absoluteUri": uri,
							"edit":        map[string]any{"absoluteUri": uri, "createFile": kindType == "add" || kindType == "create"},
						},
					}
					if adds > 0 || dels > 0 {
						ca["diffStats"] = map[string]any{"additions": adds, "deletions": dels}
					}
					st := map[string]any{
						"type":       "CORTEX_STEP_TYPE_CODE_ACTION",
						"status":     codexStepStatus(item.Status),
						"codeAction": ca,
					}
					if meta != nil {
						st["metadata"] = meta
					}
					steps = append(steps, st)
				}

			case "mcpToolCall":
				// Inspect if this MCP call is a local file read (e.g. fastctx.inspect_local_file).
				var argMap map[string]any
				_ = json.Unmarshal(item.Arguments, &argMap)
				filePath := ""
				for _, k := range []string{"file_path", "path", "filePath", "target_file"} {
					if v, ok := argMap[k].(string); ok && strings.TrimSpace(v) != "" {
						filePath = strings.TrimSpace(v)
						break
					}
				}
				if filePath != "" && (strings.Contains(strings.ToLower(item.Tool), "file") || strings.Contains(strings.ToLower(item.Tool), "read") || strings.Contains(strings.ToLower(item.Tool), "inspect")) {
					uri := pathToFileURI(filePath)
					toolDetails = append(toolDetails, ToolDetailItem{
						Name:      item.Tool,
						Kind:      "read",
						Prefix:    "Analyzed",
						Title:     filepath.Base(filePath),
						FileURI:   uri,
						FileName:  filepath.Base(filePath),
						Status:    normalizeCodexStatus(item.Status),
						Markdown:  codexMCPMarkdown(item),
						ErrorText: codexMCPError(item),
						Duration:  codexDuration(item.DurationMs),
					})
					st := map[string]any{
						"type":   "CORTEX_STEP_TYPE_VIEW_FILE",
						"status": codexStepStatus(item.Status),
						"viewFile": map[string]any{
							"absolutePathUri": uri,
						},
					}
					if meta != nil {
						st["metadata"] = meta
					}
					steps = append(steps, st)
				} else {
					srv := item.Server
					if srv == "" {
						srv = "MCP"
					}
					toolDetails = append(toolDetails, ToolDetailItem{
						Name:      item.Tool,
						Kind:      "mcp",
						Prefix:    srv,
						Title:     item.Tool,
						Status:    normalizeCodexStatus(item.Status),
						Summary:   compactCodexJSON(item.Arguments),
						Markdown:  codexMCPMarkdown(item),
						ErrorText: codexMCPError(item),
						Duration:  codexDuration(item.DurationMs),
					})
					st := map[string]any{
						"type":   "CORTEX_STEP_TYPE_MCP_TOOL",
						"status": codexStepStatus(item.Status),
						"mcpTool": map[string]any{
							"serverName": srv,
							"toolName":   item.Tool,
						},
					}
					if meta != nil {
						st["metadata"] = meta
					}
					steps = append(steps, st)
				}

			case "webSearch":
				q := strings.TrimSpace(item.Query)
				toolDetails = append(toolDetails, ToolDetailItem{
					Name:   "webSearch",
					Kind:   "search",
					Prefix: "Searched",
					Title:  q,
					Status: "done",
				})
				st := map[string]any{
					"type":   "CORTEX_STEP_TYPE_SEARCH_WEB",
					"status": "CORTEX_STEP_STATUS_DONE",
					"searchWeb": map[string]any{
						"query": q,
					},
				}
				if meta != nil {
					st["metadata"] = meta
				}
				steps = append(steps, st)

			case "imageView":
				if item.Path != "" {
					uri := pathToFileURI(item.Path)
					toolDetails = append(toolDetails, ToolDetailItem{
						Name:     "imageView",
						Kind:     "read",
						Prefix:   "Analyzed",
						Title:    filepath.Base(item.Path),
						FileURI:  uri,
						FileName: filepath.Base(item.Path),
						Status:   "done",
					})
					st := map[string]any{
						"type":   "CORTEX_STEP_TYPE_VIEW_FILE",
						"status": "CORTEX_STEP_STATUS_DONE",
						"viewFile": map[string]any{
							"absolutePathUri": uri,
						},
					}
					if meta != nil {
						st["metadata"] = meta
					}
					steps = append(steps, st)
				}

			case "agentMessage":
				thinkingStr := strings.Join(thinkingParts, "\n")
				flushTools()
				normText := normalizeCodexMarkdownLinks(item.Text)
				idx := stepIdx
				stepIdx++
				messages = append(messages, CascadeMessageItem{
					ID:        item.ID,
					Type:      "agent",
					Role:      "assistant",
					Text:      normText,
					Content:   normText,
					Thinking:  thinkingStr,
					StepIndex: &idx,
				})
				pr := map[string]any{
					"response":         normText,
					"modifiedResponse": normText,
				}
				st := map[string]any{
					"type":            "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
					"status":          "CORTEX_STEP_STATUS_DONE",
					"plannerResponse": pr,
				}
				if meta != nil {
					st["metadata"] = meta
				}
				steps = append(steps, st)
			}
		}
		flushTools()
		if turn.Error != nil && (turn.Error.Message != "" || turn.Error.AdditionalDetails != "") {
			errText := strings.TrimSpace(turn.Error.Message)
			if errText == "" {
				errText = strings.TrimSpace(turn.Error.AdditionalDetails)
			}
			idx := stepIdx
			stepIdx++
			messages = append(messages, CascadeMessageItem{
				ID:        turn.ID + "-err",
				Type:      "error",
				Role:      "assistant",
				Text:      errText,
				Content:   errText,
				StepIndex: &idx,
			})
			steps = append(steps, map[string]any{
				"type":   "CORTEX_STEP_TYPE_ERROR_MESSAGE",
				"status": "CORTEX_STEP_STATUS_ERROR",
				"errorMessage": map[string]any{
					"shouldShowUser":   true,
					"userErrorMessage": errText,
					"shortError":       errText,
					"message":          errText,
					"error": map[string]any{
						"userErrorMessage": errText,
						"shortError":       errText,
						"message":          errText,
					},
				},
			})
		}
	}

	return steps, messages, isRunning
}

func getOrFetchCodexThread(ctx context.Context, c *codex.Client, threadID string, force bool) (*codexCachedThread, error) {
	if !force {
		codexThreadCacheMu.RLock()
		ct := codexThreadCache[threadID]
		if ct != nil && !ct.dirty && time.Since(ct.fetchedAt) < codexThreadCacheTTL {
			cp := *ct
			codexThreadCacheMu.RUnlock()
			return &cp, nil
		}
		codexThreadCacheMu.RUnlock()
	}
	// The Android entry path opens the WebSocket and performs an HTTP history
	// fetch at the same time. Coalesce those first reads so Desktop receives one
	// thread/read request instead of two competing full-turn reads.
	codexThreadFetchMu.Lock()
	gate := codexThreadFetches[threadID]
	if gate == nil {
		gate = &sync.Mutex{}
		codexThreadFetches[threadID] = gate
	}
	codexThreadFetchMu.Unlock()
	gate.Lock()
	defer func() {
		gate.Unlock()
		codexThreadFetchMu.Lock()
		delete(codexThreadFetches, threadID)
		codexThreadFetchMu.Unlock()
	}()
	if !force {
		codexThreadCacheMu.RLock()
		ct := codexThreadCache[threadID]
		if ct != nil && !ct.dirty && time.Since(ct.fetchedAt) < codexThreadCacheTTL {
			cp := *ct
			codexThreadCacheMu.RUnlock()
			return &cp, nil
		}
		codexThreadCacheMu.RUnlock()
	}

	var resp struct {
		Thread codex.ThreadSummary `json:"thread"`
	}
	if err := c.Call(ctx, "thread/read", map[string]any{
		"threadId":     threadID,
		"includeTurns": true,
	}, &resp); err != nil {
		// Fall back to stale cache if available so temporary disconnects never blank the page.
		codexThreadCacheMu.RLock()
		if ct := codexThreadCache[threadID]; ct != nil {
			cp := *ct
			codexThreadCacheMu.RUnlock()
			return &cp, nil
		}
		codexThreadCacheMu.RUnlock()
		return nil, err
	}

	steps, messages, _ := parseCodexThreadTurns(resp.Thread)
	rev := nextEngineRev()

	entry := &codexCachedThread{
		thread:    resp.Thread,
		steps:     steps,
		messages:  messages,
		rev:       rev,
		fetchedAt: time.Now(),
		dirty:     false,
	}

	cp := *entry
	codexThreadCacheMu.Lock()
	codexThreadCache[threadID] = entry
	codexThreadCacheMu.Unlock()

	codexStepCountMu.Lock()
	codexStepCountCache[threadID] = len(steps)
	codexStepCountMu.Unlock()

	return &cp, nil
}

func buildCodexTrajectoryPayload(ctx context.Context, c *codex.Client, threadID string, force bool) (map[string]any, int64, error) {
	ct, err := getOrFetchCodexThread(ctx, c, threadID, force)
	if err != nil {
		return nil, 0, err
	}

	tr := ct.thread
	steps := append([]map[string]any(nil), ct.steps...)
	messages := append([]CascadeMessageItem(nil), ct.messages...)
	isRunning := strings.EqualFold(tr.Status.Type, "active")
	for _, turn := range tr.Turns {
		if turn.Status == "inProgress" {
			isRunning = true
			break
		}
	}

	liveID, liveText, liveThinking := c.LiveBuffers(threadID)
	if liveText != "" || liveThinking != "" {
		isRunning = true
		normLive := normalizeCodexMarkdownLinks(liveText)
		if liveID == "" {
			liveID = "codex-live-stream"
		}
		if n := len(messages); n > 0 && messages[n-1].ID == liveID {
			if len(messages[n-1].Text) > len(normLive) {
				normLive = messages[n-1].Text
			}
			messages = messages[:n-1]
			if len(steps) > 0 {
				steps = steps[:len(steps)-1]
			}
		}
		idx := len(messages)
		messages = append(messages, CascadeMessageItem{
			ID:        liveID,
			Type:      "agent",
			Role:      "assistant",
			Text:      normLive,
			Content:   normLive,
			Thinking:  liveThinking,
			StepIndex: &idx,
		})
		steps = append(steps, map[string]any{
			"type":   "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
			"status": "CORTEX_STEP_STATUS_RUNNING",
			"plannerResponse": map[string]any{
				"response":         normLive,
				"modifiedResponse": normLive,
				"thinking":         liveThinking,
			},
		})
	}

	hasError := codexThreadHasError(tr)
	statusStr := codexThreadRunStatus(tr, isRunning)

	var pendingInteraction any
	if pa := c.PendingApprovalFor(threadID); pa != nil {
		statusStr = "CASCADE_RUN_STATUS_WAITING_FOR_USER"
		pendingInteraction = codexInteraction(pa, len(steps))
	}

	wsURI := ""
	if cwd := tr.EffectiveCwd(); cwd != "" {
		wsURI = pathToFileURI(cwd)
	}

	activeModelID := composeCodexModelID(tr.Model, tr.ReasoningEffort)
	activeModelName := composeCodexModelDisplayName(tr.Model, tr.ReasoningEffort)

	payload := map[string]any{
		"cascadeId":          threadID,
		"trajectoryId":       threadID,
		"title":              tr.EffectiveTitle(),
		"status":             statusStr,
		"hasError":           hasError,
		"isRunning":          isRunning,
		"workspaceUri":       wsURI,
		"steps":              steps,
		"totalSteps":         len(steps),
		"stepsOffset":        0,
		"hasMoreSteps":       false,
		"messages":           messages,
		"stepCount":          len(steps),
		"rev":                ct.rev,
		"pendingInteraction": pendingInteraction,
		"turnId":             activeCodexTurn(tr),
	}
	if errText := codexThreadErrorMessage(tr); errText != "" {
		payload["errorMessage"] = errText
	}
	if activeModelID != "" {
		payload["activeModel"] = activeModelID
		payload["activeModelName"] = activeModelName
	}
	if meter := buildCodexContextMeter(c, tr, activeModelName); meter != nil {
		if tr.CreatedAt > 0 && tr.UpdatedAt >= tr.CreatedAt {
			meter["sessionDurationSec"] = float64(tr.UpdatedAt - tr.CreatedAt)
		}
		if breakdown := buildMessageContextBreakdown(openCodeNumber(meter["usedTokens"]), messages); breakdown != nil {
			meter["breakdown"] = breakdown
		}
		payload["contextMeter"] = meter
	}

	return payload, ct.rev, nil
}

func codexStepStatus(s string) string {
	switch strings.ToLower(s) {
	case "inprogress", "running":
		return "CORTEX_STEP_STATUS_RUNNING"
	case "failed", "error":
		return "CORTEX_STEP_STATUS_ERROR"
	case "declined", "rejected":
		return "CORTEX_STEP_STATUS_REJECTED"
	case "interrupted", "cancelled", "canceled":
		return "CORTEX_STEP_STATUS_CANCELLED"
	default:
		return "CORTEX_STEP_STATUS_DONE"
	}
}

func (p *Proxy) handleCodexQuotas(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var raw map[string]any
	err := c.Call(ctx, "account/rateLimits/read", map[string]any{}, &raw)
	if err != nil {
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"source":     "codex_custom",
			"updated_at": time.Now().Unix(),
			"accounts":   []any{},
		})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"source":      "codex_official",
		"updated_at":  time.Now().Unix(),
		"rate_limits": raw,
		"accounts":    []any{},
	})
}

func normalizeCodexStatus(s string) string {
	switch strings.ToLower(s) {
	case "inprogress", "running":
		return "running"
	case "failed", "error":
		return "error"
	case "declined", "rejected":
		return "rejected"
	case "interrupted", "cancelled", "canceled":
		return "canceled"
	default:
		return "done"
	}
}

func (p *Proxy) handleCodexMessages(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	cascadeID := r.URL.Query().Get("cascadeId")
	if cascadeID == "" {
		cascadeID = r.URL.Query().Get("cascade_id")
	}
	if cascadeID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing cascadeId"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	force := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("force") == "1"
	payload, _, err := buildCodexTrajectoryPayload(ctx, c, cascadeID, force)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	applyMessageWindow(payload, r.URL.Query(), nil)
	if payload["isRunning"] == true {
		payload["queuedMessages"] = codexQueue(ctx, c, cascadeID)
	}
	writeJSONResponse(w, http.StatusOK, payload)
}

func (p *Proxy) handleCodexSteps(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	cascadeID := r.URL.Query().Get("cascadeId")
	if cascadeID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing cascadeId"})
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	ct, err := getOrFetchCodexThread(ctx, c, cascadeID, false)
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	total := len(ct.steps)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"cascadeId":    cascadeID,
		"steps":        ct.steps[offset:end],
		"offset":       offset,
		"stepsOffset":  offset,
		"totalSteps":   total,
		"hasMore":      offset > 0,
		"hasMoreSteps": offset > 0,
	})
}

var gatewayWSUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func applyCodexPagedWindow(payload map[string]any, stepWindow int) {
	if stepWindow <= 0 {
		return
	}
	steps, ok := payload["steps"].([]map[string]any)
	if !ok {
		return
	}
	total := len(steps)
	if total <= stepWindow {
		payload["stepsOffset"] = 0
		payload["totalSteps"] = total
		payload["hasMoreSteps"] = false
		return
	}
	off := total - stepWindow
	payload["steps"] = steps[off:]
	payload["stepsOffset"] = off
	payload["totalSteps"] = total
	payload["hasMoreSteps"] = true
}

func (p *Proxy) handleCodexStream(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	cascadeID := r.URL.Query().Get("cascadeId")
	if cascadeID == "" {
		http.Error(w, "missing cascadeId", http.StatusBadRequest)
		return
	}

	stepWindow := 0
	if r.URL.Query().Get("paged") == "1" {
		stepWindow = streamInitialStepWindow
	}
	if rawWin := strings.TrimSpace(r.URL.Query().Get("stepWindow")); rawWin != "" {
		if n, err := strconv.Atoi(rawWin); err == nil && n > 0 {
			stepWindow = n
		}
	}

	conn, err := gatewayWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	events, unsub := c.Subscribe()
	defer unsub()

	listCh := make(chan struct{}, 1)
	codexListNotifyMu.Lock()
	codexListNotifiers[listCh] = struct{}{}
	codexListNotifyMu.Unlock()
	defer func() {
		codexListNotifyMu.Lock()
		delete(codexListNotifiers, listCh)
		codexListNotifyMu.Unlock()
	}()

	var lastSentRev int64
	var lastSentSteps int
	var lastSentOffset int
	messagesMode := r.URL.Query().Get("format") == "messages"
	var delta streamDeltaState
	delta.deltaVersion, _ = strconv.Atoi(r.URL.Query().Get("delta"))
	var joined, refreshQueue bool
	var queue []QueuedMessageItem

	sendSnapshot := func(isInit bool) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		payload, rev, err := buildCodexTrajectoryPayload(ctx, c, cascadeID, isInit)
		if err != nil {
			_ = conn.WriteJSON(map[string]any{
				"type":      "retry",
				"cascadeId": cascadeID,
			})
			return nil
		}
		if messagesMode && !joined && payload["isRunning"] == true {
			joined = c.Call(ctx, "thread/resume", map[string]any{"threadId": cascadeID, "excludeTurns": true}, nil) == nil
		}
		if !isInit && rev == lastSentRev && lastSentRev > 0 && !refreshQueue {
			return nil
		}
		if messagesMode {
			payload["type"] = "update"
			if isInit || lastSentRev == 0 {
				payload["type"] = "init"
				refreshQueue = true
			}
			if refreshQueue {
				queue = codexQueue(ctx, c, cascadeID)
				refreshQueue = false
			}
			payload["queuedMessages"] = queue
			applyMessageWindow(payload, r.URL.Query(), &delta)
			lastSentRev = rev
			return conn.WriteJSON(payload)
		}

		allSteps, _ := payload["steps"].([]map[string]any)
		total := len(allSteps)

		if isInit {
			applyCodexPagedWindow(payload, stepWindow)
			off, _ := payload["stepsOffset"].(int)
			lastSentOffset = off
			lastSentSteps = total
			lastSentRev = rev
			payload["type"] = "init"
			return conn.WriteJSON(payload)
		}

		// Incremental delta update for live turns: only send tail steps from lastSentSteps-1
		// so we never clobber earlier pages the user manually scrolled up to load!
		if total >= lastSentSteps && lastSentSteps > 0 && lastSentOffset <= total {
			fromAbs := lastSentSteps - 1
			if fromAbs < lastSentOffset {
				fromAbs = lastSentOffset
			}
			tailSteps := allSteps[fromAbs:]
			deltaPayload := map[string]any{
				"type":               "update",
				"delta":              true,
				"cascadeId":          cascadeID,
				"trajectoryId":       cascadeID,
				"title":              payload["title"],
				"status":             payload["status"],
				"isRunning":          payload["isRunning"],
				"rev":                rev,
				"stepsFrom":          fromAbs - lastSentOffset,
				"stepsOffset":        lastSentOffset,
				"totalSteps":         total,
				"hasMoreSteps":       lastSentOffset > 0,
				"steps":              tailSteps,
				"pendingInteraction": payload["pendingInteraction"],
			}
			if m, ok := payload["contextMeter"]; ok {
				deltaPayload["contextMeter"] = m
			}
			if am, ok := payload["activeModel"]; ok {
				deltaPayload["activeModel"] = am
			}
			lastSentSteps = total
			lastSentRev = rev
			return conn.WriteJSON(deltaPayload)
		}

		applyCodexPagedWindow(payload, stepWindow)
		off, _ := payload["stepsOffset"].(int)
		lastSentOffset = off
		lastSentSteps = total
		lastSentRev = rev
		payload["type"] = "init"
		return conn.WriteJSON(payload)
	}

	if err := sendSnapshot(true); err != nil {
		return
	}

	closedCh := make(chan struct{})
	go func() {
		defer close(closedCh)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	pingTicker := time.NewTicker(20 * time.Second)
	defer pingTicker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time
	// Check idle threads for work started by Desktop without waking unloaded sessions.
	probe := time.NewTicker(5 * time.Second)
	defer probe.Stop()

	for {
		select {
		case <-closedCh:
			return
		case <-probe.C:
			if messagesMode && (!joined || lastSentRev == 0) {
				ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				var resp struct{ Thread codex.ThreadSummary }
				err := c.Call(ctx, "thread/read", map[string]any{"threadId": cascadeID}, &resp)
				cancel()
				if err == nil {
					codexThreadCacheMu.RLock()
					ct := codexThreadCache[cascadeID]
					changed := ct == nil || ct.dirty || resp.Thread.UpdatedAt != ct.thread.UpdatedAt || resp.Thread.Status.Type != ct.thread.Status.Type || resp.Thread.Status.Type == "active"
					codexThreadCacheMu.RUnlock()
					if changed || lastSentRev == 0 {
						markCodexThreadDirty(cascadeID)
						if sendSnapshot(false) != nil {
							return
						}
					}
				}
			}
		case <-listCh:
			if debounce == nil {
				debounce = time.NewTimer(300 * time.Millisecond)
				debounceCh = debounce.C
			}
		case ev := <-events:
			if messagesMode && ev.Method == "connection/ready" {
				joined = false
				lastSentRev = 0
				if sendSnapshot(true) != nil {
					return
				}
				continue
			}
			if messagesMode && ev.ThreadID == cascadeID && (ev.Method == "thread/queue/changed" || ev.Method == "turn/started" || ev.Method == "turn/completed") {
				refreshQueue = true
			}
			// Strictly ignore events belonging to other threads or global noise without a threadId
			// so scrolling up in an idle conversation is never interrupted.
			if ev.ThreadID != cascadeID {
				continue
			}
			if debounce == nil {
				debounce = time.NewTimer(150 * time.Millisecond)
				debounceCh = debounce.C
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			if err := sendSnapshot(false); err != nil {
				return
			}
		case <-pingTicker.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

func (p *Proxy) handleCodexNew(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req struct {
		WorkspaceURI string `json:"workspaceUri"`
		ProjectID    string `json:"projectId"`
		Cwd          string `json:"cwd"`
		Prompt       string `json:"prompt"`
		Model        string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONResponse(w, 400, map[string]any{"error": "无效会话参数"})
		return
	}
	cwd := req.Cwd
	if cwd == "" && req.WorkspaceURI != "" {
		var err error
		cwd, err = codexWorkspace(req.WorkspaceURI)
		if err != nil {
			writeJSONResponse(w, 400, map[string]any{"error": err.Error()})
			return
		}
	}
	modelName, effort := splitCodexModelAndEffort(req.Model)
	params := map[string]any{}
	if id, _, _ := strings.Cut(req.ProjectID, "#"); id != "" && id != "outside-of-project" && !strings.HasPrefix(id, "file:") {
		params["projectId"] = id
	}
	if cwd != "" {
		params["cwd"] = cwd
	}
	if modelName != "" {
		params["model"] = modelName
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var resp struct {
		Thread codex.ThreadSummary `json:"thread"`
	}
	if err := c.Call(ctx, "thread/start", params, &resp); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	markCodexListDirty()

	if req.Prompt != "" {
		ap, sp := codexTurnPolicyForThread(resp.Thread.ID)
		turnParams := map[string]any{
			"threadId":       resp.Thread.ID,
			"input":          []map[string]any{{"type": "text", "text": req.Prompt}},
			"approvalPolicy": ap,
			"sandboxPolicy":  sp,
		}
		if modelName != "" {
			turnParams["model"] = modelName
		}
		if effort != "" {
			turnParams["effort"] = effort
		}
		applyCodexPolicy(resp.Thread.ID, turnParams)
		if err := c.Call(ctx, "turn/start", turnParams, nil); err != nil {
			writeJSONResponse(w, 502, map[string]any{"error": err.Error(), "cascadeId": resp.Thread.ID})
			return
		}
		markCodexThreadDirty(resp.Thread.ID)
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"cascadeId": resp.Thread.ID,
		"threadId":  resp.Thread.ID,
	})
}

func (p *Proxy) handleCodexSendMessage(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	if connected, _ := c.Status(); !connected {
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{
			"error": "Codex 尚未连接，消息未发送；请先启动并连接电脑端服务",
		})
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	var req struct {
		DeliveryStrategy   int
		ClientMessageID    string
		Media              []codexMedia
		MediaAttachmentIDs []string
		Attachments        []struct{ ID string }
		CascadeID          string `json:"cascadeId"`
		WorkspaceURI       string `json:"workspaceUri"`
		Text               string `json:"text"`
		Model              string `json:"model"`
		CascadeConfig      struct {
			PlannerConfig struct {
				RequestedModel struct {
					Model string `json:"model"`
				} `json:"requestedModel"`
			} `json:"plannerConfig"`
		} `json:"cascadeConfig"`
		Items []struct {
			Text string `json:"text"`
			Item *struct {
				SlashCommand *struct {
					Info *struct {
						Name string `json:"name"`
					} `json:"info"`
				} `json:"slashCommand"`
			} `json:"item"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.CascadeID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid SendUserCascadeMessage payload"})
		return
	}

	// The mobile context meter sends compact as a structured slash command with
	// no text. Codex exposes compaction as a native app-server RPC; forwarding it
	// as "$compact" would make the model treat it as ordinary user text.
	compactOnly := len(req.Items) == 1 && req.Items[0].Item != nil &&
		req.Items[0].Item.SlashCommand != nil && req.Items[0].Item.SlashCommand.Info != nil &&
		strings.EqualFold(strings.TrimSpace(req.Items[0].Item.SlashCommand.Info.Name), "compact") &&
		strings.TrimSpace(req.Items[0].Text) == "" && len(req.Media) == 0 && len(req.MediaAttachmentIDs) == 0 &&
		len(req.Attachments) == 0
	if compactOnly {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := c.Call(ctx, "thread/compact/start", map[string]any{"threadId": req.CascadeID}, nil); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "Codex 无法压缩当前会话：" + err.Error()})
			return
		}
		markCodexThreadDirty(req.CascadeID)
		markCodexListDirty()
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true, "compacted": true})
		return
	}
	reviewCommand := len(req.Items) > 0 && req.Items[0].Item != nil && req.Items[0].Item.SlashCommand != nil &&
		req.Items[0].Item.SlashCommand.Info != nil &&
		strings.EqualFold(strings.TrimSpace(req.Items[0].Item.SlashCommand.Info.Name), "review")
	for i := 1; i < len(req.Items); i++ {
		item := req.Items[i]
		if item.Item != nil && item.Item.SlashCommand != nil {
			reviewCommand = false
			break
		}
	}
	if reviewCommand && len(req.Media) == 0 && len(req.MediaAttachmentIDs) == 0 && len(req.Attachments) == 0 {
		var instructions []string
		for _, item := range req.Items[1:] {
			if strings.TrimSpace(item.Text) != "" {
				instructions = append(instructions, strings.TrimSpace(item.Text))
			}
		}
		target := map[string]any{"type": "uncommittedChanges"}
		if prompt := strings.TrimSpace(strings.Join(instructions, "\n")); prompt != "" {
			target = map[string]any{"type": "custom", "instructions": prompt}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := c.Call(ctx, "review/start", map[string]any{
			"threadId": req.CascadeID,
			"target":   target,
			"delivery": "inline",
		}, nil); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "Codex did not accept the review command: " + err.Error()})
			return
		}
		markCodexThreadDirty(req.CascadeID)
		markCodexListDirty()
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "accepted": true})
		return
	}

	var slashPrefix []string
	var texts []string
	for _, it := range req.Items {
		if it.Item != nil && it.Item.SlashCommand != nil && it.Item.SlashCommand.Info != nil && it.Item.SlashCommand.Info.Name != "" {
			slashPrefix = append(slashPrefix, strings.TrimSpace(it.Item.SlashCommand.Info.Name))
		}
		if it.Text != "" {
			texts = append(texts, it.Text)
		}
	}
	text := strings.TrimSpace(strings.Join(texts, "\n"))
	if text == "" {
		text = strings.TrimSpace(req.Text)
	}
	for _, a := range req.Attachments {
		req.MediaAttachmentIDs = append(req.MediaAttachmentIDs, a.ID)
	}
	var input []map[string]any
	var err error
	if text != "" || len(req.Media) > 0 || len(req.MediaAttachmentIDs) > 0 {
		input, err = codexInputs(text, req.Media, req.MediaAttachmentIDs)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	} else if len(slashPrefix) == 0 {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "消息为空"})
		return
	}
	if len(slashPrefix) > 0 {
		skillCtx, skillCancel := context.WithTimeout(r.Context(), 8*time.Second)
		skills, skillErr := codexSkillsForThread(skillCtx, c, req.CascadeID, req.WorkspaceURI, false)
		skillCancel()
		if skillErr != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "Codex skills unavailable"})
			return
		}
		byName := make(map[string]codexSkill, len(skills))
		for _, skill := range skills {
			if skill.Enabled {
				byName[strings.ToLower(strings.TrimSpace(skill.Name))] = skill
			}
		}
		for _, name := range slashPrefix {
			skill, ok := byName[strings.ToLower(strings.TrimSpace(name))]
			if !ok {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "Codex 不支持此斜杠命令：" + name})
				return
			}
			input = append(input, map[string]any{"type": "skill", "name": skill.Name, "path": skill.Path})
		}
	}

	rawModel := strings.TrimSpace(req.Model)
	if rawModel == "" {
		rawModel = strings.TrimSpace(req.CascadeConfig.PlannerConfig.RequestedModel.Model)
	}
	modelName, effort := splitCodexModelAndEffort(rawModel)

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	turnParams := map[string]any{
		"threadId": req.CascadeID,
		"input":    input,
	}
	if modelName != "" && !strings.HasPrefix(modelName, "MODEL_PLACEHOLDER_") {
		turnParams["model"] = modelName
	}
	if effort != "" {
		turnParams["effort"] = effort
	}

	if req.ClientMessageID == "" {
		req.ClientMessageID = r.Header.Get("X-Client-Message-Id")
	}
	err = sendCodexInput(ctx, c, req.CascadeID, req.ClientMessageID, req.DeliveryStrategy, turnParams)
	if err != nil {
		slog.Warn("[Codex] turn/start failed", "threadId", req.CascadeID, "err", err)
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	markCodexThreadDirty(req.CascadeID)
	markCodexListDirty()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleCodexStop(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID      string `json:"cascadeId"`
		ConversationID string `json:"conversationId"`
		TurnID         string `json:"turnId"`
	}
	_ = json.Unmarshal(body, &req)
	tid := req.CascadeID
	if tid == "" {
		tid = req.ConversationID
	}
	if tid == "" {
		tid = r.URL.Query().Get("cascadeId")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var resp struct{ Thread codex.ThreadSummary }
	if tid == "" {
		writeJSONResponse(w, 400, map[string]any{"error": "缺少会话 ID"})
		return
	}
	if err := c.Call(ctx, "thread/read", map[string]any{"threadId": tid, "includeTurns": true}, &resp); err != nil {
		writeJSONResponse(w, 502, map[string]any{"error": err.Error()})
		return
	}
	turn := activeCodexTurn(resp.Thread)
	if turn == "" || req.TurnID != "" && req.TurnID != turn {
		writeJSONResponse(w, 409, map[string]any{"error": "该轮次已结束，请刷新会话"})
		return
	}
	if err := c.Call(ctx, "turn/interrupt", map[string]any{"threadId": tid, "turnId": turn}, nil); err != nil {
		writeJSONResponse(w, 502, map[string]any{"error": err.Error()})
		return
	}
	markCodexThreadDirty(tid)
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleCodexDeleteThread(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID string `json:"cascadeId"`
	}
	_ = json.Unmarshal(body, &req)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	_ = c.Call(ctx, "thread/delete", map[string]any{"threadId": req.CascadeID}, nil)
	codexThreadCacheMu.Lock()
	delete(codexThreadCache, req.CascadeID)
	codexThreadCacheMu.Unlock()
	markCodexListDirty()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleCodexArchiveThread(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID string `json:"cascadeId"`
		Archived  *bool  `json:"archived"`
	}
	_ = json.Unmarshal(body, &req)
	method := "thread/archive"
	if req.Archived != nil && !*req.Archived {
		method = "thread/unarchive"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	_ = c.Call(ctx, method, map[string]any{"threadId": req.CascadeID}, nil)
	markCodexListDirty()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Proxy) handleCodexForkThread(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		CascadeID string `json:"cascadeId"`
	}
	_ = json.Unmarshal(body, &req)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var resp struct {
		Thread codex.ThreadSummary `json:"thread"`
	}
	if err := c.Call(ctx, "thread/fork", map[string]any{"threadId": req.CascadeID}, &resp); err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	markCodexListDirty()
	writeJSONResponse(w, http.StatusOK, map[string]any{"cascadeId": resp.Thread.ID, "threadId": resp.Thread.ID})
}

// handleCodexEvents implements the standard /gateway/events WebSocket protocol (hello/beat/changed)
// so returning from background apps keeps the connection health indicator live and auto-refreshes lists.
func (p *Proxy) handleCodexEvents(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	conn, err := gatewayWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	events, unsub := c.Subscribe()
	defer unsub()

	listCh := make(chan struct{}, 1)
	codexListNotifyMu.Lock()
	codexListNotifiers[listCh] = struct{}{}
	codexListNotifyMu.Unlock()
	defer func() {
		codexListNotifyMu.Lock()
		delete(codexListNotifiers, listCh)
		codexListNotifyMu.Unlock()
	}()

	desktopState := func() string {
		connected, _ := c.Status()
		if connected {
			return "ok"
		}
		return "down"
	}

	rev := uint64(nextEngineRev())
	_ = conn.WriteJSON(eventsFrame{
		Type:    "hello",
		Rev:     rev,
		TS:      time.Now().UnixMilli(),
		Desktop: desktopState(),
	})

	closedCh := make(chan struct{})
	go func() {
		defer close(closedCh)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	beatSec := 10
	if q := r.URL.Query().Get("beatSec"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n >= 3 && n <= 30 {
			beatSec = n
		}
	}
	beatTicker := time.NewTicker(time.Duration(beatSec) * time.Second)
	defer beatTicker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time

	for {
		select {
		case <-closedCh:
			return
		case <-listCh:
			if debounce == nil {
				debounce = time.NewTimer(300 * time.Millisecond)
				debounceCh = debounce.C
			}
		case ev := <-events:
			switch ev.Method {
			case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
				continue
			}
			if debounce == nil {
				debounce = time.NewTimer(600 * time.Millisecond)
				debounceCh = debounce.C
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			rev = uint64(nextEngineRev())
			if err := conn.WriteJSON(eventsFrame{
				Type:    "changed",
				Rev:     rev,
				TS:      time.Now().UnixMilli(),
				Desktop: desktopState(),
			}); err != nil {
				return
			}
		case <-beatTicker.C:
			if err := conn.WriteJSON(eventsFrame{
				Type:    "beat",
				Rev:     rev,
				TS:      time.Now().UnixMilli(),
				Desktop: desktopState(),
			}); err != nil {
				return
			}
		}
	}
}

func (p *Proxy) handleCodexInteraction(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req codexReply
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	tid := req.CascadeID
	if tid == "" {
		tid = req.TrajectoryID
	}
	pa := c.PendingApprovalFor(tid)
	if pa == nil || req.RequestID != pa.RequestID {
		writeJSONResponse(w, 409, map[string]any{"error": "审批已失效，请刷新会话"})
		return
	}
	result, err := codexResponse(pa, req)
	if err != nil {
		writeJSONResponse(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if err := c.RespondApproval(tid, req.RequestID, result); err != nil {
		writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	markCodexThreadDirty(tid)
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}
