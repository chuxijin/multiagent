package proxy

import (
	"antigravity-mobile/internal/codex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type codexQuestion struct {
	ID, Header, Question string
	IsOther, IsSecret    bool
	Options              []struct{ Label, Description string }
}
type codexPrompt struct {
	Questions          []codexQuestion
	AvailableDecisions []any
}
type codexReply struct {
	CascadeID         string        `json:"cascadeId"`
	TrajectoryID      string        `json:"trajectoryId"`
	RequestID         string        `json:"requestId"`
	OptionID          string        `json:"optionId"`
	Decision          string        `json:"decision"`
	WriteInResponse   string        `json:"writeInResponse"`
	Skipped           bool          `json:"skipped"`
	QuestionResponses []codexAnswer `json:"questionResponses"`
}
type codexAnswer struct {
	QuestionIndex     int      `json:"questionIndex"`
	Key               string   `json:"key,omitempty"`
	SelectedOptionIDs []string `json:"selectedOptionIds"`
	WriteInResponse   string   `json:"writeInResponse"`
	Skipped           bool     `json:"skipped"`
}

func codexChoices(pa *codex.PendingApproval) []map[string]any {
	var prompt codexPrompt
	_ = json.Unmarshal(pa.RawParams, &prompt)
	if prompt.AvailableDecisions == nil {
		prompt.AvailableDecisions = []any{"accept", "decline"}
	}
	labels := map[string]string{"accept": "允许一次", "decline": "拒绝", "cancel": "停止本轮", "acceptForSession": "本会话允许"}
	opts := []map[string]any{}
	for _, raw := range prompt.AvailableDecisions {
		if id, ok := raw.(string); ok && labels[id] != "" {
			opts = append(opts, map[string]any{"id": id, "text": labels[id], "isDeny": id == "decline" || id == "cancel"})
		}
	}
	return opts
}
func codexInteraction(pa *codex.PendingApproval, step int) map[string]any {
	card := map[string]any{"requestId": pa.RequestID, "trajectoryId": pa.ThreadID, "stepIndex": step, "description": pa.Reason, "reason": pa.Reason}
	switch pa.Method {
	case "item/commandExecution/requestApproval":
		cmd := cleanCodexCommandLine(pa.Command)
		card["type"], card["title"], card["command"], card["target"], card["options"] = "run_command", "命令执行审批", cmd, cmd, codexChoices(pa)
		card["approvalPreview"] = map[string]any{"cwd": pa.Cwd}
	case "item/fileChange/requestApproval":
		card["type"], card["title"], card["options"] = "file_permission", "文件修改审批", codexChoices(pa)
		var paths []string
		var diff strings.Builder
		var added, removed int
		for _, ch := range pa.Changes {
			paths = append(paths, ch.Path)
			fmt.Fprintf(&diff, "%s\n%s\n", ch.Path, ch.Diff)
			a, d := countUnifiedDiffStats(ch.Diff)
			added += a
			removed += d
		}
		card["target"] = strings.Join(paths, "\n")
		preview := []rune(diff.String())
		card["approvalPreview"] = map[string]any{"displayPath": card["target"], "diffPreview": string(preview[:min(len(preview), 16000)]), "diffTruncated": len(preview) > 16000, "addedLines": added, "removedLines": removed}
	case "item/tool/requestUserInput":
		var p codexPrompt
		_ = json.Unmarshal(pa.RawParams, &p)
		var questions []map[string]any
		for _, q := range p.Questions {
			opts := []map[string]any{}
			for i, opt := range q.Options {
				text := opt.Label
				if opt.Description != "" {
					text += " · " + opt.Description
				}
				opts = append(opts, map[string]any{"id": strconv.Itoa(i + 1), "text": text})
			}
			questions = append(questions, map[string]any{"question": q.Question, "options": opts, "hasWriteIn": q.IsOther || len(opts) == 0 || q.IsSecret, "isSecret": q.IsSecret})
		}
		if len(questions) == 0 {
			return nil
		}
		card["type"], card["title"], card["questions"] = "ask_question", "Codex 需要你的回答", questions
		if len(questions) == 1 {
			q := questions[0]
			card["title"], card["prompt"], card["options"], card["hasWriteIn"] = q["question"], q["question"], q["options"], q["hasWriteIn"]
		}
	default:
		return nil
	}
	return card
}
func codexResponse(pa *codex.PendingApproval, req codexReply) (any, error) {
	invalid := errors.New("请检查本次审批选项或回答")
	switch pa.Method {
	case "item/fileChange/requestApproval", "item/commandExecution/requestApproval":
		id := req.OptionID
		if id == "" {
			id = req.Decision
		}
		if req.Skipped {
			id = "decline"
		}
		for _, opt := range codexChoices(pa) {
			if opt["id"] == id {
				return map[string]string{"decision": id}, nil
			}
		}
	case "item/tool/requestUserInput":
		var p codexPrompt
		_ = json.Unmarshal(pa.RawParams, &p)
		answers := map[string]any{}
		if !req.Skipped {
			if len(req.QuestionResponses) == 0 && len(p.Questions) == 1 {
				req.QuestionResponses = []codexAnswer{{SelectedOptionIDs: []string{req.OptionID}, WriteInResponse: req.WriteInResponse}}
			}
			for _, a := range req.QuestionResponses {
				if a.QuestionIndex < 0 || a.QuestionIndex >= len(p.Questions) {
					return nil, invalid
				}
				q := p.Questions[a.QuestionIndex]
				if answers[q.ID] != nil {
					return nil, invalid
				}
				values := []string{}
				for _, id := range a.SelectedOptionIDs {
					if id == "" || id == "__write_in__" {
						continue
					}
					n, err := strconv.Atoi(id)
					if err != nil || n < 1 || n > len(q.Options) {
						return nil, invalid
					}
					values = append(values, q.Options[n-1].Label)
				}
				if txt := strings.TrimSpace(a.WriteInResponse); txt != "" {
					values = append(values, txt)
				}
				if len(values) == 0 && !a.Skipped {
					return nil, invalid
				}
				answers[q.ID] = map[string]any{"answers": values}
			}
			if len(answers) != len(p.Questions) {
				return nil, invalid
			}
		}
		return map[string]any{"answers": answers}, nil
	}
	return nil, invalid
}
