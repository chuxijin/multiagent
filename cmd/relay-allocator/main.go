package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"antigravity-mobile/internal/relay"
	"antigravity-mobile/internal/securefile"
)

const maxRegisterBodyBytes = 32 << 10

type allocatorConfig struct {
	listenAddr string
	dataFile   string
	secret     string
	inviteCode string
	domain     string
	endpoint   string
	region     string
}

type allocation struct {
	ShortID   string `json:"short_id"`
	OwnerHash string `json:"owner_hash"`
	Domain    string `json:"domain"`
}

type allocationStore struct {
	Version     int                   `json:"version"`
	Allocations map[string]allocation `json:"allocations"`
}

type allocator struct {
	cfg allocatorConfig
	mu  sync.Mutex
	db  allocationStore
}

type registerRequest struct {
	MachineID     string   `json:"machine_id"`
	Platform      string   `json:"platform"`
	InviteCode    string   `json:"invite_code"`
	Capabilities  []string `json:"capabilities"`
	ClientVersion string   `json:"client_version"`
}

type registerResponse struct {
	Success       bool   `json:"success"`
	Reused        bool   `json:"reused"`
	Mode          string `json:"mode"`
	Region        string `json:"region"`
	RelayEndpoint string `json:"relay_endpoint"`
	TunnelID      string `json:"tunnel_id"`
	TunnelName    string `json:"tunnel_name"`
	Subdomain     string `json:"subdomain"`
	URL           string `json:"url"`
	Token         string `json:"token"`
}

func main() {
	cfg := allocatorConfig{
		listenAddr: envOrDefault("MGY_RELAY_ALLOCATOR_LISTEN", "127.0.0.1:8444"),
		dataFile:   envOrDefault("MGY_RELAY_ALLOCATOR_DATA_FILE", "/var/lib/mgy-relay-allocator/allocations.json"),
		secret:     strings.TrimSpace(os.Getenv("MGY_RELAY_SIGNING_SECRET")),
		inviteCode: strings.TrimSpace(os.Getenv("MGY_RELAY_ALLOCATOR_INVITE_CODE")),
		domain:     strings.TrimPrefix(strings.ToLower(envOrDefault("MGY_RELAY_ALLOCATOR_DOMAIN", "magent.yzxj.vip")), "."),
		endpoint:   strings.TrimSpace(envOrDefault("MGY_RELAY_ALLOCATOR_ENDPOINT", "wss://ctl.magent.yzxj.vip/_mgy_tunnel")),
		region:     strings.ToLower(strings.TrimSpace(envOrDefault("MGY_RELAY_ALLOCATOR_REGION", "home"))),
	}
	if cfg.secret == "" || cfg.inviteCode == "" {
		slog.Error("MGY_RELAY_SIGNING_SECRET and MGY_RELAY_ALLOCATOR_INVITE_CODE are required")
		os.Exit(1)
	}
	if err := validateConfig(cfg); err != nil {
		slog.Error("invalid relay allocator configuration", "err", err)
		os.Exit(1)
	}

	a, err := newAllocator(cfg)
	if err != nil {
		slog.Error("initialize relay allocator", "err", err)
		os.Exit(1)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/tunnel/register", a.handleRegister)

	server := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	slog.Info("relay allocator listening", "addr", cfg.listenAddr, "domain", cfg.domain)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("relay allocator stopped", "err", err)
		os.Exit(1)
	}
}

func validateConfig(cfg allocatorConfig) error {
	if strings.TrimSpace(cfg.domain) == "" || strings.ContainsAny(cfg.domain, "/:\\") {
		return fmt.Errorf("invalid allocator domain")
	}
	if !strings.HasPrefix(cfg.endpoint, "wss://") || !strings.HasSuffix(cfg.endpoint, relay.TunnelUpgradePath) {
		return fmt.Errorf("endpoint must be a wss URL ending in %s", relay.TunnelUpgradePath)
	}
	host, _, err := net.SplitHostPort(cfg.listenAddr)
	if err != nil || host == "" {
		return fmt.Errorf("allocator listen address must use a loopback IP and explicit port")
	}
	listenIP := net.ParseIP(host)
	if listenIP == nil || !listenIP.IsLoopback() {
		return fmt.Errorf("allocator listen address must be loopback-only")
	}
	if _, err := relay.SignToken("validation-secret", relay.TokenClaims{
		ShortID: "deadbeef", OwnerHash: "0123456789abcdef0123456789abcdef", Domain: "r-deadbeef." + cfg.domain,
	}); err != nil {
		return fmt.Errorf("invalid allocator domain: %w", err)
	}
	return nil
}

func newAllocator(cfg allocatorConfig) (*allocator, error) {
	a := &allocator{cfg: cfg, db: allocationStore{Version: 1, Allocations: make(map[string]allocation)}}
	data, err := os.ReadFile(cfg.dataFile)
	if err == nil {
		if err := securefile.VerifyPrivateFile(cfg.dataFile); err != nil {
			return nil, fmt.Errorf("allocation store permissions: %w", err)
		}
		if err := json.Unmarshal(data, &a.db); err != nil {
			return nil, fmt.Errorf("parse allocation store: %w", err)
		}
		if a.db.Version != 1 || a.db.Allocations == nil {
			return nil, fmt.Errorf("unsupported or invalid allocation store")
		}
		return a, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if err := a.persistLocked(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *allocator) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterBodyBytes)
	defer r.Body.Close()
	var req registerRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	providedCode := strings.TrimSpace(req.InviteCode)
	if headerCode := strings.TrimSpace(r.Header.Get("X-Invite-Code")); headerCode != "" {
		providedCode = headerCode
	}
	if len(providedCode) != len(a.cfg.inviteCode) || subtle.ConstantTimeCompare([]byte(providedCode), []byte(a.cfg.inviteCode)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_invite_code"})
		return
	}
	machineID := strings.TrimSpace(req.MachineID)
	if len(machineID) < 16 || len(machineID) > 256 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_machine_id"})
		return
	}
	if !contains(req.Capabilities, "relay_v1") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "relay_v1_required"})
		return
	}

	allocation, reused, err := a.allocate(machineID)
	if err != nil {
		slog.Error("allocate relay hostname", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "allocation_failed"})
		return
	}
	token, err := relay.SignToken(a.cfg.secret, relay.TokenClaims{
		Version:   1,
		ShortID:   allocation.ShortID,
		OwnerHash: allocation.OwnerHash,
		Domain:    allocation.Domain,
		Region:    a.cfg.region,
		IssuedAt:  time.Now().Unix(),
	})
	if err != nil {
		slog.Error("sign relay token", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "allocation_failed"})
		return
	}
	writeJSON(w, http.StatusOK, registerResponse{
		Success:       true,
		Reused:        reused,
		Mode:          "relay_v1",
		Region:        a.cfg.region,
		RelayEndpoint: a.cfg.endpoint,
		TunnelID:      "relay-" + allocation.ShortID,
		TunnelName:    "mgy-" + allocation.ShortID,
		Subdomain:     allocation.Domain,
		URL:           "https://" + allocation.Domain,
		Token:         token,
	})
}

func (a *allocator) allocate(machineID string) (allocation, bool, error) {
	keyBytes := sha256.Sum256([]byte(machineID))
	key := hex.EncodeToString(keyBytes[:])
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.db.Allocations[key]; ok {
		return existing, true, nil
	}
	used := make(map[string]struct{}, len(a.db.Allocations))
	for _, entry := range a.db.Allocations {
		used[entry.ShortID] = struct{}{}
	}
	for attempt := 0; attempt < 16; attempt++ {
		sid, err := randomHex(4)
		if err != nil {
			return allocation{}, false, err
		}
		if _, exists := used[sid]; exists {
			continue
		}
		ownerHash, err := randomHex(16)
		if err != nil {
			return allocation{}, false, err
		}
		entry := allocation{
			ShortID:   sid,
			OwnerHash: ownerHash,
			Domain:    "r-" + sid + "." + a.cfg.domain,
		}
		a.db.Allocations[key] = entry
		if err := a.persistLocked(); err != nil {
			delete(a.db.Allocations, key)
			return allocation{}, false, err
		}
		return entry, false, nil
	}
	return allocation{}, false, fmt.Errorf("could not allocate a unique short id")
}

func (a *allocator) persistLocked() error {
	data, err := json.MarshalIndent(a.db, "", "  ")
	if err != nil {
		return err
	}
	return securefile.WriteFileAtomic(a.cfg.dataFile, data)
}

func randomHex(n int) (string, error) {
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
