package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"antigravity-mobile/internal/opencode"

	"github.com/gorilla/websocket"
)

func useOpenCodeTestServer(t *testing.T, serverURL string) {
	t.Helper()
	t.Setenv(opencode.ServerModeEnv, "")
	t.Setenv(opencode.ServiceFileEnv, "")
	t.Setenv(opencode.ServerURLEnv, serverURL)
}

func TestOpenCodeUsesSharedEngineAndGatewayRoutes(t *testing.T) {
	projectDir := t.TempDir()
	t.Setenv("MULTIGRAVITY_ALLOWED_WORKSPACE_ROOTS", projectDir)
	inboxDir := t.TempDir()
	t.Setenv("MGY_INBOX_DIR", inboxDir)
	monthDir := filepath.Join(inboxDir, "2026-12")
	if err := os.MkdirAll(monthDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(monthDir, "0123456789abcdef-phone.png"), []byte("test-image"), 0o600); err != nil {
		t.Fatal(err)
	}
	createCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"version":"test"}`))
		case "/api/session":
			if r.Method == http.MethodPost {
				createCalls++
				var request struct {
					Location struct {
						Directory string `json:"directory"`
					} `json:"location"`
					Model struct {
						ProviderID string `json:"providerID"`
						ID         string `json:"id"`
						Variant    string `json:"variant"`
					} `json:"model"`
				}
				if json.NewDecoder(r.Body).Decode(&request) != nil || request.Location.Directory != projectDir || request.Model.ProviderID != "anthropic" || request.Model.ID != "claude-sonnet" || request.Model.Variant != "high" {
					t.Errorf("create session payload=%#v", request)
				}
				_, _ = io.WriteString(w, mustJSON(t, map[string]any{"data": map[string]any{"id": "ses_new", "projectID": "prj_1", "title": "New session", "time": map[string]int64{"created": 1760000000000, "updated": 1760000000000}, "location": map[string]string{"directory": projectDir}}}))
			} else {
				_, _ = w.Write([]byte(`{"data":[{"id":"ses_123","projectID":"prj_1","title":"OpenCode session","time":{"created":1760000000000,"updated":1760000005000},"location":{"directory":"C:\\work\\demo"}},{"id":"ses_error","projectID":"prj_1","title":"Failed OpenCode session","time":{"created":1760000000000,"updated":1760000005000},"location":{"directory":"C:\\work\\demo"}}],"cursor":{"next":null,"previous":null}}`))
			}
		case "/api/session/active":
			_, _ = w.Write([]byte(`{"data":{"ses_123":{"status":{"type":"busy"}}}}`))
		case "/api/session/ses_123":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_123","projectID":"prj_1","title":"OpenCode session","model":{"providerID":"anthropic","id":"claude-sonnet","variant":"high"},"location":{"directory":"C:\\work\\demo"},"cost":0.0123,"tokens":{"input":1000,"output":100,"reasoning":20,"cache":{"read":800,"write":0}},"time":{"created":1760000000000,"updated":1760003600000}}}`))
		case "/api/session/ses_error":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_error","projectID":"prj_1","title":"Failed OpenCode session","location":{"directory":"C:\\work\\demo"},"time":{"created":1760000000000,"updated":1760000005000}}}`))
		case "/api/session/ses_123/interrupt":
			if r.Method != http.MethodPost {
				t.Errorf("interrupt method=%s want POST", r.Method)
			}
			_, _ = w.Write([]byte(`{"interrupted":true}`))
		case "/api/session/ses_123/diff":
			_, _ = io.WriteString(w, `{"data":[{"file":`+mustJSON(t, filepath.Join(projectDir, "main.go"))+`,"before":"one\nold\nlast\n","after":"one\nnew\nlast\n","additions":1,"deletions":1}]}`)
		case "/api/session/ses_123/message":
			if r.URL.Query().Get("order") == "desc" {
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_assistant","type":"assistant","content":[{"type":"text","text":"hi there"}],"model":{"providerID":"anthropic","modelID":"claude-sonnet"},"tokens":{"input":500,"output":20,"reasoning":10,"cache":{"read":150}},"time":{"created":1760000001000,"firstToken":1760000001500,"streamed":1760000002500,"completed":1760000002600}}]}`))
			} else if cursor := r.URL.Query().Get("cursor"); cursor != "" {
				if cursor != "cursor-2" || r.URL.Query().Get("order") != "" {
					t.Errorf("message cursor request=%s", r.URL.RawQuery)
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_later_user","type":"user","text":"later page","time":{"created":1760000002000}}],"cursor":{"next":null,"previous":"cursor-2"}}`))
			} else {
				if r.URL.Query().Get("order") != "asc" {
					t.Errorf("message order=%q want asc", r.URL.Query().Get("order"))
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_user","type":"user","text":"hello","time":{"created":1760000000000}},{"id":"msg_assistant","type":"assistant","content":[{"type":"reasoning","text":"thinking one"},{"type":"tool","name":"execute","state":{"status":"completed","title":"","input":{"code":"git status --short"},"content":"working tree clean"}},{"type":"reasoning","text":"thinking two"},{"type":"tool","name":"read_file","state":{"status":"completed","title":"README.md","input":{"path":"README.md"},"content":"read"}},{"type":"text","text":"hi there"}],"model":{"providerID":"anthropic","modelID":"claude-sonnet"},"tokens":{"input":500,"output":20,"reasoning":10,"cache":{"read":150}},"time":{"created":1760000001000,"firstToken":1760000001500,"streamed":1760000002500,"completed":1760000002600}}],"cursor":{"next":"cursor-2","previous":null}}`))
			}
		case "/api/session/ses_error/message":
			if r.URL.Query().Get("order") == "desc" {
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_error","type":"assistant","error":{"name":"ProviderError","message":"request failed"},"content":[],"time":{"created":1760000001000}}]}`))
			} else {
				_, _ = w.Write([]byte(`{"data":[{"id":"msg_user_error","type":"user","text":"fail please","time":{"created":1760000000000}},{"id":"msg_error","type":"assistant","error":{"name":"ProviderError","message":"request failed"},"content":[],"time":{"created":1760000001000}}],"cursor":{"next":null,"previous":null}}`))
			}
		case "/api/session/ses_123/prompt":
			if r.Method != http.MethodPost {
				t.Errorf("prompt method=%s want POST", r.Method)
			}
			var prompt map[string]any
			if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
				t.Errorf("decode prompt: %v", err)
			} else if prompt["text"] == "write tests" {
				if prompt["id"] != "msg_client-msg-1" {
					t.Errorf("text prompt=%#v", prompt)
				}
			} else if prompt["text"] == "" {
				files, _ := prompt["files"].([]any)
				if len(files) != 2 || !strings.HasPrefix(files[0].(map[string]any)["uri"].(string), "data:image/png;base64,") ||
					files[1].(map[string]any)["name"] != "phone.png" || !strings.HasPrefix(files[1].(map[string]any)["uri"].(string), "file:") {
					t.Errorf("image prompt files=%#v", prompt["files"])
				}
			} else {
				t.Errorf("prompt body=%#v", prompt)
			}
			_, _ = io.WriteString(w, `{"data":{"id":"client-msg-1"}}`)
		case "/api/session/ses_new/prompt":
			var prompt map[string]any
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&prompt) != nil || prompt["text"] != "Start the project" || prompt["id"] != "msg_create-1" {
				t.Errorf("initial prompt=%#v method=%s", prompt, r.Method)
			}
			_, _ = io.WriteString(w, `{"data":{"id":"msg_create-1"}}`)
		case "/api/session/ses_123/model":
			var selection struct {
				Model struct {
					ProviderID string `json:"providerID"`
					ID         string `json:"id"`
					Variant    string `json:"variant"`
				} `json:"model"`
			}
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&selection) != nil || selection.Model.ProviderID != "anthropic" || selection.Model.ID != "claude-sonnet" || selection.Model.Variant != "high" {
				t.Errorf("model selection=%#v method=%s", selection, r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/model":
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet","modelID":"claude-sonnet","providerID":"anthropic","name":"Claude Sonnet","enabled":true,"capabilities":{"input":["text","image"],"output":["text"],"tools":true},"variants":[{"id":"high"}],"limit":{"context":200000,"output":8192}}]}`))
		case "/api/experimental/session/ses_123/context/usage":
			if r.URL.Query().Get("topItems") != "3" {
				t.Errorf("context usage query=%q", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"data":{"sessionID":"ses_123","throughSeq":9,"compacted":false,"compactionCount":0,"estimatedTotal":720,"window":{"measured":720,"limit":200000,"lastOutput":20,"lastReasoning":10},"cache":{"last":{"input":500,"cacheRead":150,"cacheWrite":0},"session":{"input":1000,"cacheRead":800,"cacheWrite":0},"misses":0},"media":{"count":0,"bytes":0},"prompt":{"source":"live","system":[],"tools":[]},"buckets":[{"id":"chat","tokens":200,"count":1,"items":[{"id":"msg_user","label":"hello","tokens":200,"chars":5,"ref":{"kind":"message","messageID":"msg_user"}}]},{"id":"reasoning","tokens":40,"count":1,"items":[]},{"id":"shell","tokens":400,"count":1,"items":[{"id":"tool-1","label":"git status","tokens":400,"chars":10,"ref":{"kind":"part","messageID":"msg_assistant","toolName":"execute"}}]},{"id":"baseline","tokens":80,"count":1,"items":[]}],"steps":[]}}`)
		case "/api/experimental/session/ses_error/context/usage":
			w.WriteHeader(http.StatusNotFound)
		case "/api/mcp":
			if got := r.URL.Query().Get("location[directory]"); got != `C:\work\demo` {
				t.Errorf("MCP location directory=%q want %q", got, `C:\work\demo`)
			}
			_, _ = w.Write([]byte(`{"data":[{"name":"context7","status":{"status":"connected"}},{"name":"private-docs","status":{"status":"needs_auth"}},{"name":"broken","status":{"status":"failed","error":"connection refused"}}]}`))
		case "/api/skill":
			if got := r.URL.Query().Get("location[directory]"); got != `C:\work\demo` {
				t.Errorf("skills location directory=%q want %q", got, `C:\work\demo`)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"review","name":"code-review","description":"Review changes","path":"C:\\skills\\review\\SKILL.md","content":"# Review"}]}`))
		case "/api/plugin":
			_, _ = io.WriteString(w, `{"data":[{"id":"lint-plugin","source":{"type":"package","target":"lint-plugin","version":"1.2.0"},"state":{"status":"active"},"features":{"server":true}}]}`)
		case "/api/experimental/schedule":
			if r.Method == http.MethodPost {
				var payload struct {
					SessionID string            `json:"sessionID"`
					Name      string            `json:"name"`
					When      map[string]string `json:"when"`
					Prompt    string            `json:"prompt"`
				}
				if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.SessionID != "ses_123" || payload.Name != "Daily review" || payload.When["cron"] != "0 9 * * *" || payload.When["tz"] != "Asia/Shanghai" || payload.Prompt != "Review the changes" {
					t.Errorf("schedule create payload=%#v", payload)
				}
				_, _ = io.WriteString(w, `{"data":{"id":"sch_new","name":"Daily review","sessionID":"ses_123","when":{"type":"cron","cron":"0 9 * * *","tz":"Asia/Shanghai"},"tz":"Asia/Shanghai","action":{"type":"prompt","prompt":"Review the changes"},"status":"active","runCount":0,"time":{"created":1760000000000,"updated":1760000000000}}}`)
			} else {
				_, _ = io.WriteString(w, `{"data":[{"id":"sch_1","name":"Daily review","sessionID":"ses_123","when":{"type":"cron","cron":"0 9 * * *","tz":"Asia/Shanghai"},"tz":"Asia/Shanghai","action":{"type":"prompt","prompt":"Review the changes"},"status":"active","nextDueAt":1760000000000,"lastFiredAt":1759990000000,"runCount":2,"time":{"created":1750000000000,"updated":1750000000000}}]}`)
			}
		case "/api/experimental/schedule/sch_1/pause":
			if r.Method != http.MethodPost {
				t.Errorf("schedule pause method=%s want POST", r.Method)
			}
			w.WriteHeader(http.StatusOK)
		case "/api/experimental/schedule/sch_1":
			if r.Method != http.MethodDelete {
				t.Errorf("schedule delete method=%s want DELETE", r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/experimental/job":
			_, _ = io.WriteString(w, `{"data":[{"kind":"shell","id":"job_1","sessionID":"ses_123","status":"running","title":"go test","time":{"started":1760000000000},"shellID":"shell_1","command":"go test ./..."},{"kind":"subagent","id":"job_2","sessionID":"ses_123","status":"completed","title":"finished","time":{"started":1760000000000,"completed":1760000001000},"childSessionID":"ses_child","agent":"reviewer","description":"Review"}]}`)
		case "/api/experimental/mcp/context7/connect":
			if r.Method != http.MethodPost {
				t.Errorf("MCP connect method=%s want POST", r.Method)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/project":
			_, _ = w.Write([]byte(`[{"id":"prj_1","name":"demo","canonical":` + mustJSON(t, projectDir) + `}]`))
		default:
			if strings.HasSuffix(r.URL.Path, "/permission") || strings.HasSuffix(r.URL.Path, "/form") {
				_, _ = io.WriteString(w, `{"data":[]}`)
			} else {
				t.Errorf("unexpected OpenCode request: %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			}
		}
	}))
	defer server.Close()
	useOpenCodeTestServer(t, server.URL)

	p := &Proxy{}
	selectRec := httptest.NewRecorder()
	selectReq := httptest.NewRequest(http.MethodPost, "/gateway/engine", strings.NewReader(`{"engine":"opencode"}`))
	selectReq.Header.Set("Content-Type", "application/json")
	p.ServeHTTP(selectRec, selectReq)
	if selectRec.Code != http.StatusOK {
		t.Fatalf("select engine status=%d body=%s", selectRec.Code, selectRec.Body.String())
	}
	var selected map[string]any
	if err := json.Unmarshal(selectRec.Body.Bytes(), &selected); err != nil || selected["engine"] != "opencode" {
		t.Fatalf("engine response=%s err=%v", selectRec.Body.String(), err)
	}
	cookie := selectRec.Result().Cookies()
	if len(cookie) != 1 || cookie[0].Name != "mgy_engine" || cookie[0].Value != "opencode" {
		t.Fatalf("engine cookie=%v", cookie)
	}

	statusRec := httptest.NewRecorder()
	statusReq := httptest.NewRequest(http.MethodGet, "/gateway/status", nil)
	statusReq.AddCookie(cookie[0])
	p.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK || !strings.Contains(statusRec.Body.String(), `"version":"opencode-server"`) {
		t.Fatalf("shared status route=%d %s", statusRec.Code, statusRec.Body.String())
	}

	resourceRec := httptest.NewRecorder()
	resourceReq := httptest.NewRequest(http.MethodGet, "/gateway/projects", nil)
	resourceReq.AddCookie(cookie[0])
	p.ServeHTTP(resourceRec, resourceReq)
	var mappedProjects []map[string]any
	if err := json.Unmarshal(resourceRec.Body.Bytes(), &mappedProjects); err != nil || resourceRec.Code != http.StatusOK {
		t.Fatalf("shared projects route=%d %s", resourceRec.Code, resourceRec.Body.String())
	}
	if len(mappedProjects) != 1 || mappedProjects[0]["id"] != "prj_1" || mappedProjects[0]["path"] != projectDir || !strings.HasPrefix(mappedProjects[0]["uri"].(string), "file:") || mappedProjects[0]["backend"] != "opencode" {
		t.Fatalf("OpenCode project was not mapped to the shared project contract: %#v", mappedProjects)
	}

	modelsRec := httptest.NewRecorder()
	modelsReq := httptest.NewRequest(http.MethodPost, "/gateway/models", strings.NewReader(`{}`))
	modelsReq.AddCookie(cookie[0])
	p.ServeHTTP(modelsRec, modelsReq)
	var modelResponse struct {
		Models []ModelOption `json:"models"`
	}
	if err := json.Unmarshal(modelsRec.Body.Bytes(), &modelResponse); err != nil || modelsRec.Code != http.StatusOK {
		t.Fatalf("shared model list=%d %s err=%v", modelsRec.Code, modelsRec.Body.String(), err)
	}
	if len(modelResponse.Models) != 1 || modelResponse.Models[0].ID != "anthropic/claude-sonnet#high" || !modelResponse.Models[0].SupportsImages {
		t.Fatalf("OpenCode models were not mapped to the shared model contract: %#v", modelResponse.Models)
	}
	if modelResponse.Models[0].Tag != "anthropic" {
		t.Fatalf("OpenCode provider was not retained for model search: %#v", modelResponse.Models[0])
	}

	mcpRec := httptest.NewRecorder()
	mcpReq := httptest.NewRequest(http.MethodGet, "/gateway/opencode/mcp?conversationId=ses_123", nil)
	mcpReq.AddCookie(cookie[0])
	p.ServeHTTP(mcpRec, mcpReq)
	var mcpResponse struct {
		States []struct {
			Spec struct {
				ServerName string `json:"serverName"`
			} `json:"spec"`
			Status            string `json:"status"`
			Error             string `json:"error"`
			NeedsPluginSignIn bool   `json:"needsPluginSignIn"`
		} `json:"states"`
	}
	if err := json.Unmarshal(mcpRec.Body.Bytes(), &mcpResponse); err != nil || mcpRec.Code != http.StatusOK {
		t.Fatalf("OpenCode MCP states=%d %s err=%v", mcpRec.Code, mcpRec.Body.String(), err)
	}
	if len(mcpResponse.States) != 3 || mcpResponse.States[0].Spec.ServerName != "context7" || mcpResponse.States[0].Status != "MCP_SERVER_STATUS_READY" || !mcpResponse.States[1].NeedsPluginSignIn || mcpResponse.States[2].Error != "connection refused" {
		t.Fatalf("OpenCode MCP states were not mapped to the shared mobile contract: %#v", mcpResponse.States)
	}

	skillsRec := httptest.NewRecorder()
	skillsReq := httptest.NewRequest(http.MethodGet, "/gateway/opencode/skills?conversationId=ses_123", nil)
	skillsReq.AddCookie(cookie[0])
	p.ServeHTTP(skillsRec, skillsReq)
	var skillsResponse struct {
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Content     string `json:"content"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(skillsRec.Body.Bytes(), &skillsResponse); err != nil || skillsRec.Code != http.StatusOK {
		t.Fatalf("OpenCode skills=%d %s err=%v", skillsRec.Code, skillsRec.Body.String(), err)
	}
	if len(skillsResponse.Skills) != 1 || skillsResponse.Skills[0].Name != "code-review" || skillsResponse.Skills[0].Path != `C:\skills\review\SKILL.md` || skillsResponse.Skills[0].Content != "# Review" {
		t.Fatalf("OpenCode skills were not mapped to the shared mobile contract: %#v", skillsResponse.Skills)
	}

	pluginsRec := httptest.NewRecorder()
	pluginsReq := httptest.NewRequest(http.MethodGet, "/gateway/opencode/plugins", nil)
	pluginsReq.AddCookie(cookie[0])
	p.ServeHTTP(pluginsRec, pluginsReq)
	var pluginsResponse struct {
		Plugins []struct {
			ID        string `json:"id"`
			Version   string `json:"version"`
			Installed bool   `json:"installed"`
			Enabled   bool   `json:"enabled"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(pluginsRec.Body.Bytes(), &pluginsResponse); err != nil || pluginsRec.Code != http.StatusOK {
		t.Fatalf("OpenCode plugins=%d %s err=%v", pluginsRec.Code, pluginsRec.Body.String(), err)
	}
	if len(pluginsResponse.Plugins) != 1 || pluginsResponse.Plugins[0].ID != "lint-plugin" || pluginsResponse.Plugins[0].Version != "1.2.0" || !pluginsResponse.Plugins[0].Installed || !pluginsResponse.Plugins[0].Enabled {
		t.Fatalf("OpenCode plugins were not mapped to the mobile contract: %#v", pluginsResponse.Plugins)
	}

	automationsRec := httptest.NewRecorder()
	automationsReq := httptest.NewRequest(http.MethodGet, "/gateway/opencode/automations", nil)
	automationsReq.AddCookie(cookie[0])
	p.ServeHTTP(automationsRec, automationsReq)
	var automationsResponse struct {
		Automations []struct {
			ID        string `json:"id"`
			Status    string `json:"status"`
			Cron      string `json:"cronExpression"`
			Prompt    string `json:"prompt"`
			NextRunAt string `json:"nextRunAt"`
		} `json:"automations"`
		Events []any `json:"events"`
	}
	if err := json.Unmarshal(automationsRec.Body.Bytes(), &automationsResponse); err != nil || automationsRec.Code != http.StatusOK {
		t.Fatalf("OpenCode schedules=%d %s err=%v", automationsRec.Code, automationsRec.Body.String(), err)
	}
	if len(automationsResponse.Automations) != 1 || automationsResponse.Automations[0].ID != "sch_1" || automationsResponse.Automations[0].Status != "READY" || automationsResponse.Automations[0].Cron != "0 9 * * *" || automationsResponse.Automations[0].Prompt != "Review the changes" || len(automationsResponse.Events) != 0 {
		t.Fatalf("OpenCode schedules were not mapped from native schedule records: %#v", automationsResponse)
	}

	jobsRec := httptest.NewRecorder()
	jobsReq := httptest.NewRequest(http.MethodGet, "/gateway/tasks/background", nil)
	jobsReq.AddCookie(cookie[0])
	p.ServeHTTP(jobsRec, jobsReq)
	var jobsResponse struct {
		Tasks []struct {
			TaskID       string `json:"taskId"`
			Conversation string `json:"conversationId"`
			Command      string `json:"commandLine"`
			StartTime    string `json:"startTime"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(jobsRec.Body.Bytes(), &jobsResponse); err != nil || jobsRec.Code != http.StatusOK {
		t.Fatalf("OpenCode jobs=%d %s err=%v", jobsRec.Code, jobsRec.Body.String(), err)
	}
	if len(jobsResponse.Tasks) != 1 || jobsResponse.Tasks[0].TaskID != "job_1" || jobsResponse.Tasks[0].Conversation != "ses_123" || jobsResponse.Tasks[0].Command != "go test ./..." || jobsResponse.Tasks[0].StartTime == "" {
		t.Fatalf("OpenCode jobs were not mapped to running tasks: %#v", jobsResponse.Tasks)
	}

	mcpActionRec := httptest.NewRecorder()
	mcpActionReq := httptest.NewRequest(http.MethodPost, "/gateway/opencode/mcp/connect", strings.NewReader(`{"name":"context7","connected":true}`))
	mcpActionReq.AddCookie(cookie[0])
	p.ServeHTTP(mcpActionRec, mcpActionReq)
	if mcpActionRec.Code != http.StatusOK {
		t.Fatalf("OpenCode MCP connect=%d %s", mcpActionRec.Code, mcpActionRec.Body.String())
	}

	scheduleActionRec := httptest.NewRecorder()
	scheduleActionReq := httptest.NewRequest(http.MethodPost, "/gateway/opencode/automations/manage", strings.NewReader(`{"sidecarId":"sch_1","action":"pause"}`))
	scheduleActionReq.AddCookie(cookie[0])
	p.ServeHTTP(scheduleActionRec, scheduleActionReq)
	if scheduleActionRec.Code != http.StatusOK {
		t.Fatalf("OpenCode schedule pause=%d %s", scheduleActionRec.Code, scheduleActionRec.Body.String())
	}

	scheduleCreateRec := httptest.NewRecorder()
	scheduleCreateReq := httptest.NewRequest(http.MethodPost, "/gateway/opencode/automations/create", strings.NewReader(`{"name":"Daily review","cron":"0 9 * * *","prompt":"Review the changes","sessionId":"ses_123","timeZone":"Asia/Shanghai"}`))
	scheduleCreateReq.AddCookie(cookie[0])
	p.ServeHTTP(scheduleCreateRec, scheduleCreateReq)
	if scheduleCreateRec.Code != http.StatusOK || !strings.Contains(scheduleCreateRec.Body.String(), `"id":"sch_new"`) {
		t.Fatalf("OpenCode schedule create=%d %s", scheduleCreateRec.Code, scheduleCreateRec.Body.String())
	}

	listRec := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodPost, "/api/exa.language_server_pb.LanguageServerService/GetAllCascadeTrajectories", nil)
	listReq.AddCookie(cookie[0])
	p.ServeHTTP(listRec, listReq)
	var listResp struct {
		Summaries map[string]map[string]any `json:"trajectorySummaries"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || listRec.Code != http.StatusOK {
		t.Fatalf("shared conversation list=%d %s err=%v", listRec.Code, listRec.Body.String(), err)
	}
	item := listResp.Summaries["ses_123"]
	if item["summary"] != "OpenCode session" || item["status"] != "CASCADE_RUN_STATUS_RUNNING" || item["stepCount"] != float64(1) {
		t.Fatalf("session was not mapped to the shared conversation contract: %#v", item)
	}
	if got := listResp.Summaries["ses_error"]["status"]; got != "CASCADE_RUN_STATUS_ERROR" {
		t.Fatalf("failed OpenCode session status=%v, want error", got)
	}

	historyRec := httptest.NewRecorder()
	historyReq := httptest.NewRequest(http.MethodGet, "/gateway/cascade/messages?cascadeId=ses_123", nil)
	historyReq.AddCookie(cookie[0])
	p.ServeHTTP(historyRec, historyReq)
	var history struct {
		Messages     []CascadeMessageItem `json:"messages"`
		Steps        []map[string]any     `json:"steps"`
		TurnOutline  []TurnOutlineItem    `json:"turnOutline"`
		ContextMeter *ContextMeterItem    `json:"contextMeter"`
		Status       string               `json:"status"`
		HasError     bool                 `json:"hasError"`
	}
	if err := json.Unmarshal(historyRec.Body.Bytes(), &history); err != nil || historyRec.Code != http.StatusOK {
		t.Fatalf("shared message history=%d %s err=%v", historyRec.Code, historyRec.Body.String(), err)
	}
	if len(history.Messages) != 4 || history.Messages[0].Text != "hello" || history.Messages[1].Type != "tools" || history.Messages[1].Thinking != "thinking one\nthinking two" || history.Messages[2].Text != "hi there" || history.Messages[2].Type != "agent" || history.Messages[3].Text != "later page" {
		t.Fatalf("OpenCode messages were not mapped to the shared message contract: %#v", history.Messages)
	}
	if len(history.Messages[1].ToolDetails) != 2 || history.Messages[1].ToolDetails[0].Command != "git status --short" || history.Messages[1].ToolDetails[0].Output != "working tree clean" || history.Messages[1].ToolDetails[0].Kind != "terminal" {
		t.Fatalf("OpenCode tool output was not preserved: %#v", history.Messages[1].ToolDetails)
	}

	firstPageRec := httptest.NewRecorder()
	firstPageReq := httptest.NewRequest(http.MethodGet, "/gateway/cascade/messages?cascadeId=ses_123&limit=2", nil)
	firstPageReq.AddCookie(cookie[0])
	p.ServeHTTP(firstPageRec, firstPageReq)
	var firstPage struct {
		Messages      []CascadeMessageItem `json:"messages"`
		TotalMessages int                  `json:"totalMessages"`
		NextOffset    int                  `json:"nextOffset"`
		HasMore       bool                 `json:"hasMore"`
	}
	if err := json.Unmarshal(firstPageRec.Body.Bytes(), &firstPage); err != nil || firstPageRec.Code != http.StatusOK {
		t.Fatalf("OpenCode first history page=%d %s err=%v", firstPageRec.Code, firstPageRec.Body.String(), err)
	}
	if len(firstPage.Messages) != 2 || firstPage.Messages[0].Text != "hi there" || firstPage.Messages[1].Text != "later page" || firstPage.TotalMessages != 4 || firstPage.NextOffset != 2 || !firstPage.HasMore {
		t.Fatalf("OpenCode history first page=%#v", firstPage)
	}
	olderPageRec := httptest.NewRecorder()
	olderPageReq := httptest.NewRequest(http.MethodGet, "/gateway/cascade/messages?cascadeId=ses_123&limit=2&offset=2", nil)
	olderPageReq.AddCookie(cookie[0])
	p.ServeHTTP(olderPageRec, olderPageReq)
	var olderPage struct {
		Messages   []CascadeMessageItem `json:"messages"`
		NextOffset int                  `json:"nextOffset"`
		HasMore    bool                 `json:"hasMore"`
	}
	if err := json.Unmarshal(olderPageRec.Body.Bytes(), &olderPage); err != nil || olderPageRec.Code != http.StatusOK {
		t.Fatalf("OpenCode older history page=%d %s err=%v", olderPageRec.Code, olderPageRec.Body.String(), err)
	}
	if len(olderPage.Messages) != 2 || olderPage.Messages[0].ID != "msg_user" || olderPage.Messages[1].Type != "tools" || olderPage.NextOffset != 0 || olderPage.HasMore {
		t.Fatalf("OpenCode older history page=%#v", olderPage)
	}
	if len(history.Steps) != 4 || history.Steps[0]["type"] != "CORTEX_STEP_TYPE_USER_INPUT" || history.Steps[1]["type"] != "CORTEX_STEP_TYPE_PLANNER_RESPONSE" {
		t.Fatalf("OpenCode messages were not mapped to the shared step contract: %#v", history.Steps)
	}
	if len(history.TurnOutline) != 2 {
		t.Fatalf("OpenCode turn outline has %d turns, want 2: %#v", len(history.TurnOutline), history.TurnOutline)
	}
	if history.ContextMeter == nil || history.ContextMeter.UsedTokens != 720 || history.ContextMeter.MaxTokens != 200000 {
		t.Fatalf("OpenCode context meter=%#v", history.ContextMeter)
	}
	if history.ContextMeter.TimeToFirstToken != 0.5 || history.ContextMeter.StreamingDuration != 1 || history.ContextMeter.TokensPerSecond != 20 {
		t.Fatalf("OpenCode timing metrics=%#v", history.ContextMeter)
	}
	if history.ContextMeter.Breakdown == nil || len(history.ContextMeter.Breakdown.Categories) != 4 || history.ContextMeter.Breakdown.TopConsumers[0].MessageID != "msg_assistant" {
		t.Fatalf("OpenCode context breakdown missing: %#v", history.ContextMeter)
	}
	if history.ContextMeter.SessionCostUSD != 0.0123 || history.ContextMeter.SessionTotalTokens != 1920 || history.ContextMeter.SessionDuration != 3600 {
		t.Fatalf("OpenCode session usage was not mapped from upstream: %#v", history.ContextMeter)
	}

	changesRec := httptest.NewRecorder()
	changesReq := httptest.NewRequest(http.MethodPost, "/gateway/cascade/changes", strings.NewReader(`{"cascadeId":"ses_123","offset":0,"limit":1}`))
	changesReq.AddCookie(cookie[0])
	p.ServeHTTP(changesRec, changesReq)
	var changes CascadeChangesResponse
	if err := json.Unmarshal(changesRec.Body.Bytes(), &changes); err != nil || changesRec.Code != http.StatusOK {
		t.Fatalf("OpenCode changes route=%d %s err=%v", changesRec.Code, changesRec.Body.String(), err)
	}
	if len(changes.Files) != 1 || changes.Files[0].FileName != "main.go" || changes.Files[0].Additions != 1 || changes.Files[0].Deletions != 1 || len(changes.Files[0].DiffLines) != 4 || changes.Files[0].DiffLines[1].Type != "DELETE" || changes.Files[0].DiffLines[2].Type != "INSERT" {
		t.Fatalf("OpenCode change diff was not mapped: %#v", changes)
	}

	errorHistoryRec := httptest.NewRecorder()
	errorHistoryReq := httptest.NewRequest(http.MethodGet, "/gateway/cascade/messages?cascadeId=ses_error", nil)
	errorHistoryReq.AddCookie(cookie[0])
	p.ServeHTTP(errorHistoryRec, errorHistoryReq)
	var errorHistory struct {
		Messages    []CascadeMessageItem `json:"messages"`
		TurnOutline []TurnOutlineItem    `json:"turnOutline"`
		Status      string               `json:"status"`
		HasError    bool                 `json:"hasError"`
	}
	if err := json.Unmarshal(errorHistoryRec.Body.Bytes(), &errorHistory); err != nil || errorHistoryRec.Code != http.StatusOK {
		t.Fatalf("OpenCode error history=%d %s err=%v", errorHistoryRec.Code, errorHistoryRec.Body.String(), err)
	}
	if !errorHistory.HasError || errorHistory.Status != "CASCADE_RUN_STATUS_ERROR" || len(errorHistory.Messages) != 2 || errorHistory.Messages[1].Status != "error" || len(errorHistory.TurnOutline) != 1 || !errorHistory.TurnOutline[0].HasError {
		t.Fatalf("OpenCode error was not reflected in history and turn outline: %#v", errorHistory)
	}

	sendRec := httptest.NewRecorder()
	sendReq := httptest.NewRequest(http.MethodPost, "/api/exa.language_server_pb.LanguageServerService/SendUserCascadeMessage", strings.NewReader(`{"cascadeId":"ses_123","clientMessageId":"client-msg-1","model":"anthropic/claude-sonnet#high","items":[{"text":"write tests"}]}`))
	sendReq.AddCookie(cookie[0])
	p.ServeHTTP(sendRec, sendReq)
	if sendRec.Code != http.StatusOK || !strings.Contains(sendRec.Body.String(), `"accepted":true`) {
		t.Fatalf("shared send message=%d %s", sendRec.Code, sendRec.Body.String())
	}
	imageSendRec := httptest.NewRecorder()
	imageSendReq := httptest.NewRequest(http.MethodPost, "/api/exa.language_server_pb.LanguageServerService/SendUserCascadeMessage", strings.NewReader(`{"cascadeId":"ses_123","media":[{"inlineData":"cGhvbmUtaW1hZ2U=","mimeType":"image/png"}],"mediaAttachmentIds":["0123456789abcdef"]}`))
	imageSendReq.AddCookie(cookie[0])
	p.ServeHTTP(imageSendRec, imageSendReq)
	if imageSendRec.Code != http.StatusOK || !strings.Contains(imageSendRec.Body.String(), `"accepted":true`) {
		t.Fatalf("shared image send=%d %s", imageSendRec.Code, imageSendRec.Body.String())
	}

	createRec := httptest.NewRecorder()
	createReq := httptest.NewRequest(http.MethodPost, "/gateway/cascade/new", strings.NewReader(`{"projectId":"prj_1","prompt":"Start the project","model":"anthropic/claude-sonnet#high"}`))
	createReq.Header.Set("Idempotency-Key", "create-1")
	createReq.AddCookie(cookie[0])
	p.ServeHTTP(createRec, createReq)
	var created CreateCascadeResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || createRec.Code != http.StatusOK || created.CascadeID != "ses_new" || created.Status != "ok" {
		t.Fatalf("create session=%d %s err=%v", createRec.Code, createRec.Body.String(), err)
	}
	duplicateRec := httptest.NewRecorder()
	duplicateReq := httptest.NewRequest(http.MethodPost, "/gateway/cascade/new", strings.NewReader(`{"prompt":"must not create again"}`))
	duplicateReq.Header.Set("Idempotency-Key", "create-1")
	duplicateReq.AddCookie(cookie[0])
	p.ServeHTTP(duplicateRec, duplicateReq)
	if duplicateRec.Code != http.StatusOK || createCalls != 1 {
		t.Fatalf("idempotent create status=%d createCalls=%d body=%s", duplicateRec.Code, createCalls, duplicateRec.Body.String())
	}

	stopRec := httptest.NewRecorder()
	stopReq := httptest.NewRequest(http.MethodPost, "/gateway/cascade/task/stop", strings.NewReader(`{"cascadeId":"ses_123","stepIndex":2,"taskId":"task-2"}`))
	stopReq.AddCookie(cookie[0])
	p.ServeHTTP(stopRec, stopReq)
	if stopRec.Code != http.StatusOK || !strings.Contains(stopRec.Body.String(), `"ok":true`) {
		t.Fatalf("stop session=%d %s", stopRec.Code, stopRec.Body.String())
	}

	cancelRec := httptest.NewRecorder()
	cancelReq := httptest.NewRequest(http.MethodPost, "/api/exa.language_server_pb.LanguageServerService/CancelCascadeInvocation", strings.NewReader(`{"cascadeId":"ses_123"}`))
	cancelReq.Header.Set("X-Mgy-Engine", "opencode")
	p.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK || !strings.Contains(cancelRec.Body.String(), `"ok":true`) {
		t.Fatalf("cancel invocation=%d %s", cancelRec.Code, cancelRec.Body.String())
	}
}

func TestMapOpenCodeEditToolToMobileActivity(t *testing.T) {
	messages := mapOpenCodeMessages(map[string]any{
		"id":   "msg_edit",
		"type": "assistant",
		"content": []any{map[string]any{
			"type": "tool",
			"name": "edit",
			"state": map[string]any{
				"status":   "completed",
				"input":    map[string]any{"filePath": `C:\work\src\GatewaySwitcher.kt`},
				"output":   []any{map[string]any{"text": "Success. Updated the file.", "type": "text"}},
				"metadata": map[string]any{"additions": float64(20), "removals": float64(0)},
			},
		}},
	})
	if len(messages) != 1 || len(messages[0].ToolDetails) != 1 {
		t.Fatalf("OpenCode edit activity was not mapped: %#v", messages)
	}
	detail := messages[0].ToolDetails[0]
	if detail.Kind != "edit" || detail.FileName != "GatewaySwitcher.kt" || detail.Status != "done" ||
		detail.Additions != 20 || detail.Deletions != 0 || !detail.HasDiffStats || detail.Output != "" {
		t.Fatalf("OpenCode edit activity detail=%#v", detail)
	}

	patchMessages := mapOpenCodeMessages(map[string]any{
		"id":   "msg_patch",
		"type": "assistant",
		"content": []any{map[string]any{
			"type": "tool",
			"name": "patch",
			"state": map[string]any{
				"status": "completed",
				"input":  map[string]any{"patchText": "*** Begin Patch\n*** Update File: app/src/EngineRoute.kt\n@@\n-old\n+new\n*** End Patch"},
			},
		}},
	})
	if len(patchMessages) != 1 || len(patchMessages[0].ToolDetails) != 1 || patchMessages[0].ToolDetails[0].Kind != "edit" || patchMessages[0].ToolDetails[0].FileName != "EngineRoute.kt" {
		t.Fatalf("OpenCode patch activity was not mapped to an edited file: %#v", patchMessages)
	}
}

func TestMapOpenCodeAssistantTextWithErrorMarkerStaysVisible(t *testing.T) {
	messages := mapOpenCodeMessages(map[string]any{
		"id":    "msg_explained_error",
		"type":  "assistant",
		"error": map[string]any{"name": "ToolError", "message": "tool failed"},
		"content": []any{
			map[string]any{"type": "text", "text": "我会继续说明处理结果。"},
		},
	})
	if len(messages) != 1 || messages[0].Status == "error" || messages[0].Text != "我会继续说明处理结果。" {
		t.Fatalf("visible OpenCode assistant text was mapped as an error: %#v", messages)
	}
}

func TestOpenCodeToolTextExtractsStructuredTextBlocks(t *testing.T) {
	got := openCodeToolText([]any{
		map[string]any{"text": "Success. Updated the file.", "type": "text"},
	})
	if got != "Success. Updated the file." {
		t.Fatalf("structured OpenCode tool output=%q", got)
	}
}

func TestOpenCodeMeterKeepsLastUsageWhileNextTurnIsStreaming(t *testing.T) {
	previous := map[string]any{
		"tokens": map[string]any{"input": float64(1200), "output": float64(48)},
		"model":  map[string]any{"providerID": "provider", "id": "old-model"},
		"time":   map[string]any{"created": float64(1000), "firstToken": float64(1500), "streamed": float64(2500), "completed": float64(3000)},
	}
	current := map[string]any{
		"content": []any{map[string]any{"type": "reasoning", "text": "thinking"}},
		"model":   map[string]any{"providerID": "provider", "id": "current-model"},
		"time":    map[string]any{"created": float64(4000), "firstToken": float64(4500)},
	}
	got := openCodeMeterMessage(current, previous)
	tokens, _ := got["tokens"].(map[string]any)
	model, _ := got["model"].(map[string]any)
	timeInfo, _ := got["time"].(map[string]any)
	if openCodeNumber(tokens["input"]) != 1200 || openCodeNumber(tokens["output"]) != 48 {
		t.Fatalf("in-flight OpenCode turn reset prior token usage: %#v", got)
	}
	if model["id"] != "current-model" || openCodeNumber(timeInfo["created"]) != 1000 {
		t.Fatalf("current model or last complete usage timing was not retained: %#v", got)
	}
	if openCodeNumber(timeInfo["streamed"]) != 2500 || openCodeNumber(timeInfo["firstToken"]) != 1500 {
		t.Fatalf("last complete usage timing was overwritten by the in-flight message: %#v", timeInfo)
	}
}

func TestOpenCodeSessionStreamUsesSharedWebSocketContract(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			_, _ = io.WriteString(w, `{"version":"test"}`)
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Error("upstream response does not support streaming")
				return
			}
			_, _ = io.WriteString(w, "event: session.updated\ndata: {\"type\":\"session.updated\",\"properties\":{\"info\":{\"id\":\"ses_stream\"}}}\n\n")
			flusher.Flush()
			<-r.Context().Done()
		case "/api/session/ses_stream":
			_, _ = io.WriteString(w, `{"data":{"id":"ses_stream","title":"Stream test","location":{"directory":""},"time":{"created":1760000000000,"updated":1760000000000}}}`)
		case "/api/session/ses_stream/message":
			_, _ = io.WriteString(w, `{"data":[{"id":"msg_user","type":"user","text":"hello","time":{"created":1760000000000}},{"id":"msg_assistant","type":"assistant","content":[{"type":"text","text":"streamed answer"}],"time":{"created":1760000001000}}],"cursor":{"next":null,"previous":null}}`)
		case "/api/session/active":
			_, _ = io.WriteString(w, `{"data":{}}`)
		case "/api/session/ses_stream/permission", "/api/session/ses_stream/form":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "/api/experimental/session/ses_stream/context/usage":
			http.NotFound(w, r) // Optional upstream endpoint; stream rendering falls back to message usage.
		default:
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	useOpenCodeTestServer(t, upstream.URL)
	gateway := httptest.NewServer(&Proxy{})
	defer gateway.Close()

	selectResp, err := http.Post(gateway.URL+"/gateway/engine", "application/json", strings.NewReader(`{"engine":"opencode"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer selectResp.Body.Close()
	if selectResp.StatusCode != http.StatusOK {
		t.Fatalf("select engine status=%d", selectResp.StatusCode)
	}
	cookies := selectResp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("engine selection returned no cookie")
	}
	wsURL := "ws" + strings.TrimPrefix(gateway.URL, "http") + "/gateway/cascade/stream?cascadeId=ses_stream"
	header := http.Header{"Cookie": []string{cookies[0].String()}}
	conn, response, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		if response != nil {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("dial stream: %v status=%d body=%s", err, response.StatusCode, body)
		}
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var initFrame map[string]any
	if err := conn.ReadJSON(&initFrame); err != nil {
		t.Fatal(err)
	}
	if initFrame["type"] != "init" || initFrame["cascadeId"] != "ses_stream" {
		t.Fatalf("initial stream frame=%#v", initFrame)
	}
	steps, _ := initFrame["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("initial stream frame did not include rendered messages: %#v", initFrame)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var updateFrame map[string]any
	if err := conn.ReadJSON(&updateFrame); err != nil {
		t.Fatal(err)
	}
	if updateFrame["type"] != "update" || updateFrame["cascadeId"] != "ses_stream" {
		t.Fatalf("SSE event was not bridged to a conversation update: %#v", updateFrame)
	}
}

func TestOpenCodeSessionStreamPublishesAssistantTextDeltas(t *testing.T) {
	var answerMu sync.RWMutex
	answer := ""
	updates := make(chan string, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			_, _ = io.WriteString(w, `{"version":"test"}`)
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Error("upstream response does not support streaming")
				return
			}
			w.WriteHeader(http.StatusOK)
			flusher.Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case delta := <-updates:
					payload := map[string]any{
						"directory": "/workspace",
						"payload": map[string]any{
							"type":       "message.part.delta",
							"properties": map[string]any{"sessionID": "ses_delta", "delta": delta},
						},
					}
					_, _ = io.WriteString(w, "data: "+mustJSON(t, payload)+"\n\n")
					flusher.Flush()
				}
			}
		case "/api/session/ses_delta":
			_, _ = io.WriteString(w, `{"data":{"id":"ses_delta","title":"Delta test","location":{"directory":"/workspace"}}}`)
		case "/api/session/ses_delta/message":
			answerMu.RLock()
			current := answer
			answerMu.RUnlock()
			body, _ := json.Marshal(map[string]any{"data": []any{
				map[string]any{"id": "msg_user", "type": "user", "text": "hello"},
				map[string]any{"id": "msg_assistant", "type": "assistant", "content": []any{map[string]any{"type": "text", "text": current}}},
			}, "cursor": map[string]any{"next": nil}})
			_, _ = w.Write(body)
		case "/api/session/active":
			_, _ = io.WriteString(w, `{"data":{"ses_delta":{"status":{"type":"busy"}}}}`)
		case "/api/session/ses_delta/permission", "/api/session/ses_delta/form":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "/api/experimental/session/ses_delta/context/usage":
			http.NotFound(w, r) // Optional upstream endpoint; stream rendering falls back to message usage.
		default:
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	useOpenCodeTestServer(t, upstream.URL)
	gateway := httptest.NewServer(&Proxy{})
	defer gateway.Close()

	selectResp, err := http.Post(gateway.URL+"/gateway/engine", "application/json", strings.NewReader(`{"engine":"opencode"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer selectResp.Body.Close()
	if selectResp.StatusCode != http.StatusOK || len(selectResp.Cookies()) == 0 {
		t.Fatalf("select engine status=%d", selectResp.StatusCode)
	}
	wsURL := "ws" + strings.TrimPrefix(gateway.URL, "http") + "/gateway/cascade/stream?cascadeId=ses_delta"
	conn, response, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Cookie": []string{selectResp.Cookies()[0].String()}})
	if err != nil {
		if response != nil {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("dial stream: %v status=%d body=%s", err, response.StatusCode, body)
		}
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var initFrame map[string]any
	if err := conn.ReadJSON(&initFrame); err != nil {
		t.Fatal(err)
	}

	for _, partial := range []string{"Hello", "Hello world"} {
		answerMu.Lock()
		answer = partial
		answerMu.Unlock()
		updates <- partial
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var frame map[string]any
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read update for %q: %v", partial, err)
		}
		messages, _ := frame["messages"].([]any)
		if frame["type"] != "update" || len(messages) != 2 {
			t.Fatalf("unexpected update frame for %q: %#v", partial, frame)
		}
		assistant, _ := messages[1].(map[string]any)
		if assistant["text"] != partial {
			t.Fatalf("stream update text=%v, want %q", assistant["text"], partial)
		}
	}
}

func TestOpenCodeConversationListFollowsCursorsAndDeduplicatesSessions(t *testing.T) {
	var pageRequests []string
	var requestMu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/info":
			_, _ = io.WriteString(w, `{"version":"test"}`)
		case "/api/session":
			if r.URL.Query().Get("limit") != "2" || r.URL.Query().Get("order") != "desc" {
				t.Errorf("session page query=%s", r.URL.RawQuery)
			}
			cursor := r.URL.Query().Get("cursor")
			requestMu.Lock()
			pageRequests = append(pageRequests, cursor)
			requestMu.Unlock()
			if cursor == "" {
				_, _ = io.WriteString(w, `{"data":[{"id":"ses_1","title":"Newest","time":{"created":1760000000000,"updated":1760000001000}},{"id":"ses_2","title":"Middle","time":{"created":1760000000000,"updated":1760000002000}}],"cursor":{"next":"cursor-2"}}`)
			} else if cursor == "cursor-2" {
				_, _ = io.WriteString(w, `{"data":[{"id":"ses_2","title":"Middle duplicate","time":{"created":1760000000000,"updated":1760000002000}},{"id":"ses_3","title":"Oldest","time":{"created":1760000000000,"updated":1760000003000}}],"cursor":{"next":null}}`)
			} else {
				t.Errorf("unexpected session cursor %q", cursor)
				http.Error(w, "unexpected cursor", http.StatusBadRequest)
			}
		case "/api/session/active":
			_, _ = io.WriteString(w, `{"data":{}}`)
		case "/api/project":
			_, _ = io.WriteString(w, `[]`)
		case "/api/session/ses_1/message", "/api/session/ses_2/message", "/api/session/ses_3/message":
			_, _ = io.WriteString(w, `{"data":[]}`)
		default:
			t.Errorf("unexpected OpenCode request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	useOpenCodeTestServer(t, upstream.URL)
	gateway := httptest.NewServer(&Proxy{})
	defer gateway.Close()

	selectResp, err := http.Post(gateway.URL+"/gateway/engine", "application/json", strings.NewReader(`{"engine":"opencode"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer selectResp.Body.Close()
	if selectResp.StatusCode != http.StatusOK || len(selectResp.Cookies()) == 0 {
		t.Fatalf("select engine status=%d", selectResp.StatusCode)
	}
	request, err := http.NewRequest(http.MethodPost, gateway.URL+"/api/exa.language_server_pb.LanguageServerService/GetAllCascadeTrajectories?limit=2", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(selectResp.Cookies()[0])
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("conversation list status=%d body=%s", response.StatusCode, body)
	}
	var result struct {
		Summaries map[string]map[string]any `json:"trajectorySummaries"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Summaries) != 3 || result.Summaries["ses_1"]["summary"] != "Newest" || result.Summaries["ses_2"]["summary"] != "Middle" || result.Summaries["ses_3"]["summary"] != "Oldest" {
		t.Fatalf("cursor pages were not combined and deduplicated: %#v", result.Summaries)
	}
	requestMu.Lock()
	gotRequests := append([]string(nil), pageRequests...)
	requestMu.Unlock()
	if len(gotRequests) != 2 || gotRequests[0] != "" || gotRequests[1] != "cursor-2" {
		t.Fatalf("session cursor requests=%#v", gotRequests)
	}
}

func TestOpenCodeDeleteConversationCallsNativeDeleteEndpoint(t *testing.T) {
	deleted := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			_, _ = io.WriteString(w, `{"version":"test"}`)
		case "/api/session/ses_delete":
			if r.Method != http.MethodDelete {
				t.Errorf("session deletion method=%s, want DELETE", r.Method)
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			deleted <- r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected OpenCode request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	useOpenCodeTestServer(t, upstream.URL)
	gateway := httptest.NewServer(&Proxy{})
	defer gateway.Close()

	selectResp, err := http.Post(gateway.URL+"/gateway/engine", "application/json", strings.NewReader(`{"engine":"opencode"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer selectResp.Body.Close()
	if selectResp.StatusCode != http.StatusOK || len(selectResp.Cookies()) == 0 {
		t.Fatalf("select engine status=%d", selectResp.StatusCode)
	}
	request, err := http.NewRequest(http.MethodPost, gateway.URL+"/api/exa.language_server_pb.LanguageServerService/DeleteCascadeTrajectory", strings.NewReader(`{"cascadeId":"ses_delete"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(selectResp.Cookies()[0])
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("delete gateway status=%d body=%s", response.StatusCode, body)
	}
	select {
	case got := <-deleted:
		if got != "/api/session/ses_delete" {
			t.Fatalf("deleted upstream path=%q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("gateway did not call the OpenCode session delete endpoint")
	}
}

func TestOpenCodeLeavesLocalAIAssistAndHookRoutesToSharedGateway(t *testing.T) {
	p := &Proxy{}
	paths := []string{
		"/gateway/hooks",
		"/gateway/hooks/toggle",
		"/gateway/ai-assist/prefs",
		"/gateway/ai-assist/models",
		"/gateway/ai-assist/translate",
		"/gateway/ai-assist/logs",
		"/gateway/desktop/update",
		"/gateway/desktop/changelog",
		"/gateway/desktop/update/apply",
		"/gateway/self/update",
		"/gateway/self/update/apply",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: "mgy_engine", Value: "opencode"})
			if p.tryHandleOpenCodeBackend(httptest.NewRecorder(), req) {
				t.Fatalf("OpenCode interceptor claimed local MCG route %q", path)
			}
		})
	}
}

func TestOpenCodeNativeSlashCommandsAndCompaction(t *testing.T) {
	var compactPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/session/ses_1":
			_, _ = io.WriteString(w, `{"data":{"location":{"directory":"C:\\work\\demo"}}}`)
		case "/api/command":
			if r.URL.Query().Get("location[directory]") != `C:\work\demo` {
				t.Errorf("command location=%q", r.URL.Query().Get("location[directory]"))
			}
			_, _ = io.WriteString(w, `{"data":[{"name":"review","description":"Review changes"}]}`)
		case "/api/skill":
			if r.URL.Query().Get("location[directory]") != `C:\work\demo` {
				t.Errorf("skill location=%q", r.URL.Query().Get("location[directory]"))
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"review-skill","name":"code-review","description":"Review skill","path":"C:\\skills\\review\\SKILL.md"}]}`)
		case "/api/session/ses_1/compact":
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&compactPayload) != nil {
				t.Errorf("compact request method=%s", r.Method)
			}
			_, _ = io.WriteString(w, `{"data":{"id":"cmp_1","type":"compaction"}}`)
		default:
			t.Errorf("unexpected OpenCode request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{}

	commandsRec := httptest.NewRecorder()
	commandsReq := httptest.NewRequest(http.MethodPost, "/gateway/slash-commands", strings.NewReader(`{"cascadeId":"ses_1"}`))
	p.handleOpenCodeSlashCommands(commandsRec, commandsReq, client)
	if commandsRec.Code != http.StatusOK {
		t.Fatalf("slash commands status=%d body=%s", commandsRec.Code, commandsRec.Body.String())
	}
	var response struct {
		Commands []SlashCommandOption `json:"commands"`
	}
	if err := json.Unmarshal(commandsRec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Commands) != 3 || response.Commands[0].Name != "compact" || response.Commands[1].Name != "review" || response.Commands[2].Kind != "skill" {
		t.Fatalf("slash commands=%#v", response.Commands)
	}

	compactRec := httptest.NewRecorder()
	compactReq := httptest.NewRequest(http.MethodPost, "/api/exa.language_server_pb.LanguageServerService/SendUserCascadeMessage", strings.NewReader(`{"cascadeId":"ses_1","items":[{"item":{"slashCommand":{"info":{"name":"compact"}}}}]}`))
	p.handleOpenCodeSendMessage(compactRec, compactReq, client)
	if compactRec.Code != http.StatusOK || compactPayload["delivery"] != "steer" || compactPayload["id"] != nil {
		t.Fatalf("compact response=%d body=%s payload=%#v", compactRec.Code, compactRec.Body.String(), compactPayload)
	}
}

func TestOpenCodeSlashCommandExecutesNativeCommandAndSkill(t *testing.T) {
	var commandPayload map[string]any
	var skillPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/session/ses_1":
			_, _ = io.WriteString(w, `{"data":{"location":{"directory":"C:\\work\\demo"}}}`)
		case "/api/command":
			_, _ = io.WriteString(w, `{"data":[{"name":"review"}]}`)
		case "/api/skill":
			_, _ = io.WriteString(w, `{"data":[{"id":"review-skill","name":"code-review","path":"C:\\skills\\review\\SKILL.md","content":""}]}`)
		case "/api/session/ses_1/command":
			if err := json.NewDecoder(r.Body).Decode(&commandPayload); err != nil {
				t.Errorf("decode command payload: %v", err)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/experimental/session/ses_1/skill":
			if err := json.NewDecoder(r.Body).Decode(&skillPayload); err != nil {
				t.Errorf("decode skill payload: %v", err)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected OpenCode request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{}

	commandRec := httptest.NewRecorder()
	commandReq := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"cascadeId":"ses_1","items":[{"item":{"slashCommand":{"info":{"name":"review"}}}},{"text":" please inspect"}]}`))
	p.handleOpenCodeSendMessage(commandRec, commandReq, client)
	if commandRec.Code != http.StatusOK || commandPayload["name"] != "review" || commandPayload["text"] != "please inspect" {
		t.Fatalf("command response=%d body=%s payload=%#v", commandRec.Code, commandRec.Body.String(), commandPayload)
	}

	skillRec := httptest.NewRecorder()
	skillReq := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"cascadeId":"ses_1","items":[{"item":{"slashCommand":{"info":{"name":"code-review"}}}}]}`))
	p.handleOpenCodeSendMessage(skillRec, skillReq, client)
	if skillRec.Code != http.StatusOK || skillPayload["id"] != "review-skill" {
		t.Fatalf("skill response=%d body=%s payload=%#v", skillRec.Code, skillRec.Body.String(), skillPayload)
	}

	unknownRec := httptest.NewRecorder()
	unknownReq := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(`{"cascadeId":"ses_1","items":[{"item":{"slashCommand":{"info":{"name":"missing-command"}}}}]}`))
	p.handleOpenCodeSendMessage(unknownRec, unknownReq, client)
	if unknownRec.Code != http.StatusBadRequest || !strings.Contains(unknownRec.Body.String(), "no longer available") {
		t.Fatalf("unknown command must not fall through as prompt text: %d %s", unknownRec.Code, unknownRec.Body.String())
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
