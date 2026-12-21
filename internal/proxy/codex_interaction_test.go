package proxy

import (
	"encoding/json"
	"testing"

	"antigravity-mobile/internal/codex"
)

func TestCodexInteractionApprovalsRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		params string
		choice string
		want   string
	}{
		{"command allow once", "item/commandExecution/requestApproval", `{"command":"go test ./internal/proxy","availableDecisions":["accept","decline","acceptForSession"]}`, "accept", "accept"},
		{"command allow session", "item/commandExecution/requestApproval", `{"command":"go test ./internal/proxy","availableDecisions":["accept","decline","acceptForSession"]}`, "acceptForSession", "acceptForSession"},
		{"file deny", "item/fileChange/requestApproval", `{"changes":[{"path":"a.go","diff":"+x"}],"availableDecisions":["accept","decline"]}`, "decline", "decline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pa := &codex.PendingApproval{RequestID: "req1", ThreadID: "thread1", Method: tc.method, RawParams: json.RawMessage(tc.params)}
			card := codexInteraction(pa, 2)
			if card == nil || len(card["options"].([]map[string]any)) == 0 {
				t.Fatalf("missing interaction options: %#v", card)
			}
			response, err := codexResponse(pa, codexReply{OptionID: tc.choice})
			if err != nil {
				t.Fatal(err)
			}
			if response.(map[string]string)["decision"] != tc.want {
				t.Fatalf("response=%#v want=%q", response, tc.want)
			}
		})
	}
}

func TestCodexUserInputSelectionWriteInAndSecretRoundTrip(t *testing.T) {
	pa := &codex.PendingApproval{
		RequestID: "req2", ThreadID: "thread1", Method: "item/tool/requestUserInput",
		RawParams: json.RawMessage(`{"questions":[{"id":"choice","question":"Choose","options":[{"label":"A"},{"label":"B"}]},{"id":"detail","question":"More detail","isOther":true,"isSecret":true,"options":[]}]}`),
	}
	card := codexInteraction(pa, 0)
	if card == nil {
		t.Fatal("expected secret field to remain answerable")
	}
	questions := card["questions"].([]map[string]any)
	if questions[1]["isSecret"] != true {
		t.Fatalf("secret metadata missing: %#v", questions[1])
	}
	response, err := codexResponse(pa, codexReply{QuestionResponses: []codexAnswer{
		{QuestionIndex: 0, SelectedOptionIDs: []string{"2"}},
		{QuestionIndex: 1, WriteInResponse: "sensitive value"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	answers := response.(map[string]any)["answers"].(map[string]any)
	if got := answers["choice"].(map[string]any)["answers"].([]string)[0]; got != "B" {
		t.Fatalf("choice answer=%q", got)
	}
	if got := answers["detail"].(map[string]any)["answers"].([]string)[0]; got != "sensitive value" {
		t.Fatalf("write-in answer=%q", got)
	}
}
