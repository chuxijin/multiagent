package codex

import "testing"

func TestFederatedThreadIDsRouteToOwningBackend(t *testing.T) {
	federated := NewFederatedClient()
	first := newPinnedClient(&EndpointInfo{URL: "ws://127.0.0.1:1001", Source: "desktop"})
	second := newPinnedClient(&EndpointInfo{URL: "ws://127.0.0.1:1002", Source: "cli"})
	federated.backends = map[string]*Client{
		backendKey(first.pinnedEndpoint):  first,
		backendKey(second.pinnedEndpoint): second,
	}
	federated.backendOrder = []string{backendKey(first.pinnedEndpoint), backendKey(second.pinnedEndpoint)}

	qualified := federated.qualifyThread(backendKey(second.pinnedEndpoint), second, "same-thread-id", "cli")
	backend, rawID := federated.resolveThread(qualified)
	if backend != second || rawID != "same-thread-id" {
		t.Fatalf("resolved (%p, %q), want (%p, %q)", backend, rawID, second, "same-thread-id")
	}
}
