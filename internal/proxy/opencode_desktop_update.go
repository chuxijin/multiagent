package proxy

import (
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"antigravity-mobile/internal/config"
)

const (
	opencodeDesktopFeedURL = "https://opencode.ai/update/api/latest/desktop/opencode/latest.yml"
	opencodeDesktopMaxSize = 256 << 20
)

var (
	opencodeManifestVersionRE = regexp.MustCompile(`(?m)^version:\s*["']?([^\s"'#]+)`)
	opencodeManifestFileRE    = regexp.MustCompile(`(?m)^  - url:\s*["']?([^\r\n"']+)["']?\r?\n    sha512:\s*([A-Za-z0-9+/=]+)`)
	opencodeUpdateJobsMu      sync.Mutex
	opencodeUpdateJobs        = map[string]*openCodeDesktopUpdateJob{}
	opencodeActiveUpdateJob   string
)

type openCodeDesktopInstaller struct {
	URL    string
	SHA512 string
}

type openCodeDesktopManifest struct {
	Version    string
	Installers map[string]openCodeDesktopInstaller
}

type openCodeDesktopUpdateJob struct {
	ID              string    `json:"jobId"`
	State           string    `json:"state"`
	CurrentVersion  string    `json:"currentVersion,omitempty"`
	TargetVersion   string    `json:"targetVersion,omitempty"`
	Message         string    `json:"message,omitempty"`
	Error           string    `json:"error,omitempty"`
	BytesDownloaded int64     `json:"bytesDownloaded,omitempty"`
	TotalBytes      int64     `json:"totalBytes,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
	installer       openCodeDesktopInstaller
}

type openCodeInstallerProgressReader struct {
	reader io.Reader
	jobID  string
	total  int64
	read   int64
}

func (r *openCodeInstallerProgressReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.read += int64(n)
		setOpenCodeDesktopUpdateJob(r.jobID, "downloading", "正在下载 OpenCode 官方安装包", r.read, r.total, "")
	}
	return n, err
}

func fetchOpenCodeDesktopManifest(ctx context.Context) (openCodeDesktopManifest, error) {
	feedURL := opencodeDesktopFeedURL
	switch runtime.GOOS {
	case "windows":
	case "darwin":
		feedURL = "https://opencode.ai/update/api/latest/desktop/opencode/latest-" + electronNodeArch(runtime.GOARCH) + "-mac.yml"
	case "linux":
		name := "latest-linux.yml"
		if electronNodeArch(runtime.GOARCH) == "arm64" {
			name = "latest-linux-arm64.yml"
		}
		feedURL = "https://opencode.ai/update/api/latest/desktop/opencode/" + name
	default:
		return openCodeDesktopManifest{}, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return openCodeDesktopManifest{}, err
	}
	request.Header.Set("Accept", "application/yaml, text/yaml, */*")
	request.Header.Set("Cache-Control", "no-cache")
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !isOpenCodeHTTPSURL(req.URL) {
			return fmt.Errorf("refusing unexpected OpenCode update redirect")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return openCodeDesktopManifest{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return openCodeDesktopManifest{}, fmt.Errorf("OpenCode update feed returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil {
		return openCodeDesktopManifest{}, err
	}
	if len(body) > 64*1024 {
		return openCodeDesktopManifest{}, fmt.Errorf("OpenCode update feed is too large")
	}
	return parseOpenCodeDesktopManifest(body)
}

func parseOpenCodeDesktopManifest(body []byte) (openCodeDesktopManifest, error) {
	versionMatch := opencodeManifestVersionRE.FindSubmatch(body)
	if len(versionMatch) != 2 {
		return openCodeDesktopManifest{}, fmt.Errorf("OpenCode update feed has no version")
	}
	version := strings.TrimSpace(string(versionMatch[1]))
	if !safeDesktopVersionRe.MatchString(version) {
		return openCodeDesktopManifest{}, fmt.Errorf("OpenCode update feed has an invalid version")
	}

	manifest := openCodeDesktopManifest{Version: version, Installers: make(map[string]openCodeDesktopInstaller)}
	for _, match := range opencodeManifestFileRE.FindAllSubmatch(body, -1) {
		if len(match) != 3 {
			continue
		}
		installerURL := strings.TrimSpace(string(match[1]))
		sha512Text := strings.TrimSpace(string(match[2]))
		parsed, err := url.Parse(installerURL)
		if err != nil || !isOpenCodeHTTPSURL(parsed) || parsed.User != nil {
			continue
		}
		for _, arch := range []string{"x64", "arm64"} {
			expectedPath := "/files/bin/" + version + "/opencode-desktop-win-" + arch + ".exe"
			if parsed.Path != expectedPath || parsed.RawQuery != "" || parsed.Fragment != "" {
				continue
			}
			if decoded, err := base64.StdEncoding.DecodeString(sha512Text); err != nil || len(decoded) != sha512.Size {
				continue
			}
			manifest.Installers[arch] = openCodeDesktopInstaller{URL: parsed.String(), SHA512: sha512Text}
		}
	}
	return manifest, nil
}

func (p *Proxy) handleOpenCodeDesktopUpdate(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/gateway/desktop/opencode-update/apply":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if config.GetDisableRemoteUpdate() {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "remote update disabled by host policy"})
			return
		}
		var request struct {
			Confirm bool `json:"confirm"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&request); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
			return
		}
		if !request.Confirm {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "请确认后再启动 OpenCode 更新程序"})
			return
		}
		if runtime.GOOS != "windows" {
			writeJSONResponse(w, http.StatusNotImplemented, map[string]any{"error": "OpenCode 一键更新目前只支持 Windows 桌面端"})
			return
		}
		installed := readInstalledDesktopVersions(r.Context())
		current := installed["opencode"]
		if current == "" {
			writeJSONResponse(w, http.StatusConflict, map[string]any{"error": "未找到当前用户安装的 OpenCode 桌面端"})
			return
		}
		job, err := startOpenCodeDesktopUpdateJob(current)
		if err != nil {
			writeJSONResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusAccepted, map[string]any{"ok": true, "jobId": job.ID, "state": job.State, "targetVersion": job.TargetVersion})
		go p.runOpenCodeDesktopUpdateJob(job.ID)
	case "/gateway/desktop/opencode-update/status":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		job, ok := getOpenCodeDesktopUpdateJob(r.URL.Query().Get("jobId"))
		if !ok {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"error": "OpenCode 更新任务不存在或已过期"})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "job": job})
	default:
		http.NotFound(w, r)
	}
}

func startOpenCodeDesktopUpdateJob(current string) (*openCodeDesktopUpdateJob, error) {
	manifest, err := fetchOpenCodeDesktopManifest(context.Background())
	if err != nil {
		return nil, fmt.Errorf("检查 OpenCode 更新失败：%w", err)
	}
	if !isSafeNewerDesktopVersion(manifest.Version, current) {
		return nil, fmt.Errorf("OpenCode 当前版本 %s 已是最新版本", current)
	}
	arch := ""
	switch runtime.GOARCH {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	default:
		return nil, fmt.Errorf("当前 Windows 架构暂不支持 OpenCode 更新")
	}
	if _, ok := manifest.Installers[arch]; !ok {
		return nil, fmt.Errorf("OpenCode 更新清单中没有当前设备架构的安装包")
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return nil, fmt.Errorf("无法创建更新任务")
	}
	job := &openCodeDesktopUpdateJob{
		ID: idBytesHex(idBytes[:]), State: "downloading", CurrentVersion: current,
		TargetVersion: manifest.Version, Message: "正在从 OpenCode 官方源下载并校验安装包", UpdatedAt: time.Now(),
		installer: manifest.Installers[arch],
	}
	opencodeUpdateJobsMu.Lock()
	defer opencodeUpdateJobsMu.Unlock()
	for id, old := range opencodeUpdateJobs {
		if (old.State == "completed" || old.State == "failed") && time.Since(old.UpdatedAt) > time.Hour {
			delete(opencodeUpdateJobs, id)
		}
	}
	if opencodeActiveUpdateJob != "" {
		if active := opencodeUpdateJobs[opencodeActiveUpdateJob]; active != nil && active.State != "completed" && active.State != "failed" {
			return nil, fmt.Errorf("已有 OpenCode 更新正在进行，请稍候")
		}
	}
	opencodeUpdateJobs[job.ID] = job
	opencodeActiveUpdateJob = job.ID
	return cloneOpenCodeDesktopUpdateJob(job), nil
}

func (p *Proxy) runOpenCodeDesktopUpdateJob(jobID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	job, ok := getOpenCodeDesktopUpdateJob(jobID)
	if !ok {
		return
	}
	setOpenCodeDesktopUpdateJob(jobID, "downloading", "正在下载 OpenCode 官方安装包", 0, 0, "")
	installerPath, err := downloadOpenCodeDesktopInstaller(ctx, jobID, job.TargetVersion, job.installer)
	if err != nil {
		failOpenCodeDesktopUpdateJob(jobID, err)
		return
	}
	setOpenCodeDesktopUpdateJob(jobID, "verifying", "正在校验 SHA-512 与 Windows 发布者签名", 0, 0, "")
	if err := verifyOpenCodeDesktopInstaller(ctx, installerPath); err != nil {
		failOpenCodeDesktopUpdateJob(jobID, err)
		return
	}
	setOpenCodeDesktopUpdateJob(jobID, "launching", "校验通过，正在电脑上启动官方安装程序", 0, 0, "")
	if err := launchOpenCodeDesktopInstaller(installerPath); err != nil {
		failOpenCodeDesktopUpdateJob(jobID, err)
		return
	}
	setOpenCodeDesktopUpdateJob(jobID, "completed", "官方安装程序已在电脑上启动，请按桌面提示完成更新", 0, 0, "")
}

func downloadOpenCodeDesktopInstaller(ctx context.Context, jobID, version string, installer openCodeDesktopInstaller) (string, error) {
	parsed, err := url.Parse(installer.URL)
	if err != nil || !isOpenCodeHTTPSURL(parsed) {
		return "", fmt.Errorf("拒绝不受信任的 OpenCode 安装包地址")
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		return "", fmt.Errorf("无法确定当前用户的缓存目录")
	}
	installDir := filepath.Join(cacheRoot, "MCG", "OpenCodeUpdate", version)
	if err := os.MkdirAll(installDir, 0700); err != nil {
		return "", fmt.Errorf("无法创建 OpenCode 更新缓存目录：%w", err)
	}
	installerPath := filepath.Join(installDir, "opencode-desktop-update.exe")
	if data, err := os.ReadFile(installerPath); err == nil && verifyOpenCodeSHA512(data, installer.SHA512) {
		return installerPath, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, installer.URL, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !isOpenCodeHTTPSURL(req.URL) {
			return fmt.Errorf("refusing unexpected OpenCode installer redirect")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("下载 OpenCode 安装包失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("OpenCode 安装包下载返回 HTTP %d", response.StatusCode)
	}
	if response.ContentLength > opencodeDesktopMaxSize {
		return "", fmt.Errorf("OpenCode 安装包大小异常，已停止下载")
	}
	setOpenCodeDesktopUpdateJob(jobID, "downloading", "正在下载 OpenCode 官方安装包", 0, response.ContentLength, "")
	tmpPath := installerPath + ".partial"
	file, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return "", fmt.Errorf("无法创建临时安装包：%w", err)
	}
	hasher := sha512.New()
	limited := io.LimitReader(response.Body, opencodeDesktopMaxSize+1)
	progressReader := &openCodeInstallerProgressReader{reader: limited, jobID: jobID, total: response.ContentLength}
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), progressReader)
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("保存 OpenCode 安装包失败：%w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("关闭 OpenCode 安装包失败：%w", closeErr)
	}
	if (response.ContentLength > 0 && written != response.ContentLength) || written == 0 || written > opencodeDesktopMaxSize {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("OpenCode 安装包下载不完整")
	}
	expectedHash, err := base64.StdEncoding.DecodeString(installer.SHA512)
	if err != nil || !strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), hex.EncodeToString(expectedHash)) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("OpenCode 安装包 SHA-512 校验失败")
	}
	if err := os.Remove(installerPath); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("无法替换旧的 OpenCode 更新缓存：%w", err)
	}
	if err := os.Rename(tmpPath, installerPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("无法保存已校验的 OpenCode 安装包：%w", err)
	}
	return installerPath, nil
}

func isOpenCodeHTTPSURL(target *url.URL) bool {
	if target == nil || !strings.EqualFold(target.Scheme, "https") || !strings.EqualFold(target.Hostname(), "opencode.ai") || target.User != nil {
		return false
	}
	return target.Port() == "" || target.Port() == "443"
}

func verifyOpenCodeSHA512(data []byte, expectedBase64 string) bool {
	expected, err := base64.StdEncoding.DecodeString(expectedBase64)
	if err != nil || len(expected) != sha512.Size {
		return false
	}
	actual := sha512.Sum512(data)
	return strings.EqualFold(hex.EncodeToString(actual[:]), hex.EncodeToString(expected))
}

func setOpenCodeDesktopUpdateJob(jobID, state, message string, downloaded, total int64, errText string) {
	opencodeUpdateJobsMu.Lock()
	defer opencodeUpdateJobsMu.Unlock()
	if job := opencodeUpdateJobs[jobID]; job != nil {
		job.State, job.Message, job.Error = state, message, errText
		job.BytesDownloaded, job.TotalBytes, job.UpdatedAt = downloaded, total, time.Now()
	}
}

func failOpenCodeDesktopUpdateJob(jobID string, err error) {
	if err == nil {
		return
	}
	setOpenCodeDesktopUpdateJob(jobID, "failed", "OpenCode 更新启动失败", 0, 0, err.Error())
}

func getOpenCodeDesktopUpdateJob(jobID string) (*openCodeDesktopUpdateJob, bool) {
	opencodeUpdateJobsMu.Lock()
	defer opencodeUpdateJobsMu.Unlock()
	job := opencodeUpdateJobs[strings.TrimSpace(jobID)]
	if job == nil {
		return nil, false
	}
	return cloneOpenCodeDesktopUpdateJob(job), true
}

func cloneOpenCodeDesktopUpdateJob(job *openCodeDesktopUpdateJob) *openCodeDesktopUpdateJob {
	if job == nil {
		return nil
	}
	copy := *job
	return &copy
}

func idBytesHex(b []byte) string { return hex.EncodeToString(b) }
