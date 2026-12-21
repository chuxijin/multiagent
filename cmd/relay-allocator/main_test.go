package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"antigravity-mobile/internal/relay"
)

func TestRegisterAllocatesStableUniqueRelayDomains(t *testing.T) {
	cfg := allocatorConfig{
		listenAddr: "127.0.0.1:0",
		dataFile:   filepath.Join(t.TempDir(), "allocations.json"),
		secret:     "test-relay-signing-secret-long-enough",
		inviteCode: "test-invite-code",
		domain:     "magent.example",
		endpoint:   "wss://ctl.magent.example/_mgy_tunnel",
		region:     "home",
	}
	a, err := newAllocator(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(a.handleRegister))
	defer server.Close()

	register := func(machineID string) registerResponse {
		t.Helper()
		payload, err := json.Marshal(registerRequest{
			MachineID:    machineID,
			Platform:     "linux-amd64",
			InviteCode:   cfg.inviteCode,
			Capabilities: []string{"relay_v1", "cloudflare"},
		})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Post(server.URL+"/api/tunnel/register", "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("registration status = %d", resp.StatusCode)
		}
		var result registerResponse
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	first := register("machine-identifier-000000000001")
	if first.Mode != "relay_v1" || first.RelayEndpoint != cfg.endpoint {
		t.Fatalf("unexpected relay response: %+v", first)
	}
	claims, err := relay.VerifyToken(cfg.secret, first.Token, time.Now(), 0)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if claims.Domain != first.Subdomain || first.URL != "https://"+claims.Domain {
		t.Fatalf("token and endpoint domain mismatch: claims=%+v response=%+v", claims, first)
	}
	if first.Subdomain != "r-"+claims.ShortID+"."+cfg.domain {
		t.Fatalf("unexpected allocated domain: %s", first.Subdomain)
	}

	reused := register("machine-identifier-000000000001")
	if reused.Subdomain != first.Subdomain {
		t.Fatalf("machine allocation changed: %s -> %s", first.Subdomain, reused.Subdomain)
	}

	second := register("machine-identifier-000000000002")
	if second.Subdomain == first.Subdomain {
		t.Fatalf("distinct machines received the same domain %q", first.Subdomain)
	}
}

func TestRegisterRejectsInvalidInviteAndMissingRelayCapability(t *testing.T) {
	cfg := allocatorConfig{
		listenAddr: "127.0.0.1:0",
		dataFile:   filepath.Join(t.TempDir(), "allocations.json"),
		secret:     "test-relay-signing-secret-long-enough",
		inviteCode: "test-invite-code",
		domain:     "magent.example",
		endpoint:   "wss://ctl.magent.example/_mgy_tunnel",
		region:     "home",
	}
	a, err := newAllocator(cfg)
	if err != nil {
		t.Fatal(err)
	}

	request := func(body registerRequest) int {
		t.Helper()
		payload, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/register", bytes.NewReader(payload))
		resp := httptest.NewRecorder()
		a.handleRegister(resp, req)
		return resp.Code
	}

	if got := request(registerRequest{MachineID: "machine-identifier-000000000001", InviteCode: "wrong", Capabilities: []string{"relay_v1"}}); got != http.StatusUnauthorized {
		t.Fatalf("invalid invite status = %d, want %d", got, http.StatusUnauthorized)
	}
	if got := request(registerRequest{MachineID: "machine-identifier-000000000001", InviteCode: cfg.inviteCode, Capabilities: []string{"cloudflare"}}); got != http.StatusBadRequest {
		t.Fatalf("missing relay capability status = %d, want %d", got, http.StatusBadRequest)
	}
}

func TestAllocatorOnlyListensOnLoopback(t *testing.T) {
	cfg := allocatorConfig{listenAddr: "0.0.0.0:8444", domain: "magent.example", endpoint: "wss://ctl.magent.example/_mgy_tunnel"}
	if err := validateConfig(cfg); err == nil {
		t.Fatal("expected non-loopback listen address to be rejected")
	}
}
