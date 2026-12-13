// Package ocr 封装项目私有的 PaddleOCR-json / RapidOCR-json 子进程。
// 截图以 base64 经 stdin 传入，结果经 stdout 返回，不落盘。
package ocr

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"sync"
	"syscall"
	"time"

	"amc/internal/config"
	"amc/internal/procenv"
	"amc/internal/safego"
)

// Error OCR 调用错误。
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Info 引擎信息。
type Info struct {
	Engine     string `json:"engine"`
	EngineDir  string `json:"engine_dir"`
	Mkldnn     *bool  `json:"mkldnn"`
	CPUThreads int    `json:"cpu_threads"`
}

// Engine 是一个运行中的 OCR 子进程。
type Engine struct {
	EngineName string
	Dir        string
	Mkldnn     bool
	Threads    int
	Timeout    time.Duration

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

// DefaultThreads 返回默认线程数。
func DefaultThreads() int {
	n := 4
	if v := os.Getenv("NUMBER_OF_PROCESSORS"); v != "" {
		fmt.Sscan(v, &n)
	}
	if n < 1 {
		n = 1
	}
	if n > 16 {
		n = 16
	}
	return n
}

// EnginesDir 返回项目私有 OCR 引擎目录（vendor/ocr_engines）。
func EnginesDir() string {
	return filepath.Join(rootDir(), "third_party", "ocr_engines")
}

// ResolveEngineDir 定位引擎目录。
//
// 安全：override 只允许「应用自己的引擎目录」或「部署方用 LOCAL_OCR_<ENGINE>_DIR
// 显式配置的目录」。否则渲染层（或任何 IPC 调用方）传一个自己的目录进来，就能让
// 应用去执行任意同名 exe——那是一条从「有个可写目录」到「进程内持久化」的升级链。
func ResolveEngineDir(engine, override string) (string, string, error) {
	root := EnginesDir()
	if override != "" {
		if !allowedEngineOverride(engine, override) {
			return "", override, &Error{
				"拒绝在应用引擎目录之外执行 OCR 引擎：" + override +
					"（请在设置里安装引擎，或用 LOCAL_OCR_<ENGINE>_DIR 显式配置）"}
		}
		if engine == "auto" {
			for _, name := range []string{"paddle", "rapid"} {
				if exeExists(name, override) {
					return name, override, nil
				}
			}
			return "", override, &Error{"目录下没有可用的 OCR 引擎"}
		}
		if !exeExists(engine, override) {
			return "", override, &Error{engine + " 引擎不存在: " + override}
		}
		return engine, override, nil
	}
	if engine == "auto" {
		for _, name := range []string{"paddle", "rapid"} {
			dir := filepath.Join(root, name)
			if exeExists(name, dir) {
				return name, dir, nil
			}
		}
		return "", root, &Error{"没有可用的本地 OCR 引擎；可改用 Windows 系统 OCR，或用 amc ocr --install 把引擎复制到 " + root}
	}
	envName := "LOCAL_OCR_" + strings.ToUpper(engine) + "_DIR"
	dir := os.Getenv(envName)
	if dir == "" {
		dir = filepath.Join(root, engine)
	}
	if !exeExists(engine, dir) {
		return "", dir, &Error{"找不到 " + engine + " 引擎: " + dir}
	}
	return engine, dir, nil
}

// ResolveAuto 解析 auto 引擎：优先本地 Rapid/Paddle，缺失时回退 Windows 系统 OCR。
// 发布版不捆绑本地引擎，所有截图入口都必须经过这里，否则便携版只能报“没有可用的本地 OCR”。
func ResolveAuto() (engine, dir string, err error) {
	name, resolvedDir, rerr := ResolveEngineDir("auto", "")
	if rerr == nil {
		return name, resolvedDir, nil
	}
	if WindowsAvailable() {
		return "windows", "", nil
	}
	return "", "", &Error{"没有可用的 OCR 引擎：未安装 Rapid/Paddle，系统也没有可用的 Windows OCR 语言包"}
}

// rootDir 与 config.RootDir 保持一致（AMC_HOME > 项目目录 > exe 目录）。
func rootDir() string {
	return config.RootDir()
}

// engineCandidates 把 engine 展开成可能的具体引擎名（auto → paddle/rapid）。
func engineCandidates(engine string) []string {
	switch engine {
	case "", "auto":
		return []string{"paddle", "rapid"}
	}
	return []string{engine}
}

// allowedEngineOverride 判断 override 目录是否可信。
func allowedEngineOverride(engine, dir string) bool {
	want := cleanAbs(dir)
	root := cleanAbs(EnginesDir())
	if rel, err := filepath.Rel(root, want); err == nil && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return true
	}
	for _, name := range engineCandidates(engine) {
		env := os.Getenv("LOCAL_OCR_" + strings.ToUpper(name) + "_DIR")
		if env != "" && cleanAbs(env) == want {
			return true
		}
	}
	return false
}

// cleanAbs 统一成绝对路径（Windows 下大小写不敏感，统一小写比较）。
func cleanAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return abs
}

func exeExists(engine, dir string) bool {
	name := "RapidOCR-json.exe"
	if engine == "paddle" {
		name = "PaddleOCR-json.exe"
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
		return true
	}
	alt := strings.ReplaceAll(name, "-", "_")
	_, err := os.Stat(filepath.Join(dir, alt))
	return err == nil
}

func commandFor(engine, dir string, threads int, mkldnn bool) (string, []string) {
	exe := filepath.Join(dir, "RapidOCR-json.exe")
	if engine == "paddle" {
		exe = filepath.Join(dir, "PaddleOCR-json.exe")
		return exe, []string{
			"--enable_mkldnn=" + boolStr(mkldnn),
			"--config_path=models/config_chinese.txt",
			fmt.Sprintf("--cpu_threads=%d", threads),
			"--limit_side_len=960",
		}
	}
	return exe, []string{
		"--models=models",
		"--det=ch_PP-OCRv3_det_infer.onnx",
		"--cls=ch_ppocr_mobile_v2.0_cls_infer.onnx",
		"--rec=rec_ch_PP-OCRv4_infer.onnx",
		"--keys=dict_chinese.txt",
		fmt.Sprintf("--numThread=%d", threads),
		"--ensureAscii=1",
	}
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// New 创建引擎描述（不启动进程）。
func New(engine, dir string, mkldnn bool, threads int) *Engine {
	if threads <= 0 {
		threads = DefaultThreads()
	}
	e := &Engine{EngineName: engine, Dir: dir, Mkldnn: mkldnn, Threads: threads, Timeout: 30 * time.Second}
	if engine == "rapid" {
		e.Mkldnn = false
	}
	return e
}

// Info 返回引擎信息。
func (e *Engine) Info() Info {
	var mk *bool
	if e.EngineName == "paddle" {
		v := e.Mkldnn
		mk = &v
	}
	return Info{Engine: e.EngineName, EngineDir: e.Dir, Mkldnn: mk, CPUThreads: e.Threads}
}

// Start 启动子进程并等待 "OCR init completed"。
func (e *Engine) Start() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cmd != nil {
		return nil
	}
	exe, args := commandFor(e.EngineName, e.Dir, e.Threads, e.Mkldnn)
	cmd := exec.Command(exe, args...)
	cmd.Env = procenv.From(os.Environ())
	cmd.Dir = e.Dir
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	e.cmd, e.stdin, e.stdout = cmd, stdin, bufio.NewReader(stdout)

	ready := make(chan error, 1)
	safego.Go("ocr-sidecar-ready", func() {
		for {
			line, err := e.stdout.ReadBytes('\n')
			if err != nil {
				ready <- fmt.Errorf("OCR 引擎启动失败: %w", err)
				return
			}
			if bytes.Contains(line, []byte("OCR init completed")) {
				ready <- nil
				return
			}
		}
	})
	select {
	case err := <-ready:
		if err != nil {
			e.closeLocked()
			return err
		}
		return nil
	case <-time.After(e.Timeout):
		e.closeLocked()
		return &Error{e.EngineName + " OCR 引擎启动超时"}
	}
}

// RecognizePNG 识别 PNG 字节，返回文本。
func (e *Engine) RecognizePNG(png []byte) (string, error) {
	if err := e.Start(); err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cmd == nil || e.stdin == nil || e.stdout == nil {
		return "", &Error{"OCR 引擎未启动"}
	}
	payload, _ := json.Marshal(map[string]string{
		"image_base64": base64.StdEncoding.EncodeToString(png),
	})
	if _, err := e.stdin.Write(append(payload, '\n')); err != nil {
		return "", &Error{"OCR 引擎通信失败: " + err.Error()}
	}
	line, err := e.readLineLocked()
	if err != nil {
		return "", err
	}
	var response map[string]any
	if err := json.Unmarshal(line, &response); err != nil {
		return "", &Error{"OCR 引擎返回非 JSON"}
	}
	return parseResponse(response)
}

// readLineLocked 在持有 e.mu 时读取一行响应；超时则杀掉卡住的引擎，下次调用会重新启动。
func (e *Engine) readLineLocked() ([]byte, error) {
	type result struct {
		line []byte
		err  error
	}
	ch := make(chan result, 1)
	safego.Go("ocr-sidecar-read", func() {
		line, err := e.stdout.ReadBytes('\n')
		ch <- result{line, err}
	})
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, &Error{"OCR 引擎没有返回结果: " + r.err.Error()}
		}
		return r.line, nil
	case <-time.After(timeout):
		e.closeLocked()
		return nil, &Error{e.EngineName + " OCR 引擎响应超时，已终止进程，请重试"}
	}
}

func parseResponse(resp map[string]any) (string, error) {
	code := -1
	if v, ok := resp["code"].(float64); ok {
		code = int(v)
	}
	if code == 101 {
		return "", nil
	}
	if code != 100 {
		return "", &Error{fmt.Sprintf("OCR 失败（code=%d）：%v", code, resp["data"])}
	}
	data, ok := resp["data"].([]any)
	if !ok {
		if s, ok := resp["data"].(string); ok {
			return s, nil
		}
		return "", nil
	}
	var parts []string
	for _, item := range data {
		switch v := item.(type) {
		case map[string]any:
			if s, ok := v["text"].(string); ok && s != "" {
				parts = append(parts, s)
			}
		case string:
			if v != "" {
				parts = append(parts, v)
			}
		}
	}
	return strings.Join(parts, "\n"), nil
}

// Close 结束引擎进程树。
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeLocked()
}

func (e *Engine) closeLocked() {
	if e.cmd == nil {
		return
	}
	pid := e.cmd.Process.Pid
	_ = e.cmd.Process.Kill()
	kill := exec.Command("taskkill", "/PID", fmt.Sprint(pid), "/T", "/F")
	// 与其它子进程一致地净化环境：taskkill 用不到 API Key，
	// 但「所有子进程都不继承密钥」这条规则不留例外，否则下次新增调用点时又会漏。
	kill.Env = procenv.From(os.Environ())
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = kill.Run()
	_ = e.cmd.Wait()
	e.cmd, e.stdin, e.stdout = nil, nil, nil
}

// Check 检查引擎是否可用。
func Check(engine, override string) (Info, error) {
	// Windows 系统 OCR / Umi HTTP 不是目录型引擎，直接返回其信息，不走本地目录解析。
	switch engine {
	case "windows":
		return NewWindows().Info(), nil
	case "umi":
		return NewUmi("").Info(), nil
	}
	name, dir, err := ResolveEngineDir(engine, override)
	if err != nil {
		return Info{}, err
	}
	e := New(name, dir, true, DefaultThreads())
	return e.Info(), nil
}

// IngestCaptured 通过 OCR 识别 PNG 后交给采集清洗层。
type IngestFunc func(text, source string) (string, error)

// OCRAndIngest 识别并调用采集函数。
func (e *Engine) OCRAndIngest(png []byte, source string, ingest IngestFunc) (string, error) {
	text, err := e.RecognizePNG(png)
	if err != nil {
		return "", err
	}
	return ingest(text, source)
}

var _ = sql.ErrNoRows
