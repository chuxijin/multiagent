// Package opencode contains the isolated HTTP client for an OpenCode server.
// It intentionally does not adapt OpenCode data to gateway UI models.
package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultServerURL = "http://127.0.0.1:4096"
	ServerURLEnv     = "OPENCODE_SERVER_URL"
	UsernameEnv      = "OPENCODE_SERVER_USERNAME"
	PasswordEnv      = "OPENCODE_SERVER_PASSWORD"
	ServerModeEnv    = "OPENCODE_SERVER_MODE"
	ServiceFileEnv   = "OPENCODE_SERVER_SERVICE_FILE"
)

// Client talks to the OpenCode server API used by the shared gateway adapter.
type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
}

// NewClient constructs a client for baseURL. An empty URL uses the standard
// local OpenCode server address. Credentials are optional and sent as HTTP
// Basic authentication when configured.
func NewClient(baseURL, username, password string) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultServerURL
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid OpenCode server URL %q", baseURL)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("OpenCode server URL must not contain credentials, query, or fragment")
	}
	return &Client{
		baseURL:  baseURL,
		username: username,
		password: password,
		http:     &http.Client{Timeout: 8 * time.Second},
	}, nil
}

// NewClientFromEnv reads optional connection settings without exposing
// credentials in returned values or error messages.
func NewClientFromEnv() (*Client, error) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(ServerModeEnv)), "desktop") {
		serviceFile := strings.TrimSpace(os.Getenv(ServiceFileEnv))
		if serviceFile == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("resolve OpenCode desktop service directory: %w", err)
			}
			serviceFile = filepath.Join(home, ".local", "state", "opencode", "service.json")
		}
		return newClientFromServiceFile(serviceFile)
	}
	return NewClient(os.Getenv(ServerURLEnv), os.Getenv(UsernameEnv), os.Getenv(PasswordEnv))
}

type desktopServiceRegistration struct {
	URL      string `json:"url"`
	Password string `json:"password"`
}

func newClientFromServiceFile(serviceFile string) (*Client, error) {
	info, err := os.Lstat(serviceFile)
	if err != nil {
		return nil, fmt.Errorf("OpenCode desktop service is not registered")
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64<<10 {
		return nil, fmt.Errorf("OpenCode desktop service registration is invalid")
	}
	data, err := os.ReadFile(serviceFile)
	if err != nil {
		return nil, fmt.Errorf("read OpenCode desktop service registration: %w", err)
	}
	var registration desktopServiceRegistration
	if err := json.Unmarshal(data, &registration); err != nil || strings.TrimSpace(registration.Password) == "" {
		return nil, fmt.Errorf("OpenCode desktop service registration is invalid")
	}
	endpoint, err := url.Parse(strings.TrimSpace(registration.URL))
	if err != nil || endpoint.Hostname() == "" {
		return nil, fmt.Errorf("OpenCode desktop service URL is invalid")
	}
	if ip := net.ParseIP(endpoint.Hostname()); ip != nil && ip.IsUnspecified() {
		host := "127.0.0.1"
		if ip.To4() == nil {
			host = "::1"
		}
		endpoint.Host = net.JoinHostPort(host, endpoint.Port())
	}
	return NewClient(endpoint.String(), "opencode", registration.Password)
}

// ServerInfo reads OpenCode's stable server identity/readiness endpoint.
func (c *Client) ServerInfo(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/info")
}

// Agents returns the server's registered agents.
func (c *Client) Agents(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/agent")
}

// Projects returns projects visible to the server.
func (c *Client) Projects(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/project")
}

// Sessions returns sessions visible to the server, newest first.
func (c *Client) Sessions(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/session?order=desc")
}

// SessionsPage returns one page of sessions using the server's opaque cursor.
func (c *Client) SessionsPage(ctx context.Context, limit int, cursor string) (json.RawMessage, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := url.Values{"order": {"desc"}, "limit": {fmt.Sprint(limit)}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	return c.get(ctx, "/api/session?"+query.Encode())
}

// CreateSession creates a session in OpenCode, optionally with a location and
// initial model. The response uses OpenCode's native {data: Session.Info} shape.
func (c *Client) CreateSession(ctx context.Context, payload any) (json.RawMessage, error) {
	return c.post(ctx, "/api/session", payload)
}

// ActiveSessions returns sessions currently executing on the server.
func (c *Client) ActiveSessions(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/session/active")
}

// Messages returns the oldest page first for one OpenCode session. Callers can
// map this response into the shared gateway contract.
func (c *Client) Messages(ctx context.Context, sessionID string, limit int) (json.RawMessage, error) {
	return c.MessagesPage(ctx, sessionID, limit, "")
}

// LatestMessages returns the newest messages first. It is used for lightweight
// status summaries without walking a session's full cursor history.
func (c *Client) LatestMessages(ctx context.Context, sessionID string, limit int) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query := url.Values{"limit": {fmt.Sprint(limit)}, "order": {"desc"}}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/message?"+query.Encode())
}

// MessagesPage returns one chronological message page. OpenCode embeds the
// ordering direction in its opaque cursor, so order must only be sent initially.
func (c *Client) MessagesPage(ctx context.Context, sessionID string, limit int, cursor string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query := url.Values{"limit": {fmt.Sprint(limit)}}
	if cursor == "" {
		query.Set("order", "asc")
	} else {
		query.Set("cursor", cursor)
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/message?"+query.Encode())
}

// Session returns one session's metadata.
func (c *Client) Session(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID))
}

// SessionPermissions returns permission requests currently waiting in a session.
func (c *Client) SessionPermissions(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/permission")
}

// SessionForms returns forms currently waiting for an answer in a session.
func (c *Client) SessionForms(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/form")
}

// ReplyPermission answers one native OpenCode permission request.
func (c *Client) ReplyPermission(ctx context.Context, sessionID, requestID, decision string) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(requestID) == "" {
		return fmt.Errorf("OpenCode session and permission request IDs are required")
	}
	if decision != "once" && decision != "always" && decision != "reject" {
		return fmt.Errorf("unsupported OpenCode permission decision %q", decision)
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/permission/" + url.PathEscape(requestID) + "/reply"
	return c.requestNoContent(ctx, http.MethodPost, path, map[string]string{"decision": decision})
}

// SessionForm returns the full native form definition, including field metadata.
func (c *Client) SessionForm(ctx context.Context, sessionID, formID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(formID) == "" {
		return nil, fmt.Errorf("OpenCode session and form IDs are required")
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/form/"+url.PathEscape(formID))
}

// ReplyForm submits values keyed by native form field key.
func (c *Client) ReplyForm(ctx context.Context, sessionID, formID string, answers map[string]any) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(formID) == "" {
		return fmt.Errorf("OpenCode session and form IDs are required")
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/form/" + url.PathEscape(formID) + "/reply"
	return c.requestNoContent(ctx, http.MethodPost, path, map[string]any{"answer": answers})
}

// CancelForm dismisses a pending OpenCode form without an answer.
func (c *Client) CancelForm(ctx context.Context, sessionID, formID, message string) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(formID) == "" {
		return fmt.Errorf("OpenCode session and form IDs are required")
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/form/" + url.PathEscape(formID)
	if message != "" {
		query := url.Values{}
		query.Set("message", message)
		path += "?" + query.Encode()
	}
	return c.requestNoContent(ctx, http.MethodDelete, path, nil)
}

// DeleteSession permanently removes a session and its child sessions.
func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("OpenCode session ID is required")
	}
	return c.requestNoContent(ctx, http.MethodDelete, "/api/session/"+url.PathEscape(sessionID), nil)
}

// SessionDiff returns the current workspace diff for an OpenCode session.
func (c *Client) SessionDiff(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.get(ctx, "/api/session/"+url.PathEscape(sessionID)+"/diff")
}

// SessionContextUsage returns OpenCode's provider-delta context occupancy for
// the session's active context epoch. The endpoint is experimental upstream.
func (c *Client) SessionContextUsage(ctx context.Context, sessionID string, topItems int) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	if topItems < 1 || topItems > 50 {
		topItems = 3
	}
	path := "/api/experimental/session/" + url.PathEscape(sessionID) + "/context/usage?topItems=" + fmt.Sprint(topItems)
	return c.get(ctx, path)
}

// Prompt queues a text prompt in an existing session. The server returns when
// the message is accepted, not when the assistant turn completes.
func (c *Client) Prompt(ctx context.Context, sessionID string, payload any) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.post(ctx, "/api/session/"+url.PathEscape(sessionID)+"/prompt", payload)
}

// EventStream opens OpenCode's server-sent event stream. The caller owns the
// returned body and must close it to stop the stream.
func (c *Client) EventStream(ctx context.Context) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/event", nil)
	if err != nil {
		return nil, fmt.Errorf("create OpenCode event request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	httpClient := &http.Client{Transport: c.http.Transport}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode event stream request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("OpenCode event stream returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// Models returns models available to the server.
func (c *Client) Models(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/model")
}

// MCPServers lists configured MCP servers and their connection states.
func (c *Client) MCPServers(ctx context.Context, directory string) (json.RawMessage, error) {
	return c.get(ctx, locationQuery("/api/mcp", directory))
}

// Skills lists skills registered for OpenCode's default server location.
func (c *Client) Skills(ctx context.Context, directory string) (json.RawMessage, error) {
	return c.get(ctx, locationQuery("/api/skill", directory))
}

// Commands lists commands registered for OpenCode's default server location.
func (c *Client) Commands(ctx context.Context, directory string) (json.RawMessage, error) {
	return c.get(ctx, locationQuery("/api/command", directory))
}

// RunCommand executes a named OpenCode command in a session.
func (c *Client) RunCommand(ctx context.Context, sessionID string, payload any) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("OpenCode session ID is required")
	}
	_, err := c.postNoContent(ctx, "/api/session/"+url.PathEscape(sessionID)+"/command", payload)
	return err
}

// ActivateSkill activates a skill in a session when there is no accompanying
// prompt text. Skills with arguments are sent through Prompt with an attachment.
func (c *Client) ActivateSkill(ctx context.Context, sessionID string, payload any) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("OpenCode session ID is required")
	}
	_, err := c.postNoContent(ctx, "/api/experimental/session/"+url.PathEscape(sessionID)+"/skill", payload)
	return err
}

// CompactSession queues native OpenCode context compaction for a session.
func (c *Client) CompactSession(ctx context.Context, sessionID string, payload any) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	return c.post(ctx, "/api/session/"+url.PathEscape(sessionID)+"/compact", payload)
}

// Plugins lists plugins loaded by the OpenCode server.
func (c *Client) Plugins(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/plugin")
}

// Schedules lists the server's native scheduled prompts.
func (c *Client) Schedules(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/experimental/schedule")
}

// ScheduleAction invokes one of OpenCode's native schedule controls.
func (c *Client) ScheduleAction(ctx context.Context, id, action string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("OpenCode schedule ID is required")
	}
	path := "/api/experimental/schedule/" + url.PathEscape(id)
	if action == "delete" {
		return c.requestNoContent(ctx, http.MethodDelete, path, nil)
	}
	if action != "pause" && action != "resume" {
		return fmt.Errorf("unsupported OpenCode schedule action %q", action)
	}
	return c.requestNoContent(ctx, http.MethodPost, path+"/"+url.PathEscape(action), map[string]any{})
}

// CreateSchedule creates a native OpenCode scheduled prompt.
func (c *Client) CreateSchedule(ctx context.Context, payload any) (json.RawMessage, error) {
	return c.post(ctx, "/api/experimental/schedule", payload)
}

// Jobs lists native background jobs.
func (c *Client) Jobs(ctx context.Context) (json.RawMessage, error) {
	return c.get(ctx, "/api/experimental/job")
}

// SetMCPConnection changes a configured MCP server's live connection state.
func (c *Client) SetMCPConnection(ctx context.Context, name string, connected bool) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("OpenCode MCP server name is required")
	}
	action := "disconnect"
	if connected {
		action = "connect"
	}
	path := "/api/experimental/mcp/" + url.PathEscape(name) + "/" + action
	return c.requestNoContent(ctx, http.MethodPost, path, nil)
}

func locationQuery(path, directory string) string {
	if strings.TrimSpace(directory) == "" {
		return path
	}
	query := url.Values{}
	query.Set("location[directory]", directory)
	return path + "?" + query.Encode()
}

// SwitchModel changes the model used by the next call in a session.
func (c *Client) SwitchModel(ctx context.Context, sessionID, providerID, modelID, variant string) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return fmt.Errorf("OpenCode session, provider, and model IDs are required")
	}
	model := map[string]string{"providerID": providerID, "id": modelID}
	if strings.TrimSpace(variant) != "" {
		model["variant"] = variant
	}
	_, err := c.postNoContent(ctx, "/api/session/"+url.PathEscape(sessionID)+"/model", map[string]any{"model": model})
	return err
}

// InterruptSession stops the session's active agent run.
func (c *Client) InterruptSession(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("OpenCode session ID is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/session/"+url.PathEscape(sessionID)+"/interrupt", nil)
	if err != nil {
		return nil, fmt.Errorf("create OpenCode interrupt request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode interrupt request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("OpenCode returned HTTP %d while interrupting session", resp.StatusCode)
	}
	var body json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode OpenCode interrupt response: %w", err)
	}
	return body, nil
}

func (c *Client) get(ctx context.Context, path string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("create OpenCode request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("OpenCode returned HTTP %d for %s", resp.StatusCode, path)
	}
	var body json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 8<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode OpenCode response for %s: %w", path, err)
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("OpenCode returned invalid JSON for %s", path)
	}
	return body, nil
}

func (c *Client) post(ctx context.Context, path string, payload any) (json.RawMessage, error) {
	return c.postRequest(ctx, path, payload, true)
}

func (c *Client) postNoContent(ctx context.Context, path string, payload any) (json.RawMessage, error) {
	return c.postRequest(ctx, path, payload, false)
}

func (c *Client) postRequest(ctx context.Context, path string, payload any, expectJSON bool) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("create OpenCode request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("OpenCode returned HTTP %d for %s", resp.StatusCode, path)
	}
	if !expectJSON || resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	var response json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 8<<20)).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode OpenCode response for %s: %w", path, err)
	}
	if !json.Valid(response) {
		return nil, fmt.Errorf("OpenCode returned invalid JSON for %s", path)
	}
	return response, nil
}

func (c *Client) requestNoContent(ctx context.Context, method, path string, payload any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode OpenCode request: %w", err)
		}
		body = strings.NewReader(string(encoded))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("create OpenCode request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("OpenCode request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("OpenCode returned HTTP %d for %s", resp.StatusCode, path)
	}
	return nil
}
