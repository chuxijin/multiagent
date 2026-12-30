package codex

import (
	"encoding/json"
	"time"
)

// RPCEnvelope is a generic JSON-RPC 2.0 frame for Codex app-server.
type RPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ThreadStatus describes the current runtime state of a Codex thread.
type ThreadStatus struct {
	Type        string   `json:"type"` // "idle", "active", "notLoaded", "systemError"
	ActiveFlags []string `json:"activeFlags,omitempty"`
}

// ThreadSummary is an entry returned by thread/list or thread/read.
type ThreadSummary struct {
	ID              string       `json:"id"`
	Source          string       `json:"mgySource,omitempty"`
	Preview         string       `json:"preview"`
	Name            string       `json:"name"`
	ProjectID       string       `json:"projectId,omitempty"`
	Cwd             string       `json:"cwd"`
	Path            string       `json:"path,omitempty"`
	ModelProvider   string       `json:"modelProvider"`
	Model           string       `json:"model,omitempty"`
	ReasoningEffort string       `json:"reasoningEffort,omitempty"`
	CreatedAt       int64        `json:"createdAt"`
	UpdatedAt       int64        `json:"updatedAt"`
	Status          ThreadStatus `json:"status"`
	Turns           []Turn       `json:"turns,omitempty"`
	Environments    []ThreadEnv  `json:"environments,omitempty"`
}

// TokenUsageBreakdown mirrors Codex app-server TokenUsageBreakdown / rollout token_count.
type TokenUsageBreakdown struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
}

// ThreadTokenUsageSnapshot stores the latest token usage & context window for a Codex thread.
type ThreadTokenUsageSnapshot struct {
	Total              TokenUsageBreakdown `json:"total"`
	Last               TokenUsageBreakdown `json:"last"`
	ModelContextWindow int64               `json:"modelContextWindow"`
	UpdatedAt          time.Time           `json:"updatedAt"`
}

type ThreadEnv struct {
	EnvironmentID string `json:"environmentId"`
	Cwd           string `json:"cwd"`
}

// EffectiveCwd returns the best-effort workspace path for a thread.
func (t ThreadSummary) EffectiveCwd() string {
	if t.Cwd != "" {
		return t.Cwd
	}
	for _, env := range t.Environments {
		if env.Cwd != "" {
			return env.Cwd
		}
	}
	return ""
}

// EffectiveTitle returns a human-readable title for a thread.
func (t ThreadSummary) EffectiveTitle() string {
	if t.Name != "" {
		return t.Name
	}
	if t.Preview != "" {
		return t.Preview
	}
	if len(t.ID) > 8 {
		return "Codex " + t.ID[:8]
	}
	return "Codex"
}

// Turn represents one user-agent exchange inside a Codex thread.
type Turn struct {
	ID          string          `json:"id"`
	Status      string          `json:"status"` // "inProgress", "completed", "interrupted", "failed"
	Error       *TurnError      `json:"error,omitempty"`
	Items       []ThreadItem    `json:"items,omitempty"`
	StartedAt   int64           `json:"startedAt,omitempty"`
	CompletedAt int64           `json:"completedAt,omitempty"`
	DurationMs  int64           `json:"durationMs,omitempty"`
	Raw         json.RawMessage `json:"-"`
}

type TurnError struct {
	Message           string `json:"message"`
	AdditionalDetails string `json:"additionalDetails,omitempty"`
}

// ThreadItem is a polymorphic item inside a Turn (userMessage, agentMessage, reasoning, commandExecution, fileChange, mcpToolCall, webSearch, imageView, contextCompaction, etc.).
type ThreadItem struct {
	ID            string            `json:"id"`
	Type          string            `json:"type"`
	Text          string            `json:"text,omitempty"`
	Phase         string            `json:"phase,omitempty"`
	Content       json.RawMessage   `json:"content,omitempty"` // []UserInputItem for userMessage, []string for reasoning
	Summary       []string          `json:"summary,omitempty"`
	ReasoningText []string          `json:"reasoningContent,omitempty"`
	Command       string            `json:"command,omitempty"`
	Cwd           string            `json:"cwd,omitempty"`
	Status        string            `json:"status,omitempty"`
	AggregatedOut string            `json:"aggregatedOutput,omitempty"`
	ExitCode      *int              `json:"exitCode,omitempty"`
	Changes       []FileChangeEntry `json:"changes,omitempty"`
	Server        string            `json:"server,omitempty"`
	Tool          string            `json:"tool,omitempty"`
	Arguments     json.RawMessage   `json:"arguments,omitempty"`
	Result        json.RawMessage   `json:"result,omitempty"`
	ToolError     json.RawMessage   `json:"error,omitempty"`
	DurationMs    int64             `json:"durationMs,omitempty"`
	Query         string            `json:"query,omitempty"`
	Path          string            `json:"path,omitempty"`
	StartedAtMs   int64             `json:"startedAtMs,omitempty"`
	CompletedAtMs int64             `json:"completedAtMs,omitempty"`
}

// ParseUserContent decodes Content as []UserInputItem for userMessage items.
func (it ThreadItem) ParseUserContent() []UserInputItem {
	if len(it.Content) == 0 {
		return nil
	}
	var out []UserInputItem
	_ = json.Unmarshal(it.Content, &out)
	return out
}

// ParseReasoningContent decodes Content as []string for reasoning items.
func (it ThreadItem) ParseReasoningContent() []string {
	if len(it.Content) == 0 {
		return nil
	}
	var out []string
	_ = json.Unmarshal(it.Content, &out)
	return out
}

type UserInputItem struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
	Path string `json:"path,omitempty"`
}

type FileChangeEntry struct {
	Path string `json:"path"`
	Kind any    `json:"kind,omitempty"`
	Diff string `json:"diff,omitempty"`
}

// PendingApproval tracks an incoming JSON-RPC ServerRequest waiting for user decision.
type PendingApproval struct {
	Changes    []FileChangeEntry `json:"-"`
	RequestID  string            `json:"requestId"`
	RawID      json.RawMessage   `json:"-"`
	Method     string            `json:"method"`
	ThreadID   string            `json:"threadId"`
	TurnID     string            `json:"turnId,omitempty"`
	ItemID     string            `json:"itemId,omitempty"`
	Command    string            `json:"command,omitempty"`
	Cwd        string            `json:"cwd,omitempty"`
	Reason     string            `json:"reason,omitempty"`
	RawParams  json.RawMessage   `json:"rawParams,omitempty"`
	ReceivedAt time.Time         `json:"receivedAt"`
}

// ReasoningEffortOption describes one supported reasoning effort tier on a Codex model.
type ReasoningEffortOption struct {
	ReasoningEffort string `json:"reasoningEffort"`
	Description     string `json:"description,omitempty"`
}

// ModelInfo describes an available model returned by model/list.
type ModelInfo struct {
	ID                        string                  `json:"id"`
	Model                     string                  `json:"model"`
	DisplayName               string                  `json:"displayName"`
	Description               string                  `json:"description"`
	Hidden                    bool                    `json:"hidden"`
	IsDefault                 bool                    `json:"isDefault"`
	DefaultReasoningEffort    string                  `json:"defaultReasoningEffort,omitempty"`
	SupportedReasoningEfforts []ReasoningEffortOption `json:"supportedReasoningEfforts,omitempty"`
	InputModalities           []string                `json:"inputModalities,omitempty"`
}

// NotificationEvent is broadcast to subscribers whenever Codex emits a ServerNotification or ServerRequest.
type NotificationEvent struct {
	Method   string          `json:"method"`
	ThreadID string          `json:"threadId,omitempty"`
	Source   string          `json:"source,omitempty"`
	Params   json.RawMessage `json:"params,omitempty"`
}
