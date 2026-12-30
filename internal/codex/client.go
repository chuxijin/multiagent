package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Client maintains a persistent JSON-RPC 2.0 WebSocket connection to Codex app-server.
type Client struct {
	mu             sync.RWMutex
	conn           *websocket.Conn
	writeMu        sync.Mutex
	endpoint       *EndpointInfo
	cliProcess     *exec.Cmd
	cliProcessDone chan struct{}
	connected      bool
	nextID         atomic.Int64
	pendingMu      sync.Mutex
	pending        map[string]chan RPCEnvelope
	approvalsMu    sync.RWMutex
	approvals      map[string][]*PendingApproval
	patches        map[string][]FileChangeEntry
	subsMu         sync.RWMutex
	subs           map[chan NotificationEvent]struct{}
	deltasMu       sync.RWMutex
	live           map[string]*liveItem
	tokenUsageMu   sync.RWMutex
	tokenUsage     map[string]*ThreadTokenUsageSnapshot // threadID -> latest live token usage
	stopCh         chan struct{}
	stopOnce       sync.Once
	federated      bool
	pinnedEndpoint *EndpointInfo
	backendMu      sync.RWMutex
	backends       map[string]*Client
	backendOrder   []string
	threadRefs     map[string]threadRef
	rawThreadRefs  map[string]string
	projectRefs    map[string]projectRef
}

type threadRef struct {
	backend *Client
	rawID   string
	source  string
}

type projectRef struct {
	backend *Client
	rawID   string
}

// NewClient creates a new Codex app-server JSON-RPC client.
func NewClient() *Client {
	return &Client{
		pending:    make(map[string]chan RPCEnvelope),
		approvals:  make(map[string][]*PendingApproval),
		patches:    make(map[string][]FileChangeEntry),
		subs:       make(map[chan NotificationEvent]struct{}),
		live:       make(map[string]*liveItem),
		tokenUsage: make(map[string]*ThreadTokenUsageSnapshot),
		stopCh:     make(chan struct{}),
	}
}

// NewFederatedClient discovers and aggregates every active Codex app-server.
func NewFederatedClient() *Client {
	c := NewClient()
	c.federated = true
	c.backends = make(map[string]*Client)
	c.threadRefs = make(map[string]threadRef)
	c.rawThreadRefs = make(map[string]string)
	c.projectRefs = make(map[string]projectRef)
	return c
}

func newPinnedClient(endpoint *EndpointInfo) *Client {
	c := NewClient()
	c.federated = false
	c.pinnedEndpoint = endpoint
	return c
}

// Start begins background discovery and connection maintenance.
func (c *Client) Start() {
	if c.federated {
		go c.maintainFederatedLoop()
		return
	}
	go c.maintainLoop()
}

// Stop closes the active WebSocket connection.
func (c *Client) Stop() {
	c.stopOnce.Do(func() {
		close(c.stopCh)
		if c.federated {
			c.backendMu.Lock()
			children := make([]*Client, 0, len(c.backends))
			for _, child := range c.backends {
				children = append(children, child)
			}
			clear(c.backends)
			c.backendOrder = nil
			c.backendMu.Unlock()
			for _, child := range children {
				child.Stop()
			}
			return
		}
		c.mu.Lock()
		if c.conn != nil {
			_ = c.conn.Close()
			c.conn = nil
		}
		c.connected = false
		c.mu.Unlock()
		c.stopCLIAppServer()
	})
}

// ForceReconnect drops the active WebSocket connection so maintainLoop immediately re-discovers Codex app-server.
func (c *Client) ForceReconnect() {
	if c.federated {
		c.backendMu.RLock()
		children := make([]*Client, 0, len(c.backends))
		for _, child := range c.backends {
			children = append(children, child)
		}
		c.backendMu.RUnlock()
		for _, child := range children {
			child.ForceReconnect()
		}
		return
	}
	c.mu.Lock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	c.connected = false
	c.mu.Unlock()
}

// TokenUsageFor returns the latest live token usage snapshot received via thread/tokenUsage/updated, if any.
func (c *Client) TokenUsageFor(threadID string) *ThreadTokenUsageSnapshot {
	if c.federated {
		backend, rawID := c.resolveThread(threadID)
		if backend != nil {
			return backend.TokenUsageFor(rawID)
		}
		return nil
	}
	c.tokenUsageMu.RLock()
	defer c.tokenUsageMu.RUnlock()
	snap := c.tokenUsage[threadID]
	if snap == nil {
		return nil
	}
	cp := *snap
	return &cp
}

// Status returns current connection status and discovered endpoint.
func (c *Client) Status() (bool, *EndpointInfo) {
	if c.federated {
		for _, child := range c.orderedBackends() {
			if connected, endpoint := child.Status(); connected {
				return true, endpoint
			}
		}
		return false, nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.endpoint == nil {
		return c.connected, nil
	}
	cp := *c.endpoint
	return c.connected, &cp
}

// Subscribe registers a channel to receive live Codex server notifications.
func (c *Client) Subscribe() (chan NotificationEvent, func()) {
	ch := make(chan NotificationEvent, 64)
	c.subsMu.Lock()
	c.subs[ch] = struct{}{}
	c.subsMu.Unlock()
	return ch, func() {
		c.subsMu.Lock()
		delete(c.subs, ch)
		c.subsMu.Unlock()
	}
}

func (c *Client) broadcast(ev NotificationEvent) {
	c.subsMu.RLock()
	defer c.subsMu.RUnlock()
	for ch := range c.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (c *Client) orderedBackends() []*Client {
	c.backendMu.RLock()
	defer c.backendMu.RUnlock()
	out := make([]*Client, 0, len(c.backendOrder))
	for _, key := range c.backendOrder {
		if child := c.backends[key]; child != nil {
			out = append(out, child)
		}
	}
	return out
}

func backendKey(ep *EndpointInfo) string {
	if ep.SocketPath != "" {
		return "unix|" + strings.ToLower(ep.SocketPath)
	}
	return "ws|" + strings.ToLower(strings.TrimRight(ep.URL, "/"))
}

func (c *Client) maintainFederatedLoop() {
	refresh := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		endpoints, err := DiscoverEndpoints(ctx)
		if err != nil {
			return
		}
		order := make([]string, 0, len(endpoints))
		for _, ep := range endpoints {
			key := backendKey(ep)
			order = append(order, key)
			c.backendMu.Lock()
			child := c.backends[key]
			if child == nil {
				child = newPinnedClient(ep)
				c.backends[key] = child
				go c.forwardEvents(key, ep.Source, child)
				child.Start()
			}
			c.backendOrder = append([]string(nil), order...)
			c.backendMu.Unlock()
		}
		c.backendMu.Lock()
		c.backendOrder = order
		c.backendMu.Unlock()
	}
	refresh()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			refresh()
		}
	}
}

func (c *Client) forwardEvents(key, source string, child *Client) {
	ch, unsub := child.Subscribe()
	defer unsub()
	for {
		select {
		case <-c.stopCh:
			return
		case ev := <-ch:
			if ev.ThreadID != "" {
				rawID := ev.ThreadID
				ev.ThreadID = c.qualifyThread(key, child, rawID, source)
				var params map[string]any
				if json.Unmarshal(ev.Params, &params) == nil {
					for _, field := range []string{"threadId", "conversationId"} {
						if params[field] == rawID {
							params[field] = ev.ThreadID
						}
					}
					ev.Params, _ = json.Marshal(params)
				}
			}
			ev.Source = source
			c.broadcast(ev)
		}
	}
}

func (c *Client) qualifyThread(key string, backend *Client, rawID, source string) string {
	qualified := key + "::" + rawID
	c.backendMu.Lock()
	c.threadRefs[qualified] = threadRef{backend: backend, rawID: rawID, source: source}
	c.rawThreadRefs[key+"::"+rawID] = qualified
	c.backendMu.Unlock()
	return qualified
}

func (c *Client) resolveThread(id string) (*Client, string) {
	c.backendMu.RLock()
	if ref, ok := c.threadRefs[id]; ok {
		c.backendMu.RUnlock()
		return ref.backend, ref.rawID
	}
	children := make([]*Client, 0, len(c.backendOrder))
	for _, key := range c.backendOrder {
		if child := c.backends[key]; child != nil {
			children = append(children, child)
		}
	}
	c.backendMu.RUnlock()
	if strings.Contains(id, "::") {
		return nil, ""
	}
	for _, child := range children {
		return child, id
	}
	return nil, ""
}

func (c *Client) federatedCall(ctx context.Context, method string, params any, out any) error {
	children := c.orderedBackends()
	if len(children) == 0 {
		return errors.New("no Codex app-server is connected")
	}
	if method == "thread/list" || method == "thread/search" || method == "project/list" {
		return c.federatedListCall(ctx, method, params, out, children)
	}
	if raw, ok := params.(map[string]any); ok {
		if projectID, ok := raw["projectId"].(string); ok && projectID != "" {
			c.backendMu.RLock()
			ref, found := c.projectRefs[projectID]
			c.backendMu.RUnlock()
			if found {
				copyParams := make(map[string]any, len(raw))
				for k, v := range raw {
					copyParams[k] = v
				}
				copyParams["projectId"] = ref.rawID
				if err := ref.backend.Call(ctx, method, copyParams, out); err != nil {
					return err
				}
				if method == "thread/start" {
					c.qualifyStartedThread(out, ref.backend)
				}
				return nil
			}
		}
		for _, key := range []string{"threadId", "threadID", "conversationId"} {
			if id, ok := raw[key].(string); ok && id != "" {
				child, rawID := c.resolveThread(id)
				if child == nil {
					return fmt.Errorf("unknown Codex session %q", id)
				}
				copyParams := make(map[string]any, len(raw))
				for k, v := range raw {
					copyParams[k] = v
				}
				copyParams[key] = rawID
				return child.Call(ctx, method, copyParams, out)
			}
		}
	}
	var firstErr error
	for _, child := range children {
		if connected, _ := child.Status(); connected {
			if err := child.Call(ctx, method, params, out); err == nil {
				if method == "thread/start" {
					c.qualifyStartedThread(out, child)
				}
				return nil
			} else if firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return errors.New("no connected Codex app-server")
}

func (c *Client) qualifyStartedThread(out any, child *Client) {
	if out == nil {
		return
	}
	var result map[string]json.RawMessage
	raw, err := json.Marshal(out)
	if err != nil || json.Unmarshal(raw, &result) != nil {
		return
	}
	var thread map[string]json.RawMessage
	if json.Unmarshal(result["thread"], &thread) != nil {
		return
	}
	var id string
	_ = json.Unmarshal(thread["id"], &id)
	if id == "" {
		return
	}
	qualified, _ := json.Marshal(c.qualifyThread(backendKeyForChild(child), child, id, childSource(child)))
	thread["id"] = qualified
	source, _ := json.Marshal(childSource(child))
	thread["mgySource"] = source
	result["thread"], _ = json.Marshal(thread)
	encoded, _ := json.Marshal(result)
	_ = json.Unmarshal(encoded, out)
}

func (c *Client) federatedListCall(ctx context.Context, method string, params, out any, children []*Client) error {
	var merged []json.RawMessage
	var firstErr error
	for _, child := range children {
		if connected, _ := child.Status(); !connected {
			continue
		}
		pagedParams := map[string]any{}
		if raw, ok := params.(map[string]any); ok {
			for k, v := range raw {
				pagedParams[k] = v
			}
		}
		seenCursors := map[string]bool{}
		for {
			var result map[string]json.RawMessage
			if err := child.Call(ctx, method, pagedParams, &result); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				break
			}
			var rows []json.RawMessage
			if raw := result["data"]; len(raw) > 0 {
				_ = json.Unmarshal(raw, &rows)
			}
			for _, row := range rows {
				var item map[string]json.RawMessage
				if json.Unmarshal(row, &item) != nil {
					continue
				}
				if method == "thread/search" {
					var thread map[string]json.RawMessage
					if json.Unmarshal(item["thread"], &thread) == nil {
						var id string
						_ = json.Unmarshal(thread["id"], &id)
						if id != "" {
							encoded, _ := json.Marshal(c.qualifyThread(backendKeyForChild(child), child, id, childSource(child)))
							thread["id"] = encoded
							source, _ := json.Marshal(childSource(child))
							thread["mgySource"] = source
							item["thread"], _ = json.Marshal(thread)
						}
					}
				} else if method == "thread/list" {
					var thread map[string]json.RawMessage
					if json.Unmarshal(row, &thread) == nil {
						var id string
						_ = json.Unmarshal(thread["id"], &id)
						if id != "" {
							encoded, _ := json.Marshal(c.qualifyThread(backendKeyForChild(child), child, id, childSource(child)))
							thread["id"] = encoded
							source, _ := json.Marshal(childSource(child))
							thread["mgySource"] = source
							row, _ = json.Marshal(thread)
						}
					}
				} else {
					var id string
					_ = json.Unmarshal(item["id"], &id)
					if id != "" {
						qualified := backendKeyForChild(child) + "::" + id
						c.backendMu.Lock()
						c.projectRefs[qualified] = projectRef{backend: child, rawID: id}
						c.backendMu.Unlock()
						encoded, _ := json.Marshal(qualified)
						item["id"] = encoded
						row, _ = json.Marshal(item)
					}
				}
				merged = append(merged, row)
			}
			var next string
			_ = json.Unmarshal(result["nextCursor"], &next)
			if next == "" || seenCursors[next] {
				break
			}
			seenCursors[next] = true
			pagedParams["cursor"] = next
		}
	}
	if len(merged) == 0 && firstErr != nil {
		return firstErr
	}
	result, _ := json.Marshal(map[string]any{"data": merged})
	if out != nil {
		return json.Unmarshal(result, out)
	}
	return nil
}

func backendKeyForChild(child *Client) string {
	if _, ep := child.Status(); ep != nil {
		return backendKey(ep)
	}
	return "codex"
}
func childSource(child *Client) string {
	if _, ep := child.Status(); ep != nil {
		return ep.Source
	}
	return "codex"
}

// PendingApprovalFor returns the current pending approval request for a thread, if any.
func (c *Client) PendingApprovalFor(threadID string) *PendingApproval {
	if c.federated {
		backend, rawID := c.resolveThread(threadID)
		if backend == nil {
			return nil
		}
		approval := backend.PendingApprovalFor(rawID)
		if approval != nil {
			approval.ThreadID = threadID
		}
		return approval
	}
	c.approvalsMu.RLock()
	defer c.approvalsMu.RUnlock()
	queue := c.approvals[threadID]
	if len(queue) == 0 {
		return nil
	}
	cp := *queue[0]
	cp.Changes = c.patches[threadID+"/"+cp.ItemID]
	return &cp
}

// LiveBuffers returns any in-flight streaming text and thinking deltas for a thread.
type liveItem struct {
	turn, id       string
	text, thinking strings.Builder
}

func (c *Client) LiveBuffers(threadID string) (id, text, thinking string) {
	if c.federated {
		backend, rawID := c.resolveThread(threadID)
		if backend != nil {
			return backend.LiveBuffers(rawID)
		}
		return "", "", ""
	}
	c.deltasMu.RLock()
	defer c.deltasMu.RUnlock()
	if b := c.live[threadID]; b != nil {
		return b.id, b.text.String(), b.thinking.String()
	}
	return "", "", ""
}

func (c *Client) clearLiveBuffers(threadID string) {
	if threadID == "" {
		return
	}
	c.deltasMu.Lock()
	delete(c.live, threadID)
	c.deltasMu.Unlock()
}

func (c *Client) maintainLoop() {
	if c.federated {
		c.maintainFederatedLoop()
		return
	}
	for {
		select {
		case <-c.stopCh:
			return
		default:
		}

		if err := c.connectOnce(); err != nil {
			slog.Warn("[Codex] connection attempt failed", "err", err)
			select {
			case <-c.stopCh:
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}

		c.readLoop()

		c.mu.Lock()
		c.connected = false
		if c.conn != nil {
			_ = c.conn.Close()
			c.conn = nil
		}
		c.mu.Unlock()
		c.failAllPending(errors.New("codex app-server disconnected"))
		c.approvalsMu.Lock()
		clear(c.approvals)
		clear(c.patches)
		c.approvalsMu.Unlock()
		c.deltasMu.Lock()
		clear(c.live)
		c.deltasMu.Unlock()
		c.broadcast(NotificationEvent{Method: "connection/lost"})

		select {
		case <-c.stopCh:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Client) connectOnce() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ep := c.pinnedEndpoint
	var err error
	if ep == nil {
		ep, err = DiscoverEndpoint(ctx)
	}
	if err != nil {
		c.mu.Lock()
		c.endpoint = nil
		c.mu.Unlock()
		return fmt.Errorf("Codex app-server is unavailable; configure MCODEX_CODEX_CLI_PATH or MCODEX_CODEX_APP_SERVER_SOCKET")
	}

	if ep.ManagedCLI {
		if err := c.ensureCLIAppServer(ep); err != nil {
			return fmt.Errorf("start Codex CLI app-server: %w", err)
		}
	}
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	if ep.SocketPath != "" {
		dialer.NetDialContext = func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dialCtx, "unix", ep.SocketPath)
		}
	}
	conn, _, err := dialer.DialContext(ctx, ep.URL, nil)
	if err != nil {
		return fmt.Errorf("dial %s: %w", ep.URL, err)
	}

	// Perform synchronous initialize handshake before marking ready.
	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID.Add(1),
		"method":  "initialize",
		"params": map[string]any{
			"clientInfo": map[string]any{
				"name":    "mcodex",
				"title":   "mcodex Mobile Gateway",
				"version": "0.1.0",
			},
			"capabilities": map[string]any{
				"experimentalApi": true,
			},
		},
	}
	if err := conn.WriteJSON(initReq); err != nil {
		_ = conn.Close()
		return fmt.Errorf("send initialize: %w", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("read initialize response: %w", err)
	}
	var env RPCEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Error != nil || string(env.ID) != fmt.Sprint(initReq["id"]) || len(env.Result) == 0 {
		_ = conn.Close()
		return fmt.Errorf("initialize failed: %v %v", err, env.Error)
	}

	if err := conn.WriteJSON(map[string]any{"method": "initialized", "jsonrpc": "2.0"}); err != nil {
		conn.Close()
		return err
	}
	c.mu.Lock()
	select {
	case <-c.stopCh:
		c.mu.Unlock()
		conn.Close()
		return context.Canceled
	default:
	}
	c.conn, c.endpoint, c.connected = conn, ep, true
	c.mu.Unlock()
	c.broadcast(NotificationEvent{Method: "connection/ready"})
	slog.Info("[Codex] connected to app-server", "url", ep.URL, "pid", ep.PID)
	return nil
}

func (c *Client) writeJSON(v any) error {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()
	if conn == nil {
		return errors.New("codex app-server not connected")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return conn.WriteJSON(v)
}

func (c *Client) WaitReady(ctx context.Context) error {
	if ready, _ := c.Status(); ready {
		return ctx.Err()
	}
	ch, done := c.Subscribe()
	defer done()
	for {
		if ready, _ := c.Status(); ready {
			return ctx.Err()
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.stopCh:
			return context.Canceled
		}
	}
}

// Call invokes a JSON-RPC 2.0 method on Codex app-server and decodes the result.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	if c.federated {
		return c.federatedCall(ctx, method, params, out)
	}
	if err := c.WaitReady(ctx); err != nil {
		return err
	}
	idNum := c.nextID.Add(1)
	idKey := fmt.Sprintf("%d", idNum)
	ch := make(chan RPCEnvelope, 1)

	c.pendingMu.Lock()
	c.pending[idKey] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, idKey)
		c.pendingMu.Unlock()
	}()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      idNum,
		"method":  method,
		"params":  params,
	}
	if err := c.writeJSON(req); err != nil {
		return err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RespondApproval sends a JSON-RPC 2.0 response back to a Codex ServerRequest (approval / user input).
func (c *Client) RespondApproval(threadID, requestID string, result any) error {
	if c.federated {
		backend, rawID := c.resolveThread(threadID)
		if backend == nil {
			return errors.New("Codex connection for this session is unavailable")
		}
		return backend.RespondApproval(rawID, requestID, result)
	}
	c.approvalsMu.Lock()
	defer c.approvalsMu.Unlock()
	queue := c.approvals[threadID]
	if len(queue) == 0 || queue[0].RequestID != requestID {
		return errors.New("审批已失效，请刷新会话")
	}
	pa := queue[0]
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      pa.RawID,
		"result":  result,
	}
	if err := c.writeJSON(resp); err != nil {
		return err
	}
	c.approvals[threadID] = queue[1:]
	c.broadcast(NotificationEvent{Method: "approval/resolved", ThreadID: threadID})
	return nil
}

func (c *Client) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for k, ch := range c.pending {
		select {
		case ch <- RPCEnvelope{Error: &RPCError{Code: -32000, Message: err.Error()}}:
		default:
		}
		delete(c.pending, k)
	}
}

func (c *Client) readLoop() {
	for {
		c.mu.RLock()
		conn := c.conn
		c.mu.RUnlock()
		if conn == nil {
			return
		}
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var env RPCEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}

		// Case 1: Response to a client Call
		if env.Method == "" && len(env.ID) > 0 {
			key := strings.Trim(string(env.ID), `"`)
			c.pendingMu.Lock()
			ch := c.pending[key]
			c.pendingMu.Unlock()
			if ch != nil {
				ch <- env
			}
			continue
		}

		// Case 2: ServerRequest (has both Method and ID) -> Approval / UserInput
		if env.Method != "" && len(env.ID) > 0 {
			c.handleServerRequest(env)
			continue
		}

		// Case 3: ServerNotification (has Method, no ID)
		if env.Method != "" {
			c.handleServerNotification(env)
		}
	}
}

func (c *Client) handleServerRequest(env RPCEnvelope) {
	var meta struct {
		ThreadID       string `json:"threadId"`
		ConversationID string `json:"conversationId"`
		TurnID         string `json:"turnId"`
		ItemID         string `json:"itemId"`
		Command        string `json:"command"`
		Cwd            string `json:"cwd"`
		Reason         string `json:"reason"`
	}
	_ = json.Unmarshal(env.Params, &meta)
	tid := meta.ThreadID
	if tid == "" {
		tid = meta.ConversationID
	}
	if tid == "" {
		return
	}
	pa := &PendingApproval{
		RequestID:  fmt.Sprintf("%d-%s", time.Now().UnixNano(), env.ID),
		RawID:      append(json.RawMessage(nil), env.ID...),
		Method:     env.Method,
		ThreadID:   tid,
		TurnID:     meta.TurnID,
		ItemID:     meta.ItemID,
		Command:    meta.Command,
		Cwd:        meta.Cwd,
		Reason:     meta.Reason,
		RawParams:  append(json.RawMessage(nil), env.Params...),
		ReceivedAt: time.Now(),
	}
	c.approvalsMu.Lock()
	c.approvals[tid] = append(c.approvals[tid], pa)
	c.approvalsMu.Unlock()
	c.broadcast(NotificationEvent{Method: env.Method, ThreadID: tid, Params: env.Params})
}

func (c *Client) handleServerNotification(env RPCEnvelope) {
	var meta struct {
		ThreadID       string `json:"threadId"`
		Delta          string `json:"delta"`
		ItemID, TurnID string
		Item           struct {
			ID      string
			Changes []FileChangeEntry
		}
		Changes   []FileChangeEntry
		RequestID json.RawMessage
	}
	_ = json.Unmarshal(env.Params, &meta)
	tid := meta.ThreadID

	switch env.Method {
	case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		if tid != "" && meta.Delta != "" {
			c.deltasMu.Lock()
			b := c.live[tid]
			if b == nil || b.id != meta.ItemID || b.turn != meta.TurnID {
				b = &liveItem{id: meta.ItemID, turn: meta.TurnID}
				c.live[tid] = b
			}
			if env.Method == "item/agentMessage/delta" {
				b.text.WriteString(meta.Delta)
			} else {
				b.thinking.WriteString(meta.Delta)
			}
			c.deltasMu.Unlock()
		}
	case "thread/tokenUsage/updated":
		if tid != "" {
			var tu struct {
				TokenUsage struct {
					Total              TokenUsageBreakdown `json:"total"`
					Last               TokenUsageBreakdown `json:"last"`
					ModelContextWindow int64               `json:"modelContextWindow"`
				} `json:"tokenUsage"`
			}
			if json.Unmarshal(env.Params, &tu) == nil {
				c.tokenUsageMu.Lock()
				c.tokenUsage[tid] = &ThreadTokenUsageSnapshot{
					Total:              tu.TokenUsage.Total,
					Last:               tu.TokenUsage.Last,
					ModelContextWindow: tu.TokenUsage.ModelContextWindow,
					UpdatedAt:          time.Now(),
				}
				c.tokenUsageMu.Unlock()
			}
		}
	case "turn/started", "turn/completed":
		c.clearLiveBuffers(tid)
		c.approvalsMu.Lock()
		delete(c.approvals, tid)
		for k := range c.patches {
			if strings.HasPrefix(k, tid+"/") {
				delete(c.patches, k)
			}
		}
		c.approvalsMu.Unlock()
	case "item/started", "item/fileChange/patchUpdated":
		if meta.Item.ID != "" {
			meta.ItemID, meta.Changes = meta.Item.ID, meta.Item.Changes
		}
		if meta.Changes != nil {
			c.approvalsMu.Lock()
			c.patches[tid+"/"+meta.ItemID] = meta.Changes
			c.approvalsMu.Unlock()
		}
	case "item/completed":
		c.deltasMu.Lock()
		if b := c.live[tid]; b != nil && b.id == meta.Item.ID && (meta.TurnID == "" || b.turn == meta.TurnID) {
			delete(c.live, tid)
		}
		c.deltasMu.Unlock()
	case "serverRequest/resolved":
		if tid != "" {
			c.approvalsMu.Lock()
			for i, pa := range c.approvals[tid] {
				if string(pa.RawID) == string(meta.RequestID) {
					queue := c.approvals[tid]
					c.approvals[tid] = append(queue[:i], queue[i+1:]...)
					break
				}
			}
			c.approvalsMu.Unlock()
		}
	}

	c.broadcast(NotificationEvent{Method: env.Method, ThreadID: tid, Params: env.Params})
}
