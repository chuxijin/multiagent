package proxy

import (
	"antigravity-mobile/internal/codex"
	"context"
	"net/url"
	"strconv"
	"strings"
)

// Use message offsets (not raw Codex item indices) for the Android history window.
func applyMessageWindow(payload map[string]any, q url.Values, delta *streamDeltaState) {
	messages, _ := payload["messages"].([]CascadeMessageItem)
	if messages == nil {
		messages = []CascadeMessageItem{}
	}
	total := len(messages)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 60
	}
	limit = min(limit, 500)
	end := total
	if n, err := strconv.Atoi(q.Get("offset")); err == nil && n >= 0 {
		end = min(n, total)
	}
	start := max(0, end-limit)
	if n, err := strconv.Atoi(q.Get("fromOffset")); err == nil && n >= 0 {
		start = max(end-500, min(n, end))
	}
	if n, err := strconv.Atoi(q.Get("afterOffset")); err == nil && n >= 0 {
		start = min(total, n)
		end = min(total, start+limit)
	}
	delete(payload, "steps")
	payload["totalMessages"], payload["nextOffset"], payload["hasMore"] = total, start, start > 0
	payload["isFullSnapshot"] = start == 0 && end == total
	payload["messages"] = messages[start:end]
	if delta != nil && delta.deltaVersion > 0 {
		frame := StreamUpdatePayload{Type: payload["type"].(string), Messages: messages[start:end]}
		delta.apply(&frame)
		if frame.Delta {
			payload["delta"] = true
			payload["messageIds"] = frame.MessageIDs
			payload["messages"] = frame.Messages
		}
	}
}

func codexQueue(ctx context.Context, c *codex.Client, tid string) []QueuedMessageItem {
	type submission struct {
		ID, ClientUserMessageID string
		Input                   []codex.UserInputItem
	}
	queue, err := codexPages[submission](ctx, c, "thread/queue/list", map[string]any{"threadId": tid})
	if err != nil {
		return nil
	}
	out := make([]QueuedMessageItem, 0, len(queue))
	for _, q := range queue {
		var parts []string
		for _, i := range q.Input {
			if i.Type == "text" {
				parts = append(parts, i.Text)
			} else if i.Type == "image" || i.Type == "localImage" {
				parts = append(parts, "[图片]")
			}
		}
		out = append(out, QueuedMessageItem{ID: q.ID, ClientMessageID: q.ClientUserMessageID, Text: strings.Join(parts, "\n")})
	}
	return out
}

func activeCodexTurn(t codex.ThreadSummary) string {
	for i := len(t.Turns) - 1; i >= 0; i-- {
		if t.Turns[i].Status == "inProgress" {
			return t.Turns[i].ID
		}
	}
	return ""
}
