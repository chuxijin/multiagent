package proxy

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestWaitForTCPListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitForTCPListener(ctx, listener.Addr().String()); err != nil {
		t.Fatalf("waitForTCPListener returned error for active listener: %v", err)
	}
}

func TestWaitForTCPListenerTimesOut(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := waitForTCPListener(ctx, address); err == nil {
		t.Fatal("expected timeout for an address without a listener")
	}
}
