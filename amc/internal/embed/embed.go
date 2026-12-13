// Package embed 提供本地语义向量：llama.cpp sidecar、模型下载与向量存取。
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"amc/internal/config"
	"amc/internal/logging"
	"amc/internal/netguard"
	"amc/internal/procenv"
	"amc/internal/safego"
)

// ErrNotReady 表示运行时或模型尚未安装。
var ErrNotReady = errors.New("语义检索运行时或模型尚未安装")

const (
	ModelName = "bge-small-zh-v1.5"
	Dim       = 512
)

// Status 是语义检索的可用状态。
type Status struct {
	RuntimeReady bool   `json:"runtime_ready"`
	ModelReady   bool   `json:"model_ready"`
	Running      bool   `json:"running"`
	Model        string `json:"model"`
	Dim          int    `json:"dim"`
	Error        string `json:"error"`
	RuntimeDir   string `json:"runtime_dir"`
	ModelPath    string `json:"model_path"`
}

// Manager 管理 llama-server 进程与嵌入请求。
type Manager struct {
	http *http.Client

	mu        sync.Mutex
	startMu   sync.Mutex
	cmd       *exec.Cmd
	port      int
	baseURL   string
	lastErr   error
	lastUsed  time.Time
	idle      time.Duration
	idleEvery time.Duration
}

// NewManager 创建管理器；空闲超过 AMC_EMBED_IDLE_MIN 分钟后自动停止 llama-server。
func NewManager() *Manager {
	idle := 15 * time.Minute
	if v := strings.TrimSpace(os.Getenv("AMC_EMBED_IDLE_MIN")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			if n <= 0 {
				idle = 0
			} else {
				idle = time.Duration(n) * time.Minute
			}
		}
	}
	// 请求体是记忆正文；本地 llama-server 不会重定向，跳转一律当异常处理。
	m := &Manager{
		http:      &http.Client{Timeout: 90 * time.Second, CheckRedirect: netguard.NoRedirect()},
		idle:      idle,
		idleEvery: time.Minute,
	}
	if idle > 0 {
		safego.Go("embed-idle", m.idleWatcher)
	}
	return m
}

func (m *Manager) touch() {
	m.mu.Lock()
	m.lastUsed = time.Now()
	m.mu.Unlock()
}

func (m *Manager) idleWatcher() {
	every := m.idleEvery
	if every <= 0 {
		every = time.Minute
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for range ticker.C {
		m.mu.Lock()
		running := m.cmd != nil
		last := m.lastUsed
		idle := m.idle
		m.mu.Unlock()
		if !running || idle <= 0 || last.IsZero() {
			continue
		}
		if time.Since(last) >= idle {
			logging.Info("本地语义服务空闲 %s，停止以释放内存", idle)
			m.Stop()
		}
	}
}

// Status 返回当前状态。
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{
		RuntimeReady: RuntimeReady(),
		ModelReady:   ModelReady(),
		Running:      m.cmd != nil,
		Model:        ModelName,
		Dim:          Dim,
		RuntimeDir:   RuntimeDir(),
		ModelPath:    ModelPath(),
	}
	if m.lastErr != nil {
		st.Error = m.lastErr.Error()
	}
	return st
}

// Install 下载运行时与模型（已存在则跳过）。
func (m *Manager) Install(ctx context.Context, step func(string)) error {
	if err := InstallAssets(ctx, step); err != nil {
		m.setError(err)
		return err
	}
	m.setError(nil)
	return nil
}

// Embed 返回文本的向量；必要时自动启动 llama-server。
func (m *Manager) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		base, err := m.ensureServer(ctx)
		if err != nil {
			m.setError(err)
			return nil, err
		}
		vecs, err := m.embedHTTP(ctx, base, texts)
		if err == nil {
			m.touch()
			m.setError(nil)
			return vecs, nil
		}
		lastErr = err
		m.Stop()
	}
	m.setError(lastErr)
	return nil, lastErr
}

func (m *Manager) embedHTTP(ctx context.Context, base string, texts []string) ([][]float32, error) {
	payload, err := json.Marshal(map[string]any{"input": texts, "model": ModelName})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求本地语义服务失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("本地语义服务返回 HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("解析语义向量失败: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("语义服务返回 %d 条向量，期望 %d 条", len(parsed.Data), len(texts))
	}
	out := make([][]float32, len(parsed.Data))
	for i, item := range parsed.Data {
		if len(item.Embedding) != Dim {
			return nil, fmt.Errorf("向量维度 %d，期望 %d", len(item.Embedding), Dim)
		}
		out[i] = item.Embedding
	}
	return out, nil
}

func (m *Manager) ensureServer(ctx context.Context) (string, error) {
	if !RuntimeReady() || !ModelReady() {
		return "", ErrNotReady
	}
	m.mu.Lock()
	cmd, base := m.cmd, m.baseURL
	m.mu.Unlock()
	if cmd != nil && m.healthy(ctx, base) {
		return base, nil
	}
	// 串行化启动，避免搜索与向量回填同时拉起两个 llama-server。
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	cmd, base = m.cmd, m.baseURL
	m.mu.Unlock()
	if cmd != nil && m.healthy(ctx, base) {
		return base, nil
	}
	m.Stop()

	port, err := freePort()
	if err != nil {
		return "", err
	}
	base = fmt.Sprintf("http://127.0.0.1:%d", port)
	logPath := filepath.Join(config.RootDir(), "data", "embed.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		logFile = nil
	}

	exe := filepath.Join(RuntimeDir(), "llama-server.exe")
	args := []string{
		"--model", ModelPath(),
		"--embedding",
		"--pooling", "cls",
		"--host", "127.0.0.1",
		"--port", fmt.Sprint(port),
		"--ctx-size", "512",
		"--batch-size", "512",
		"--no-webui",
	}
	cmd = exec.Command(exe, args...)
	cmd.Env = procenv.From(os.Environ())
	cmd.Dir = RuntimeDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动本地语义服务失败: %w", err)
	}

	done := make(chan struct{})
	safego.Go("embed-wait", func() {
		_ = cmd.Wait()
		close(done)
		m.mu.Lock()
		if m.cmd == cmd {
			m.cmd = nil
			m.baseURL = ""
		}
		m.mu.Unlock()
	})

	m.mu.Lock()
	m.cmd = cmd
	m.port = port
	m.baseURL = base
	m.lastUsed = time.Now()
	m.mu.Unlock()

	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			m.Stop()
			return "", errors.New("本地语义服务提前退出，详见 data/embed.log")
		case <-ctx.Done():
			m.Stop()
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
			if m.healthy(ctx, base) {
				logging.Info("本地语义服务已就绪（端口 %d）", port)
				return base, nil
			}
		}
	}
	m.Stop()
	return "", errors.New("本地语义服务启动超时")
}

func (m *Manager) healthy(ctx context.Context, base string) bool {
	if base == "" {
		return false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", base+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := m.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Stop 停止 llama-server。
func (m *Manager) Stop() {
	m.mu.Lock()
	cmd := m.cmd
	m.cmd = nil
	m.baseURL = ""
	m.lastUsed = time.Time{}
	m.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (m *Manager) setError(err error) {
	m.mu.Lock()
	m.lastErr = err
	m.mu.Unlock()
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
