package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"antigravity-mobile/internal/codex"
)

// handleCodexConversationAnnotations keeps the Android client on its existing
// UpdateConversationAnnotations contract while translating each field to the
// native Codex app-server RPC.
func (p *Proxy) handleCodexConversationAnnotations(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req struct {
		CascadeIDs       []string       `json:"cascadeIds"`
		Annotations      map[string]any `json:"annotations"`
		MergeAnnotations bool           `json:"mergeAnnotations"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.CascadeIDs) == 0 {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "无效会话标注参数"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	for _, threadID := range req.CascadeIDs {
		threadID = strings.TrimSpace(threadID)
		if threadID == "" {
			continue
		}
		if raw, ok := req.Annotations["title"]; ok {
			name, _ := raw.(string)
			if err := c.Call(ctx, "thread/name/set", map[string]any{"threadId": threadID, "name": strings.TrimSpace(name)}, nil); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
				return
			}
		}
		if raw, ok := req.Annotations["archived"]; ok {
			archived, _ := raw.(bool)
			method := "thread/archive"
			if !archived {
				method = "thread/unarchive"
			}
			if err := c.Call(ctx, method, map[string]any{"threadId": threadID}, nil); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
				return
			}
		}
		if raw, ok := req.Annotations["projectId"]; ok {
			projectID, _ := raw.(string)
			projectID = strings.TrimSpace(projectID)
			if projectID == "outside-of-project" || strings.HasPrefix(projectID, "file:") {
				projectID = ""
			}
			if id, _, found := strings.Cut(projectID, "#"); found {
				projectID = id
			}
			if err := c.Call(ctx, "thread/metadata/update", map[string]any{"threadId": threadID, "projectId": projectID}, nil); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
				return
			}
		}
		if raw, ok := req.Annotations["markedAsUnread"]; ok {
			unread, _ := raw.(bool)
			if err := updateCodexReadState(ctx, c, threadID, unread); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	markCodexListDirty()
	for _, threadID := range req.CascadeIDs {
		markCodexThreadDirty(threadID)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func updateCodexReadState(ctx context.Context, c *codex.Client, threadID string, unread bool) error {
	var readResp struct {
		ReadState *struct {
			Revision string `json:"revision"`
		} `json:"readState"`
	}
	if err := c.Call(ctx, "thread/read", map[string]any{"threadId": threadID}, &readResp); err != nil {
		return err
	}
	revision := ""
	if readResp.ReadState != nil {
		revision = readResp.ReadState.Revision
	}
	op := "read"
	if unread {
		op = "unread"
	}
	return c.Call(ctx, "thread/readState/update", map[string]any{
		"threadId":         threadID,
		"operation":        map[string]any{"type": op},
		"expectedRevision": revision,
	}, nil)
}

func (p *Proxy) handleCodexSearchConversations(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req struct{ Query, SearchTerm string }
	_ = json.Unmarshal(body, &req)
	term := strings.TrimSpace(req.Query)
	if term == "" {
		term = strings.TrimSpace(req.SearchTerm)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var resp struct {
		Data []struct {
			Thread  codex.ThreadSummary `json:"thread"`
			Snippet string              `json:"snippet"`
		} `json:"data"`
		NextCursor string `json:"nextCursor"`
	}
	params := map[string]any{"searchTerm": term, "sortKey": "updated_at", "sortDirection": "desc", "limit": 100}
	var out []map[string]any
	seen := map[string]bool{}
	for {
		if err := c.Call(ctx, "thread/search", params, &resp); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		for _, item := range resp.Data {
			if item.Thread.ID == "" || seen[item.Thread.ID] {
				continue
			}
			seen[item.Thread.ID] = true
			out = append(out, codexSearchResult(item.Thread, item.Snippet))
		}
		if resp.NextCursor == "" {
			break
		}
		params["cursor"] = resp.NextCursor
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"results": out})
}

func codexSearchResult(t codex.ThreadSummary, snippet string) map[string]any {
	return map[string]any{
		"cascadeId":        t.ID,
		"title":            t.EffectiveTitle(),
		"workspaceName":    t.EffectiveCwd(),
		"lastModifiedTime": codexTimeString(t.UpdatedAt),
		"snippet":          snippet,
	}
}

func codexTimeString(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format(time.RFC3339)
}

func (p *Proxy) handleCodexArchivedConversations(w http.ResponseWriter, r *http.Request, c *codex.Client) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	threads, err := codexPages[codex.ThreadSummary](ctx, c, "thread/list", map[string]any{"sortKey": "updated_at", "archived": true})
	if err != nil {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(threads))
	for _, t := range threads {
		items = append(items, codexTrajectorySummary(t, true))
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i]["lastModifiedTime"].(string) > items[j]["lastModifiedTime"].(string)
	})
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	start := min(offset, len(items))
	end := min(start+limit, len(items))
	page := items[start:end]
	summaries := make(map[string]any, len(page))
	ordered := make([]string, 0, len(page))
	for _, item := range page {
		id, _ := item["id"].(string)
		delete(item, "id")
		summaries[id] = item
		ordered = append(ordered, id)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"trajectorySummaries": summaries,
		"orderedIds":          ordered,
		"total":               len(items), "offset": offset, "limit": limit,
		"hasMore": end < len(items), "nextOffset": end,
	})
}

func codexTrajectorySummary(t codex.ThreadSummary, archived bool) map[string]any {
	status := "CASCADE_RUN_STATUS_IDLE"
	if strings.EqualFold(t.Status.Type, "active") {
		status = "CASCADE_RUN_STATUS_RUNNING"
	}
	annotations := map[string]any{"archived": archived}
	if t.Name != "" {
		annotations["title"] = t.Name
	}
	if t.ProjectID != "" {
		annotations["projectId"] = t.ProjectID
	}
	workspaces := []map[string]any{}
	if cwd := t.EffectiveCwd(); cwd != "" {
		workspaces = append(workspaces, map[string]any{"workspaceFolderAbsoluteUri": pathToFileURI(cwd)})
	}
	return map[string]any{
		"id":                 t.ID,
		"summary":            t.EffectiveTitle(),
		"status":             status,
		"stepCount":          len(t.Turns) * 2,
		"lastModifiedTime":   codexTimeString(t.UpdatedAt),
		"createdTime":        codexTimeString(t.CreatedAt),
		"workspaces":         workspaces,
		"annotations":        annotations,
		"trajectoryMetadata": map[string]any{"projectId": t.ProjectID},
	}
}
