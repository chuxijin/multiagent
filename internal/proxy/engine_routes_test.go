package proxy

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"antigravity-mobile/internal/codex"
)

func TestParseOpenCodeDesktopManifestVersion(t *testing.T) {
	version, err := parseOpenCodeDesktopManifestVersion([]byte("files:\n  - url: https://opencode.ai/files/opencode.exe\nversion: 2.6.3\n"))
	if err != nil {
		t.Fatalf("parse manifest version: %v", err)
	}
	if version != "2.6.3" {
		t.Fatalf("version = %q, want 2.6.3", version)
	}

	if _, err := parseOpenCodeDesktopManifestVersion([]byte("version: latest\n")); err == nil {
		t.Fatal("expected invalid version to be rejected")
	}
	if _, err := parseOpenCodeDesktopManifestVersion([]byte("files: []\n")); err == nil {
		t.Fatal("expected missing version to be rejected")
	}
}

func TestIsSafeNewerDesktopVersion(t *testing.T) {
	if !isSafeNewerDesktopVersion("2.6.3", "2.6.1") {
		t.Fatal("expected 2.6.3 to be newer than 2.6.1")
	}
	if isSafeNewerDesktopVersion("2.6.1", "2.6.3") {
		t.Fatal("did not expect an update when the installed version is newer")
	}
	if isSafeNewerDesktopVersion("https://example.invalid/installer", "2.6.1") {
		t.Fatal("unsafe remote version must not be accepted")
	}
}

func TestEngineLaunchRejectsUnsupportedEngine(t *testing.T) {
	p := &Proxy{}
	req := httptest.NewRequest(http.MethodPost, "/gateway/engine/launch", strings.NewReader(`{"engine":"arbitrary-command"}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported engine") {
		t.Fatalf("expected unsupported engine to be rejected, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestEngineLaunchRequiresPost(t *testing.T) {
	p := &Proxy{}
	req := httptest.NewRequest(http.MethodGet, "/gateway/engine/launch", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected GET to be rejected, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestCodexSendMessageFailsFastWhenDisconnected(t *testing.T) {
	p := &Proxy{}
	req := httptest.NewRequest(http.MethodPost, "/gateway/SendUserCascadeMessage", strings.NewReader(`{"cascadeId":"thread-1","items":[{"text":"must not be queued"}]}`))
	rec := httptest.NewRecorder()
	p.handleCodexSendMessage(rec, req, codex.NewClient())
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "消息未发送") {
		t.Fatalf("expected disconnected Codex send to fail immediately, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestParseOpenCodeDesktopManifest(t *testing.T) {
	hash := base64.StdEncoding.EncodeToString(make([]byte, 64))
	body := []byte("files:\n  - url: https://opencode.ai/files/bin/2.6.3/opencode-desktop-win-x64.exe\n    sha512: " + hash + "\n    size: 100\nversion: 2.6.3\n")
	manifest, err := parseOpenCodeDesktopManifest(body)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if manifest.Version != "2.6.3" || manifest.Installers["x64"].SHA512 != hash {
		t.Fatalf("unexpected parsed manifest: %+v", manifest)
	}

	unsafe := []byte("files:\n  - url: https://evil.example/files/bin/2.6.3/opencode-desktop-win-x64.exe\n    sha512: " + hash + "\nversion: 2.6.3\n")
	unsafeManifest, err := parseOpenCodeDesktopManifest(unsafe)
	if err != nil {
		t.Fatalf("manifest version should still parse: %v", err)
	}
	if len(unsafeManifest.Installers) != 0 {
		t.Fatalf("untrusted installer URL accepted: %+v", unsafeManifest.Installers)
	}
}

func TestOpenCodeDesktopUpdateRouteStaysOnSharedGateway(t *testing.T) {
	for _, engine := range []string{"antigravity", "codex", "opencode"} {
		t.Run(engine, func(t *testing.T) {
			p := &Proxy{}
			req := httptest.NewRequest(http.MethodPost, "/gateway/desktop/opencode-update/apply", strings.NewReader(`{"confirm":false}`))
			req.Header.Set("X-Mgy-Engine", engine)
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "请确认") {
				t.Fatalf("expected shared update handler for engine %s to reject missing confirmation, got %d %s", engine, rec.Code, rec.Body.String())
			}
		})
	}
}
