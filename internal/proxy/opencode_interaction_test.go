package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"antigravity-mobile/internal/opencode"
)

func TestOpenCodePendingInteractionMapsPermissionsAndForms(t *testing.T) {
	permissions := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/session/ses_1/permission":
			if permissions {
				_, _ = w.Write([]byte(`{"data":[{"id":"per_1","sessionID":"ses_1","action":"bash","resources":["go test"],"message":"Run tests?"}]}`))
			} else {
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case "/api/session/ses_1/form":
			_, _ = w.Write([]byte(`{"data":[{"id":"frm_1","sessionID":"ses_1","title":"Need details","fields":[{"key":"name","type":"string"}]}]}`))
		case "/api/session/ses_1/form/frm_1":
			_, _ = w.Write([]byte(`{"data":{"id":"frm_1","sessionID":"ses_1","title":"Need details","fields":[{"key":"name","type":"string","title":"Name","required":true,"custom":true}] ,"state":{"status":"pending"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	permission := openCodePendingInteraction(t.Context(), client, "ses_1")
	if permission["requestId"] != "per_1" || permission["type"] != "permission" || len(permission["options"].([]map[string]any)) != 3 {
		t.Fatalf("permission mapping=%#v", permission)
	}
	permissions = false
	form := openCodePendingInteraction(t.Context(), client, "ses_1")
	if form["requestId"] != "frm_1" || form["type"] != "ask_question" {
		t.Fatalf("form mapping=%#v", form)
	}
	questions := form["questions"].([]map[string]any)
	if questions[0]["key"] != "name" || questions[0]["hasWriteIn"] != true {
		t.Fatalf("form question=%#v", questions[0])
	}
}

func TestOpenCodeFormInteractionRepliesTypedValues(t *testing.T) {
	var gotAnswers map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/form/frm_1":
			_, _ = w.Write([]byte(`{"data":{"id":"frm_1","sessionID":"ses_1","title":"Details","fields":[{"key":"name","type":"string","required":true},{"key":"tags","type":"multiselect","required":true,"options":[{"value":"a","label":"A"}]},{"key":"enabled","type":"boolean","required":true},{"key":"count","type":"integer","required":true}] ,"state":{"status":"pending"}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/form/frm_1/reply":
			var payload struct {
				Answer map[string]any `json:"answer"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			gotAnswers = payload.Answer
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"cascadeId":"ses_1","requestId":"frm_1","type":"ask_question","questionResponses":[{"questionIndex":0,"key":"name","writeInResponse":"Ada"},{"questionIndex":1,"key":"tags","selectedOptionIds":["a"]},{"questionIndex":2,"key":"enabled","selectedOptionIds":["true"]},{"questionIndex":3,"key":"count","writeInResponse":"3"}]}`
	recorder := httptest.NewRecorder()
	proxy := &Proxy{}
	proxy.handleOpenCodeInteraction(recorder, httptest.NewRequest(http.MethodPost, "/gateway/cascade/interaction", strings.NewReader(body)), client)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotAnswers["name"] != "Ada" || gotAnswers["enabled"] != true || gotAnswers["count"] != float64(3) {
		t.Fatalf("answers=%#v", gotAnswers)
	}
	if got := gotAnswers["tags"].([]any); len(got) != 1 || got[0] != "a" {
		t.Fatalf("tags=%#v", gotAnswers["tags"])
	}
}

func TestOpenCodePermissionReplyUsesNativeDecision(t *testing.T) {
	var payload map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/session/ses_1/permission/per_1/reply" {
			t.Fatalf("request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &Proxy{}
	recorder := httptest.NewRecorder()
	proxy.handleOpenCodeInteraction(recorder, httptest.NewRequest(http.MethodPost, "/gateway/cascade/interaction", strings.NewReader(`{"cascadeId":"ses_1","requestId":"per_1","optionId":"always"}`)), client)
	if recorder.Code != http.StatusOK || payload["decision"] != "always" {
		t.Fatalf("status=%d body=%s payload=%#v", recorder.Code, recorder.Body.String(), payload)
	}
}

func TestOpenCodeStopReportsWhenNoExecutionWasInterrupted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/session/ses_1/interrupt" {
			t.Fatalf("request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"interrupted":false}`))
	}))
	defer server.Close()
	client, err := opencode.NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	(&Proxy{}).handleOpenCodeStop(recorder, httptest.NewRequest(http.MethodPost, "/gateway/cascade/task/stop", strings.NewReader(`{"cascadeId":"ses_1"}`)), client)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
