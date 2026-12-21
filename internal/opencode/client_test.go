package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientReadOnlyDiscovery(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/api/info" {
			t.Errorf("path = %s, want /api/info", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"test","ready":true}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ServerInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"version":"test","ready":true}` || requests != 1 {
		t.Fatalf("response=%s requests=%d", got, requests)
	}
}

func TestDesktopServiceDiscoveryUsesRegisteredEndpointAndAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "opencode" || password != "desktop-secret" {
			t.Errorf("desktop service auth is incorrect")
		}
		if r.URL.Path != "/api/info" {
			t.Errorf("path=%s want /api/info", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"version":"desktop"}`)
	}))
	defer server.Close()

	serviceFile := filepath.Join(t.TempDir(), "service.json")
	wildcardURL := strings.Replace(server.URL, "127.0.0.1", "0.0.0.0", 1)
	data, err := json.Marshal(desktopServiceRegistration{URL: wildcardURL, Password: "desktop-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(serviceFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerModeEnv, "desktop")
	t.Setenv(ServiceFileEnv, serviceFile)
	t.Setenv(ServerURLEnv, "http://127.0.0.1:4096")
	t.Setenv(UsernameEnv, "standalone-user")
	t.Setenv(PasswordEnv, "standalone-secret")

	client, err := NewClientFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if client.baseURL != server.URL {
		t.Fatalf("desktop URL=%q want %q", client.baseURL, server.URL)
	}
	if _, err := client.ServerInfo(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestClientBasicAuthAndResourceRoutes(t *testing.T) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("agent:secret"))
	wantPaths := map[string]bool{
		"/api/agent":   false,
		"/api/project": false,
		"/api/session": false,
		"/api/model":   false,
		"/api/mcp":     false,
		"/api/skill":   false,
		"/api/experimental/session/ses_123/context/usage": false,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			t.Errorf("authorization header missing or incorrect")
		}
		if _, ok := wantPaths[r.URL.Path]; !ok {
			t.Errorf("unexpected route %s", r.URL.Path)
		} else {
			wantPaths[r.URL.Path] = true
		}
		if r.URL.Path == "/api/session" && r.URL.Query().Get("order") != "desc" {
			t.Errorf("session order = %q, want desc", r.URL.Query().Get("order"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "agent", "secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []func(context.Context) (json.RawMessage, error){
		client.Agents, client.Projects, client.Sessions, client.Models,
		func(ctx context.Context) (json.RawMessage, error) { return client.MCPServers(ctx, "") },
		func(ctx context.Context) (json.RawMessage, error) { return client.Skills(ctx, "") },
		func(ctx context.Context) (json.RawMessage, error) {
			return client.SessionContextUsage(ctx, "ses_123", 3)
		},
	} {
		if _, err := call(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for path, seen := range wantPaths {
		if !seen {
			t.Errorf("route %s was not requested", path)
		}
	}
}

func TestLatestMessagesRequestsNewestFirst(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/session/ses_1/message" || r.URL.Query().Get("order") != "desc" || r.URL.Query().Get("limit") != "25" {
			t.Errorf("latest-message request = %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"newest","type":"assistant"}]}`)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.LatestMessages(context.Background(), "ses_1", 25); err != nil {
		t.Fatal(err)
	}
}

func TestMCPAndSkillsUseWorkspaceLocation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("location[directory]"); got != `C:\work\demo` {
			t.Errorf("location directory=%q want %q", got, `C:\work\demo`)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.MCPServers(context.Background(), `C:\work\demo`); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Skills(context.Background(), `C:\work\demo`); err != nil {
		t.Fatal(err)
	}
}

func TestNewClientRejectsUnsafeOrInvalidURL(t *testing.T) {
	for _, input := range []string{"not a url", "ftp://localhost:4096", "http://user:pass@localhost:4096", "http://localhost:4096/?token=x"} {
		if _, err := NewClient(input, "", ""); err == nil {
			t.Errorf("NewClient(%q) unexpectedly succeeded", input)
		}
	}
	client, err := NewClient("", "", "")
	if err != nil || !strings.HasPrefix(client.baseURL, "http://127.0.0.1:") {
		t.Fatalf("default client = %#v, err=%v", client, err)
	}
}

func TestEventStreamUsesOpenCodeSSEEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/event" || r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("event request path=%s accept=%s", r.URL.Path, r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: session.text.delta\ndata: {}\n\n")
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.EventStream(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	body, err := io.ReadAll(stream)
	if err != nil || !strings.Contains(string(body), "session.text.delta") {
		t.Fatalf("event body=%q err=%v", body, err)
	}
}
