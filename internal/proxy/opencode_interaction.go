package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"antigravity-mobile/internal/opencode"
)

type openCodePermission struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Message   string   `json:"message"`
}

type openCodeFormField struct {
	Key         string           `json:"key"`
	Type        string           `json:"type"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Required    bool             `json:"required"`
	Options     []openCodeOption `json:"options"`
	Default     json.RawMessage  `json:"default"`
	Custom      bool             `json:"custom"`
	Hidden      bool             `json:"hidden"`
}

type openCodeOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

type openCodeForm struct {
	ID     string              `json:"id"`
	Title  string              `json:"title"`
	Fields []openCodeFormField `json:"fields"`
}

func openCodePendingInteraction(ctx context.Context, client *opencode.Client, sessionID string) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if raw, err := client.SessionPermissions(ctx, sessionID); err == nil {
		var response struct {
			Data []openCodePermission `json:"data"`
		}
		if json.Unmarshal(raw, &response) == nil && len(response.Data) > 0 {
			request := response.Data[0]
			if request.ID != "" {
				target := strings.Join(request.Resources, "\n")
				return map[string]any{
					"requestId": request.ID, "trajectoryId": sessionID, "type": "permission",
					"title": "OpenCode 权限请求", "action": request.Action, "target": target,
					"description": request.Message, "reason": request.Message,
					"options": []map[string]any{
						{"id": "once", "text": "允许一次"},
						{"id": "always", "text": "始终允许"},
						{"id": "reject", "text": "拒绝", "isDeny": true},
					},
				}
			}
		}
	}
	raw, err := client.SessionForms(ctx, sessionID)
	if err != nil {
		return nil
	}
	var response struct {
		Data []openCodeForm `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || len(response.Data) == 0 || response.Data[0].ID == "" {
		return nil
	}
	detailRaw, err := client.SessionForm(ctx, sessionID, response.Data[0].ID)
	if err != nil {
		return openCodeFormInteraction(response.Data[0], sessionID)
	}
	var detail struct {
		Data openCodeForm `json:"data"`
	}
	if json.Unmarshal(detailRaw, &detail) != nil || detail.Data.ID == "" {
		return openCodeFormInteraction(response.Data[0], sessionID)
	}
	return openCodeFormInteraction(detail.Data, sessionID)
}

func openCodeFormInteraction(form openCodeForm, sessionID string) map[string]any {
	questions := make([]map[string]any, 0, len(form.Fields))
	for _, field := range form.Fields {
		if field.Key == "" || field.Hidden {
			continue
		}
		label := strings.TrimSpace(field.Title)
		if label == "" {
			label = field.Key
		}
		if field.Description != "" {
			label += "\n" + field.Description
		}
		question := map[string]any{"key": field.Key, "question": label, "fieldType": field.Type, "required": field.Required}
		options := make([]map[string]any, 0, len(field.Options)+2)
		for _, option := range field.Options {
			text := option.Label
			if option.Description != "" {
				text += " · " + option.Description
			}
			options = append(options, map[string]any{"id": option.Value, "text": text})
		}
		multi := field.Type == "multiselect"
		if field.Type == "boolean" {
			options = []map[string]any{{"id": "true", "text": "是"}, {"id": "false", "text": "否"}}
		}
		if len(options) > 0 {
			question["options"] = options
		}
		question["isMultiSelect"] = multi
		question["hasWriteIn"] = field.Custom || (field.Type == "string" && len(options) == 0) || field.Type == "number" || field.Type == "integer" || field.Type == "external"
		var defaultValue any
		if len(field.Default) > 0 {
			_ = json.Unmarshal(field.Default, &defaultValue)
		}
		switch value := defaultValue.(type) {
		case string:
			isOption := false
			for _, option := range field.Options {
				if option.Value == value {
					isOption = true
					break
				}
			}
			if field.Type == "boolean" || isOption {
				question["defaultOptionId"] = value
			} else {
				question["defaultWriteInValue"] = value
			}
		case bool:
			question["defaultOptionId"] = strconv.FormatBool(value)
		case float64:
			question["defaultWriteInValue"] = strconv.FormatFloat(value, 'f', -1, 64)
		case []any:
			defaults := make([]string, 0, len(value))
			for _, item := range value {
				if text, ok := item.(string); ok {
					defaults = append(defaults, text)
				}
			}
			question["defaultOptionIds"] = defaults
		}
		questions = append(questions, question)
	}
	if len(questions) == 0 {
		return nil
	}
	return map[string]any{
		"requestId": form.ID, "trajectoryId": sessionID, "type": "ask_question",
		"title": form.Title, "prompt": form.Title, "questions": questions,
	}
}

func (p *Proxy) handleOpenCodeInteraction(w http.ResponseWriter, r *http.Request, client *opencode.Client) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var req codexReply
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid interaction response"})
		return
	}
	sessionID := req.CascadeID
	if sessionID == "" {
		sessionID = req.TrajectoryID
	}
	if sessionID == "" || req.RequestID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "session and interaction IDs are required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if strings.HasPrefix(req.RequestID, "per") {
		decision := req.OptionID
		if decision == "" {
			decision = req.Decision
		}
		if req.Skipped {
			decision = "reject"
		}
		if err := client.ReplyPermission(ctx, sessionID, req.RequestID, decision); err != nil {
			writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if !strings.HasPrefix(req.RequestID, "frm_") {
		writeJSONResponse(w, http.StatusConflict, map[string]any{"error": "unsupported OpenCode interaction"})
		return
	}
	if req.Skipped {
		if err := client.CancelForm(ctx, sessionID, req.RequestID, "Skipped from mobile"); err != nil {
			writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	detailRaw, err := client.SessionForm(ctx, sessionID, req.RequestID)
	if err != nil {
		writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	var detail struct {
		Data openCodeForm `json:"data"`
	}
	if err := json.Unmarshal(detailRaw, &detail); err != nil || detail.Data.ID == "" {
		writeJSONResponse(w, http.StatusBadGateway, map[string]any{"error": "invalid OpenCode form details"})
		return
	}
	byKey := make(map[string]codexAnswer, len(req.QuestionResponses))
	for _, answer := range req.QuestionResponses {
		if answer.Key != "" {
			byKey[answer.Key] = answer
		}
	}
	answers := make(map[string]any, len(detail.Data.Fields))
	for index, field := range detail.Data.Fields {
		if field.Hidden {
			continue
		}
		answer, ok := byKey[field.Key]
		if !ok && index < len(req.QuestionResponses) {
			answer, ok = req.QuestionResponses[index], true
		}
		if !ok {
			if field.Required {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "missing required form answer"})
				return
			}
			continue
		}
		values := make([]string, 0, len(answer.SelectedOptionIDs)+1)
		for _, value := range answer.SelectedOptionIDs {
			values = append(values, value)
		}
		if value := strings.TrimSpace(answer.WriteInResponse); value != "" {
			values = append(values, value)
		}
		if len(values) == 0 {
			if field.Required && !answer.Skipped {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "required form answer is empty"})
				return
			}
			continue
		}
		switch field.Type {
		case "multiselect":
			answers[field.Key] = values
		case "boolean":
			value, parseErr := strconv.ParseBool(values[0])
			if parseErr != nil {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid boolean answer"})
				return
			}
			answers[field.Key] = value
		case "number":
			value, parseErr := strconv.ParseFloat(values[0], 64)
			if parseErr != nil {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid number answer"})
				return
			}
			answers[field.Key] = value
		case "integer":
			value, parseErr := strconv.ParseInt(values[0], 10, 64)
			if parseErr != nil {
				writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid integer answer"})
				return
			}
			answers[field.Key] = value
		default:
			answers[field.Key] = values[0]
		}
	}
	if err := client.ReplyForm(ctx, sessionID, req.RequestID, answers); err != nil {
		writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}
