package proxy

import (
	"antigravity-mobile/internal/codex"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCodexDesktopReadOnly(t *testing.T) {
	if os.Getenv("MCODEX_READ_ONLY_TEST") != "1" {
		t.Skip("requires a running Desktop")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	ep, err := codex.DiscoverEndpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ep.SocketPath == "" {
		t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", ep.URL)
	}
	c := codex.NewClient()
	c.Start()
	defer c.Stop()
	threads, err := fetchCodexThreadListCached(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	all, err := codexPages[codex.ThreadSummary](ctx, c, "thread/list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	unique := map[string]bool{}
	for _, th := range all {
		unique[th.ID] = true
	}
	t.Logf("default distinct=%d", len(unique))
	for _, th := range threads {
		delete(unique, th.ID)
	}
	if len(unique) > 0 {
		t.Errorf("missing %d threads", len(unique))
	}
	projects, err := codexProjects(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	official := 0
	for _, p := range projects {
		if p["id"] != "" {
			official++
		}
	}
	t.Logf("threads=%d projects=%d roots=%d", len(threads), official, len(projects))
	for _, th := range threads {
		if th.Status.Type != "active" {
			continue
		}
		payload, _, err := buildCodexTrajectoryPayload(ctx, c, th.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		applyMessageWindow(payload, url.Values{"limit": {"8"}}, nil)
		t.Logf("active turn found=%t, messages=%d returned=%d", payload["turnId"] != "", payload["totalMessages"], len(payload["messages"].([]CascadeMessageItem)))
		if payload["turnId"] == "" {
			t.Error("missing active turn")
		}
		break
	}
}

func TestCodexMobileRoutes(t *testing.T) {
	r := httptest.NewRequest("GET", "/gateway/events?engine=antigravity", nil)
	r.Header.Set("X-Mgy-Engine", "codex")
	if currentRequestEngine(r) != "codex" {
		t.Fatal("explicit header lost")
	}
	r.AddCookie(&http.Cookie{Name: "mgy_engine", Value: "codex"})
	r.Header.Set("X-Mgy-Engine", "antigravity")
	r.URL.RawQuery = ""
	if currentRequestEngine(r) != "antigravity" {
		t.Fatal("cookie overrode AGY")
	}
}

func TestCodexContextMeterMapsUsageAndWindow(t *testing.T) {
	rollout := t.TempDir() + `\\rollout.jsonl`
	line := `{"type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":200000,"total_token_usage":{"total_tokens":153000,"input_tokens":120000,"cached_input_tokens":30000,"cache_write_input_tokens":0,"output_tokens":33000,"reasoning_output_tokens":9000},"last_token_usage":{"total_tokens":51000,"input_tokens":40000,"cached_input_tokens":10000,"cache_write_input_tokens":0,"output_tokens":11000,"reasoning_output_tokens":3000}}}}` + "\n"
	if err := os.WriteFile(rollout, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}

	snap := readLastRolloutTokenUsage(rollout)
	if snap == nil {
		t.Fatal("expected rollout token usage snapshot")
	}
	meter := buildCodexContextMeter(codex.NewClient(), codex.ThreadSummary{ID: "thread", Path: rollout, Turns: []codex.Turn{{DurationMs: 2300}}}, "Codex model")
	if got := meter["usedTokens"]; got != int64(40000) {
		t.Fatalf("usedTokens = %v, want current prompt input 40000", got)
	}
	if got := meter["percentage"]; got != 20.0 {
		t.Fatalf("percentage = %v, want 20", got)
	}
	if got := meter["sessionTotalTokens"]; got != int64(153000) {
		t.Fatalf("sessionTotalTokens = %v, want 153000", got)
	}
	if got := meter["cacheHitRate"]; got == nil || *got.(*float64) != 25 {
		t.Fatalf("cacheHitRate = %v, want 25", got)
	}
	if got := meter["sessionCacheHitRate"]; got == nil || *got.(*float64) != 25 {
		t.Fatalf("sessionCacheHitRate = %v, want 25", got)
	}
	if got := meter["turnDurationSec"]; got != 2.3 {
		t.Fatalf("turnDurationSec = %v, want 2.3", got)
	}
	if got := meter["tokensPerSecond"]; got != 0 {
		t.Fatalf("Codex TPS should stay unset without output-stream timing, got %v", got)
	}
}

func TestCodexToolResultsAndFailedTurnAreProjected(t *testing.T) {
	var thread codex.ThreadSummary
	raw := `{"id":"thread","status":{"type":"idle"},"turns":[{"id":"turn","status":"failed","error":{"message":"","additionalDetails":"provider request failed"},"items":[{"id":"mcp1","type":"mcpToolCall","server":"fastctx","tool":"fastctx_glob","status":"completed","arguments":{"pattern":"**/*.go"},"result":{"content":[{"type":"text","text":"Found 3 files"}],"structuredContent":null,"_meta":null}},{"id":"cmd1","type":"commandExecution","command":"fastctx glob **/*.go","cwd":"D:/repo","status":"completed","aggregatedOutput":"a.go\\nb.go\\nc.go","exitCode":0,"durationMs":1500}]}]}`
	if err := json.Unmarshal([]byte(raw), &thread); err != nil {
		t.Fatal(err)
	}

	_, messages, _ := parseCodexThreadTurns(thread)
	if len(messages) < 1 {
		t.Fatalf("unexpected tool projection: %+v", messages)
	}
	var tools *CascadeMessageItem
	for i := range messages {
		if messages[i].Type == "tools" {
			tools = &messages[i]
			break
		}
	}
	if tools == nil || len(tools.ToolDetails) != 2 {
		t.Fatalf("tool message missing details: %+v", messages)
	}
	mcp := tools.ToolDetails[0]
	if !strings.Contains(mcp.Markdown, "Found 3 files") || !strings.Contains(mcp.Markdown, `"pattern": "**/*.go"`) {
		t.Fatalf("MCP arguments/result not visible: %+v", mcp)
	}
	command := tools.ToolDetails[1]
	if !strings.Contains(command.Output, "a.go") || command.ExitCode == nil || *command.ExitCode != 0 {
		t.Fatalf("command output not projected: %+v", command)
	}
	if !codexThreadHasError(thread) || codexThreadErrorMessage(thread) != "provider request failed" {
		t.Fatalf("failed turn was not identified: %+v", thread.Turns[0])
	}
	if got := codexThreadRunStatus(thread, false); got != "CASCADE_RUN_STATUS_ERROR" {
		t.Fatalf("failed turn status = %q, want error status for Android quick continue", got)
	}
	thread.Turns = append(thread.Turns, codex.Turn{ID: "recovered", Status: "completed"})
	if codexThreadHasError(thread) || codexThreadRunStatus(thread, false) != "CASCADE_RUN_STATUS_IDLE" || codexThreadErrorMessage(thread) != "" {
		t.Fatal("an older failed turn must not leave the successfully completed conversation in error state")
	}
}

func TestCleanCodexUserMessageDecodesEscapedLineBreaks(t *testing.T) {
	got := cleanCodexUserMessage(`第一行\n第二行\r\n第三行`)
	if got != "第一行\n第二行\n第三行" {
		t.Fatalf("escaped line breaks were not decoded: %q", got)
	}
	code := "请检查 `\\n` 字面量\n```text\n\\n\n```"
	if got := normalizeCodexEscapedLineBreaks(code); got != code {
		t.Fatalf("normalizer changed fenced code or real line breaks: %q", got)
	}
}

func TestNormalizeCodexFileCitation(t *testing.T) {
	raw := `查看结果 :codex-file-citation{path="D:/100 Work/output/浙江行测A卷-手写作答.pdf" purpose="output"}`
	got := normalizeCodexMarkdownLinks(raw)
	if strings.Contains(got, ":codex-file-citation") {
		t.Fatalf("Codex citation tag leaked into rendered text: %q", got)
	}
	if !strings.Contains(got, `[下载 浙江行测A卷-手写作答.pdf](file:///D:/100%20Work/output/浙江行测A卷-手写作答.pdf)`) {
		t.Fatalf("Codex citation was not converted to a file link: %q", got)
	}
}

func TestCodexMobileRPC(t *testing.T) {
	calls := make(chan map[string]any, 12)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := gatewayWSUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var req map[string]any
			if ws.ReadJSON(&req) != nil {
				return
			}
			var result any = map[string]any{}
			switch req["method"] {
			case "initialize":
			case "initialized":
				continue
			case "thread/read", "thread/resume":
				tid, _ := req["params"].(map[string]any)["threadId"].(string)
				if tid == "race" && req["method"] == "thread/resume" {
					result = json.RawMessage(`{"thread":{"id":"race","status":{"type":"idle"},"turns":[]}}`)
				} else if tid == "race" {
					result = json.RawMessage(`{"thread":{"id":"race","status":{"type":"active"},"turns":[{"id":"new-active","status":"inProgress"}]}}`)
				} else {
					result = json.RawMessage(`{"thread":{"id":"t","status":{"type":"active"},"turns":[{"id":"active","status":"inProgress"}]}}`)
				}
			case "thread/list":
				if req["params"].(map[string]any)["cursor"] == nil {
					result = json.RawMessage(`{"data":[{"id":"a"},{"id":"a"}],"nextCursor":"page2"}`)
				} else {
					result = json.RawMessage(`{"data":[{"id":"b"},{"id":"a","updatedAt":42}]}`)
				}
			default:
				calls <- req
				if req["method"] == "turn/start" {
					if params, _ := req["params"].(map[string]any); params["threadId"] == "race" {
						if ws.WriteJSON(map[string]any{"id": req["id"], "error": map[string]any{"code": -32000, "message": "thread race already has an active writer"}}) != nil {
							return
						}
						continue
					}
				}
			}
			if ws.WriteJSON(map[string]any{"id": req["id"], "result": result}) != nil {
				return
			}
		}
	}))
	defer server.Close()
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "ws"+strings.TrimPrefix(server.URL, "http"))
	c := codex.NewClient()
	c.Start()
	defer c.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	list, err := fetchCodexThreadListCached(ctx, c, true)
	if err != nil || len(list) != 2 || list[0].UpdatedAt != 42 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	for _, op := range []struct {
		body, method, id string
		code             int
	}{
		{`{"cascadeId":"t","model":"gpt-5-codex","items":[{"item":{"slashCommand":{"info":{"name":"compact"}}}}]}`, "thread/compact/start", "compact", 200},
		{`{"cascadeId":"t","items":[{"text":"follow"}],"deliveryStrategy":1}`, "turn/steer", "1", 200},
		{`{"cascadeId":"t","items":[{"text":"follow"}],"deliveryStrategy":1}`, "", "1", 200},
		{`{"cascadeId":"t","media":[{"inlineData":"YWJj","mimeType":"image/png"}],"deliveryStrategy":2}`, "thread/queue/add", "2", 200},
		{`{"cascadeId":"t","turnId":"old"}`, "", "", 409},
		{`{"cascadeId":"t","turnId":"active"}`, "turn/interrupt", "", 200},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(op.body))
		r.Header.Set("X-Client-Message-Id", op.id)
		if op.id != "" {
			new(Proxy).handleCodexSendMessage(w, r, c)
		} else {
			new(Proxy).handleCodexStop(w, r, c)
		}
		if w.Code != op.code {
			t.Fatalf("%s: %d %s", op.method, w.Code, w.Body.String())
		}
		if op.method == "" {
			if len(calls) != 0 {
				t.Fatal("unexpected RPC")
			}
			continue
		}
		select {
		case call := <-calls:
			params := call["params"].(map[string]any)
			if call["method"] != op.method || op.id != "" && op.method != "thread/compact/start" && params["clientUserMessageId"] != op.id || op.method == "turn/steer" && params["expectedTurnId"] != "active" || op.method == "turn/interrupt" && params["turnId"] != "active" {
				t.Fatal(call)
			}
			if op.method == "thread/compact/start" && (params["threadId"] != "t" || params["input"] != nil) {
				t.Fatalf("compact must use native thread RPC, got %#v", params)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"cascadeId":"race","items":[{"text":"phone follow-up"}]}`))
	r.Header.Set("X-Client-Message-Id", "race-client-id")
	new(Proxy).handleCodexSendMessage(w, r, c)
	if w.Code != http.StatusOK {
		t.Fatalf("active-writer race send: %d %s", w.Code, w.Body.String())
	}
	for _, wantMethod := range []string{"turn/start", "turn/steer"} {
		select {
		case call := <-calls:
			if call["method"] != wantMethod {
				t.Fatalf("race recovery method = %v, want %s", call["method"], wantMethod)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestCodexSlashCommandsListAndInvokeNativeSkills(t *testing.T) {
	calls := make(chan map[string]any, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := gatewayWSUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var req map[string]any
			if ws.ReadJSON(&req) != nil {
				return
			}
			var result any = map[string]any{}
			switch req["method"] {
			case "initialize":
			case "initialized":
				continue
			case "thread/read":
				result = json.RawMessage(`{"thread":{"id":"slash-thread","cwd":"C:\\work\\repo","status":{"type":"idle"},"turns":[]}}`)
			case "thread/resume":
				result = json.RawMessage(`{"thread":{"id":"slash-thread","cwd":"C:\\work\\repo","status":{"type":"idle"},"turns":[]}}`)
			case "skills/list":
				params := req["params"].(map[string]any)
				if cwds, ok := params["cwds"].([]any); ok && (len(cwds) != 1 || cwds[0] != `C:\work\repo`) {
					t.Errorf("skills/list cwds = %#v", cwds)
				}
				result = json.RawMessage(`{"data":[{"cwd":"C:\\work\\repo","skills":[{"name":"code-review","description":"Review code","path":"C:\\skills\\code-review\\SKILL.md","enabled":true,"scope":"repo"},{"name":"disabled-skill","path":"C:\\skills\\disabled\\SKILL.md","enabled":false,"scope":"repo"}]}]}`)
			default:
				calls <- req
			}
			if ws.WriteJSON(map[string]any{"id": req["id"], "result": result}) != nil {
				return
			}
		}
	}))
	defer server.Close()
	t.Setenv("MCODEX_DESKTOP_APP_SERVER_URL", "ws"+strings.TrimPrefix(server.URL, "http"))
	c := codex.NewClient()
	c.Start()
	defer c.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	p := &Proxy{}

	listRec := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodPost, "/gateway/slash-commands", strings.NewReader(`{"cascadeId":"slash-thread"}`))
	p.handleCodexSkills(listRec, listReq, c)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var listed struct {
		Commands []SlashCommandOption `json:"commands"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Commands) != 3 || listed.Commands[0].Name != "compact" || listed.Commands[1].Name != "review" || listed.Commands[2].Name != "code-review" || listed.Commands[2].Kind != "skill" {
		t.Fatalf("unexpected Codex slash commands: %#v", listed.Commands)
	}

	sendRec := httptest.NewRecorder()
	sendReq := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"cascadeId":"slash-thread","items":[{"item":{"slashCommand":{"info":{"name":"code-review"}}}},{"text":" inspect this change"}]}`))
	sendReq.Header.Set("X-Client-Message-Id", "codex-skill-test")
	p.handleCodexSendMessage(sendRec, sendReq, c)
	if sendRec.Code != http.StatusOK {
		t.Fatalf("skill send status=%d body=%s", sendRec.Code, sendRec.Body.String())
	}
	select {
	case call := <-calls:
		if call["method"] != "turn/start" {
			t.Fatalf("skill invocation method=%v", call["method"])
		}
		params := call["params"].(map[string]any)
		input := params["input"].([]any)
		if len(input) != 2 {
			t.Fatalf("skill invocation input=%#v", input)
		}
		textInput, skillInput := input[0].(map[string]any), input[1].(map[string]any)
		if textInput["type"] != "text" || textInput["text"] != "inspect this change" || skillInput["type"] != "skill" || skillInput["name"] != "code-review" || skillInput["path"] != `C:\skills\code-review\SKILL.md` {
			t.Fatalf("skill was not passed as native Codex input: %#v", input)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	reviewRec := httptest.NewRecorder()
	reviewReq := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"cascadeId":"slash-thread","items":[{"item":{"slashCommand":{"info":{"name":"review"}}}}]}`))
	p.handleCodexSendMessage(reviewRec, reviewReq, c)
	if reviewRec.Code != http.StatusOK {
		t.Fatalf("review command status=%d body=%s", reviewRec.Code, reviewRec.Body.String())
	}
	select {
	case call := <-calls:
		params := call["params"].(map[string]any)
		target := params["target"].(map[string]any)
		if call["method"] != "review/start" || params["threadId"] != "slash-thread" || target["type"] != "uncommittedChanges" {
			t.Fatalf("review command did not use native Codex RPC: %#v", call)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
