package proxy

import (
	"antigravity-mobile/internal/codex"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"
)

type codexMedia struct{ InlineData, MimeType string }

func codexInputs(text string, media []codexMedia, ids []string) ([]map[string]any, error) {
	var out []map[string]any
	for _, img := range media {
		if !strings.HasPrefix(img.MimeType, "image/") || img.InlineData == "" {
			return nil, fmt.Errorf("图片格式无效")
		}
		if _, err := base64.StdEncoding.DecodeString(img.InlineData); err != nil {
			return nil, fmt.Errorf("图片数据无效")
		}
		out = append(out, map[string]any{"type": "image", "url": "data:" + img.MimeType + ";base64," + img.InlineData})
	}
	atts, err := resolveAttachmentRefs(ids)
	if err != nil {
		return nil, err
	}
	var files []Attachment
	for _, a := range atts {
		if a.Kind == "image" || strings.HasPrefix(a.Mime, "image/") {
			out = append(out, map[string]any{"type": "localImage", "path": a.Path})
		} else {
			files = append(files, a)
		}
	}
	if len(files) > 0 {
		text = strings.TrimSpace(text + "\n\n" + formatAttachmentBlock(files))
	}
	if text != "" {
		out = append(out, map[string]any{"type": "text", "text": text})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("消息为空")
	}
	return out, nil
}

var codexDelivery sync.Map

func sendCodexInput(ctx context.Context, c *codex.Client, tid, clientID string, strategy int, params map[string]any) error {
	if clientID == "" {
		clientID = rand.Text()
	}
	key := tid + "/" + clientID
	done := make(chan struct{})
	if prev, exists := codexDelivery.LoadOrStore(key, done); exists {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-prev.(chan struct{}):
		}
		if current, ok := codexDelivery.Load(key); ok && current == prev {
			return nil
		}
		return fmt.Errorf("上一次发送未确认，请刷新后重试")
	}
	success := false
	defer func() {
		if success {
			time.AfterFunc(10*time.Minute, func() { codexDelivery.Delete(key) })
		} else {
			codexDelivery.Delete(key)
		}
		close(done)
	}()
	var resp struct{ Thread codex.ThreadSummary }
	if err := c.Call(ctx, "thread/resume", map[string]any{"threadId": tid}, &resp); err != nil {
		return err
	}
	method := "turn/start"
	if turn := activeCodexTurn(resp.Thread); turn != "" || resp.Thread.Status.Type == "active" {
		params = map[string]any{"threadId": tid, "input": params["input"]}
		if strategy == 2 {
			method = "thread/queue/add"
		} else if turn != "" {
			method = "turn/steer"
			params["expectedTurnId"] = turn
		} else {
			return fmt.Errorf("找不到正在运行的轮次，请刷新会话")
		}
	} else {
		applyCodexPolicy(tid, params)
	}
	params["clientUserMessageId"] = clientID
	if err := c.Call(ctx, method, params, nil); err != nil {
		// A desktop turn can start after thread/resume reports idle. Once the
		// app-server exposes that turn, steer it with the same native RPC.
		if method == "turn/start" && strings.Contains(strings.ToLower(err.Error()), "already has an active writer") {
			for attempt := 0; attempt < 10; attempt++ {
				var latest struct{ Thread codex.ThreadSummary }
				if readErr := c.Call(ctx, "thread/read", map[string]any{"threadId": tid, "includeTurns": true}, &latest); readErr == nil {
					if activeTurn := activeCodexTurn(latest.Thread); activeTurn != "" {
						steerParams := map[string]any{
							"threadId":            tid,
							"expectedTurnId":      activeTurn,
							"input":               params["input"],
							"clientUserMessageId": clientID,
						}
						if steerErr := c.Call(ctx, "turn/steer", steerParams, nil); steerErr != nil {
							return steerErr
						}
						success = true
						return nil
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(250 * time.Millisecond):
				}
			}
		}
		return err
	}
	success = true
	return nil
}
func applyCodexPolicy(tid string, p map[string]any) {
	codexPermMu.RLock()
	explicit := codexGlobalPermExplicit || codexThreadPermModes[tid] != ""
	codexPermMu.RUnlock()
	if explicit {
		p["approvalPolicy"], p["sandboxPolicy"] = codexTurnPolicyForThread(tid)
	} else {
		delete(p, "approvalPolicy")
		delete(p, "sandboxPolicy")
	}
}
