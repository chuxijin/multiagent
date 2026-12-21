//go:build windows

package proxy

import (
	"net"
	"net/url"
	"testing"
)

func TestResolveCodexAppServerURLUsesConfiguredAvailablePort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	want := "ws://" + address
	got, alreadyRunning, err := resolveCodexAppServerURL(want, false)
	if err != nil {
		t.Fatalf("resolveCodexAppServerURL returned error: %v", err)
	}
	if got != want {
		t.Fatalf("resolved URL = %q, want %q", got, want)
	}
	if alreadyRunning {
		t.Fatal("alreadyRunning = true for a free port")
	}
}

func TestResolveCodexAppServerURLFallsBackWhenPortIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	blockedURL := "ws://" + listener.Addr().String()

	got, alreadyRunning, err := resolveCodexAppServerURL(blockedURL, false)
	if err != nil {
		t.Fatalf("resolveCodexAppServerURL returned error: %v", err)
	}
	if alreadyRunning {
		t.Fatal("alreadyRunning = true for an occupied port")
	}
	if got == blockedURL {
		t.Fatalf("resolved URL retained unavailable port %q", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("resolved URL is invalid: %v", err)
	}
	if u.Hostname() != "127.0.0.1" || u.Port() == "" {
		t.Fatalf("resolved URL is not a loopback endpoint: %q", got)
	}
}

func TestResolveCodexAppServerURLRejectsUnavailablePinnedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	blockedURL := "ws://" + listener.Addr().String()

	if _, _, err := resolveCodexAppServerURL(blockedURL, true); err == nil {
		t.Fatal("expected unavailable pinned endpoint to return an error")
	}
}
