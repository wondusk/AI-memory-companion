// Package capture 实现前台窗口截屏、aHash 变化检测与脱敏入库。
package capture

import (
	"amc/internal/config"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math/bits"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"amc/internal/privacy"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetShellWindow           = user32.NewProc("GetShellWindow")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetClientRect            = user32.NewProc("GetClientRect")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procClientToScreen           = user32.NewProc("ClientToScreen")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsIconic                 = user32.NewProc("IsIconic")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiAwareCtx    = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware       = user32.NewProc("SetProcessDPIAware")

	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")

	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
)

const (
	srcCopy             = 0x00CC0020
	dibRGBColors        = 0
	processQueryLimited = 0x1000
	signatureThreshold  = 10
	dedupThreshold      = 0.9
	minChars            = 20
	maxChars            = 4000
)

type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

// WindowInfo 是前台窗口信息。
type WindowInfo struct {
	HWND      uintptr `json:"hwnd"`
	Title     string  `json:"title"`
	Process   string  `json:"process"`
	X         int     `json:"x"`
	Y         int     `json:"y"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Minimized bool    `json:"minimized"`
}

func processName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	handle, _, _ := procOpenProcess.Call(processQueryLimited, 0, uintptr(pid))
	if handle == 0 {
		return ""
	}
	defer procCloseHandle.Call(handle)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageName.Call(handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return ""
	}
	full := windows.UTF16ToString(buf[:size])
	return filepath.Base(full)
}

// ForegroundWindowInfo 返回前台窗口信息；无窗口时返回 nil。
func ForegroundWindowInfo() (*WindowInfo, error) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return nil, nil
	}
	shell, _, _ := procGetShellWindow.Call()
	if hwnd == shell {
		return nil, nil
	}
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	titleBuf := make([]uint16, int(length)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))

	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	var client rect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return nil, nil
	}
	width := int(client.Right - client.Left)
	height := int(client.Bottom - client.Top)
	if width <= 0 || height <= 0 {
		return nil, nil
	}
	origin := point{}
	if ok, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin))); ok == 0 {
		return nil, nil
	}
	x, y := int(origin.X), int(origin.Y)

	// 可见截图应覆盖整块窗口（含标题栏），而不是仅客户区；优先用 DWM 的扩展边框，
	// 它排除了不可见的投影边距，最贴近用户看到的像素范围。
	var frame rect
	const dwmwaExtendedFrameBounds = 9
	if ok, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&frame)), unsafe.Sizeof(frame)); ok == 0 {
		if frame.Right > frame.Left && frame.Bottom > frame.Top {
			x, y = int(frame.Left), int(frame.Top)
			width, height = int(frame.Right-frame.Left), int(frame.Bottom-frame.Top)
		}
	} else if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&frame))); ok != 0 {
		if frame.Right > frame.Left && frame.Bottom > frame.Top {
			x, y = int(frame.Left), int(frame.Top)
			width, height = int(frame.Right-frame.Left), int(frame.Bottom-frame.Top)
		}
	}

	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return nil, nil
	}
	minimized, _, _ := procIsIconic.Call(hwnd)
	return &WindowInfo{
		HWND: hwnd, Title: windows.UTF16ToString(titleBuf),
		Process: processName(pid), X: x, Y: y,
		Width: width, Height: height, Minimized: minimized != 0,
	}, nil
}

// EnsureDPIAware 让进程按物理像素工作（Per-Monitor V2，失败回退 System DPI）。
// 截图类程序必须先声明：否则在缩放显示器上 GetClientRect/GetDC 坐标被虚拟化，
// 截取矩形会与真实屏幕像素错位，导致抓到窗口外的桌面内容。可重复调用（幂等）。
func EnsureDPIAware() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	if ok, _, _ := procSetProcessDpiAwareCtx.Call(uintptr(0xFFFFFFFFFFFFFFFC)); ok != 0 {
		return
	}
	// 回退：DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 不可用（旧系统）时用 System DPI。
	procSetProcessDPIAware.Call()
}

// ScreenSize 返回主屏幕尺寸。
func ScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(0)
	h, _, _ := procGetSystemMetrics.Call(1)
	return int(w), int(h)
}

// CaptureRect 截取屏幕矩形并返回 PNG 字节。
func CaptureRect(x, y, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("无效的截图尺寸")
	}
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("GetDC 失败")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC 失败")
	}
	defer procDeleteDC.Call(hdcMem)

	hbm, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hbm == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap 失败")
	}
	defer procDeleteObject.Call(hbm)

	old, _, _ := procSelectObject.Call(hdcMem, hbm)
	defer procSelectObject.Call(hdcMem, old)

	if ok, _, _ := procBitBlt.Call(hdcMem, 0, 0, uintptr(width), uintptr(height),
		hdcScreen, uintptr(x), uintptr(y), srcCopy); ok == 0 {
		return nil, fmt.Errorf("BitBlt 失败")
	}

	bmi := bitmapInfo{}
	bmi.Header.BiSize = uint32(unsafe.Sizeof(bmi.Header))
	bmi.Header.BiWidth = int32(width)
	bmi.Header.BiHeight = -int32(height)
	bmi.Header.BiPlanes = 1
	bmi.Header.BiBitCount = 32
	bmi.Header.BiCompression = 0

	buf := make([]byte, width*height*4)
	ret, _, _ := procGetDIBits.Call(hdcMem, hbm, 0, uintptr(height),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bmi)), dibRGBColors)
	if ret == 0 {
		return nil, fmt.Errorf("GetDIBits 失败")
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < width*height; i++ {
		b, g, r := buf[i*4], buf[i*4+1], buf[i*4+2]
		img.Pix[i*4] = r
		img.Pix[i*4+1] = g
		img.Pix[i*4+2] = b
		img.Pix[i*4+3] = 255
	}
	var out bytes.Buffer
	// PNG 是二进制数据，直接写入 bytes.Buffer，避免 string 与 []byte 之间的两次全量复制。
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// tileGraySum 与原 RGBA 加权公式保持一致；截图主路径是 *image.RGBA，
// 直接读取 Pix 可避免每个像素都经过接口转换，降低大截图哈希的 CPU 开销。
func tileGraySum(img image.Image, x0, y0, x1, y1 int) int {
	if rgba, ok := img.(*image.RGBA); ok {
		sum := 0
		for y := y0; y < y1; y++ {
			offset := rgba.PixOffset(x0, y)
			for x := x0; x < x1; x++ {
				r, g, b := int(rgba.Pix[offset]), int(rgba.Pix[offset+1]), int(rgba.Pix[offset+2])
				sum += (299*r + 587*g + 114*b) / 1000
				offset += 4
			}
		}
		return sum
	}
	sum := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			sum += int((299*int(r>>8) + 587*int(g>>8) + 114*int(b>>8)) / 1000)
		}
	}
	return sum
}

// AHash 计算 16x16 灰度 aHash。
func AHash(img image.Image) uint64 {
	const n = 16
	b := img.Bounds()
	gray := make([]int, n*n)
	for ty := 0; ty < n; ty++ {
		for tx := 0; tx < n; tx++ {
			x0 := b.Min.X + b.Dx()*tx/n
			x1 := b.Min.X + b.Dx()*(tx+1)/n
			y0 := b.Min.Y + b.Dy()*ty/n
			y1 := b.Min.Y + b.Dy()*(ty+1)/n
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if y1 <= y0 {
				y1 = y0 + 1
			}
			count := (x1 - x0) * (y1 - y0)
			if count > 0 {
				gray[ty*n+tx] = tileGraySum(img, x0, y0, x1, y1) / count
			}
		}
	}
	total := 0
	for _, v := range gray {
		total += v
	}
	mean := total / len(gray)
	var sig uint64
	for i, v := range gray {
		if v >= mean {
			sig |= 1 << uint(i)
		}
	}
	return sig
}

// Signature 从 PNG 计算 aHash。
func Signature(pngBytes []byte) (uint64, error) {
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return 0, err
	}
	return AHash(img), nil
}

// ExclusionRules 排除规则。
type ExclusionRules struct {
	TitleKeywords []string `json:"title_keywords"`
	Processes     []string `json:"processes"`
}

var defaultTitleKeywords = []string{
	"program manager", "keepass", "bitwarden", "1password", "lastpass", "dashlane",
	"password", "密码", "口令", "银行", "网银", "支付", "支付宝", "微信支付",
	"incognito", "inprivate", "无痕", "隐私浏览", "private browsing",
	"login", "sign in", "登录", "登陆", "验证码", "verification code",
}

var defaultProcesses = []string{
	"keepass", "keepassxc", "bitwarden", "1password", "lastpass", "dashlane", "authy",
}

func dedupe(items []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, item := range items {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}
	return out
}

// LoadExclusions 读取默认规则与 data/screen_exclusions.json。
func LoadExclusions(path string, extraTitles, extraProcesses []string) ExclusionRules {
	titles := append([]string{}, defaultTitleKeywords...)
	processes := append([]string{}, defaultProcesses...)
	if path == "" {
		path = filepath.Join(rootDir(), "data", "screen_exclusions.json")
	}
	if data, err := os.ReadFile(path); err == nil {
		var custom ExclusionRules
		if json.Unmarshal(data, &custom) == nil {
			titles = append(titles, custom.TitleKeywords...)
			processes = append(processes, custom.Processes...)
		}
	}
	titles = append(titles, extraTitles...)
	processes = append(processes, extraProcesses...)
	return ExclusionRules{dedupe(titles), dedupe(processes)}
}

func rootDir() string {
	return config.RootDir()
}

// IsExcluded 返回命中的排除原因。
func IsExcluded(info WindowInfo, rules ExclusionRules) string {
	title := strings.ToLower(info.Title)
	process := strings.ToLower(info.Process)
	for _, kw := range rules.TitleKeywords {
		if strings.Contains(title, strings.ToLower(kw)) {
			return "窗口标题包含「" + kw + "」"
		}
	}
	for _, name := range rules.Processes {
		if strings.Contains(process, strings.ToLower(name)) {
			return "进程 " + info.Process
		}
	}
	return ""
}

// IngestResult 采集入库结果。
type IngestResult struct {
	Action       string `json:"action"`
	Chars        int    `json:"chars"`
	SegmentID    int64  `json:"segment_id"`
	DroppedLines int    `json:"dropped_lines"`
	MaskedText   string `json:"masked_text"`
	Reason       string `json:"reason"`
}

// IngestOptions 采集入库参数。
type IngestOptions struct {
	KnownNames []string
	MinChars   int
	MaxChars   int
	Dedup      bool
	DryRun     bool
}

// IngestCapturedText 归一化、丢弃敏感行、脱敏、去重并写入 segment。
func IngestCapturedText(db *sql.DB, text, source string, opt IngestOptions) (IngestResult, error) {
	if opt.MinChars == 0 {
		opt.MinChars = minChars
	}
	if opt.MaxChars == 0 {
		opt.MaxChars = maxChars
	}
	normalized := privacy.NormalizeCapturedText(text)
	filtered, dropped := privacy.DropSensitiveLines(normalized)
	if strings.TrimSpace(filtered) == "" {
		return IngestResult{Action: "skipped_sensitive", DroppedLines: dropped, Reason: "全部内容都被判定为敏感"}, nil
	}

	existing, persons, err := loadPlaceholders(db)
	if err != nil {
		return IngestResult{}, err
	}
	known := append([]string{}, opt.KnownNames...)
	known = append(known, persons...)
	masked, newMap := privacy.Mask(filtered, known, existing)
	masked = strings.TrimSpace(masked)
	if len([]rune(masked)) > opt.MaxChars {
		masked = string([]rune(masked)[:opt.MaxChars])
	}
	if len([]rune(masked)) < opt.MinChars {
		return IngestResult{
			Action: "skipped_short", Chars: len([]rune(masked)), DroppedLines: dropped,
			MaskedText: masked, Reason: fmt.Sprintf("少于 %d 字符", opt.MinChars),
		}, nil
	}

	if opt.Dedup {
		sources := []string{"microphone", "system"}
		if source == "screen" || source == "chat" {
			sources = []string{source}
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(sources)), ",")
		args := make([]any, len(sources))
		for i, s := range sources {
			args[i] = s
		}
		rows, err := db.Query(
			"SELECT text_masked FROM segment WHERE source IN ("+marks+") ORDER BY id DESC LIMIT 5", args...)
		if err != nil {
			return IngestResult{}, err
		}
		var recent []string
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				rows.Close()
				return IngestResult{}, err
			}
			recent = append(recent, t)
		}
		rows.Close()
		for _, prev := range recent {
			if privacy.TextSimilarity(prev, masked) >= dedupThreshold {
				return IngestResult{
					Action: "skipped_duplicate", Chars: len([]rune(masked)),
					DroppedLines: dropped, MaskedText: masked, Reason: "与最近采集片段相似",
				}, nil
			}
		}
	}

	if opt.DryRun {
		return IngestResult{Action: "dry_run", Chars: len([]rune(masked)), DroppedLines: dropped, MaskedText: masked}, nil
	}
	if len(newMap) > 0 {
		tx, err := db.Begin()
		if err != nil {
			return IngestResult{}, err
		}
		for ph, real := range newMap {
			if _, err := tx.Exec(
				"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
				ph, real, privacy.KindOf(ph)); err != nil {
				tx.Rollback()
				return IngestResult{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return IngestResult{}, err
		}
	}
	ts := time.Now().Format("2006-01-02T15:04:05")
	res, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES (?, ?, ?, ?)",
		ts, ts, masked, source)
	if err != nil {
		return IngestResult{}, err
	}
	id, _ := res.LastInsertId()
	return IngestResult{
		Action: "written", Chars: len([]rune(masked)), SegmentID: id,
		DroppedLines: dropped, MaskedText: masked,
	}, nil
}

// LoadPlaceholders 返回占位符映射与已知人名，供调用方对来源字段等附加文本做脱敏。
func LoadPlaceholders(db *sql.DB) (map[string]string, []string, error) { return loadPlaceholders(db) }

func loadPlaceholders(db *sql.DB) (map[string]string, []string, error) {
	rows, err := db.Query("SELECT placeholder, real_value, kind FROM placeholder_map")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	existing := map[string]string{}
	var persons []string
	for rows.Next() {
		var ph, real, kind string
		if err := rows.Scan(&ph, &real, &kind); err != nil {
			return nil, nil, err
		}
		existing[ph] = real
		if kind == "person" {
			persons = append(persons, real)
		}
	}
	return existing, persons, rows.Err()
}

// Reader 是屏幕采集循环。
type Reader struct {
	DB        *sql.DB
	OCREngine interface {
		RecognizePNG([]byte) (string, error)
	}
	Exclusions ExclusionRules
	KnownNames []string
	// OwnProcess 是自身进程名；默认取当前可执行文件。
	// 从应用内点「手动截图」时前台窗口就是应用本身，识别它只会把界面文字写进记忆库。
	OwnProcess string
	FullScreen bool
	DryRun     bool
	Interval   time.Duration

	hasLast bool
	lastSig uint64
	lastCtx string
}

func (r *Reader) ownProcess() string {
	if r.OwnProcess != "" {
		return r.OwnProcess
	}
	return selfProcess()
}

// selfProcess 返回当前可执行文件名（取不到时为空串）。
func selfProcess() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Base(exe)
}

// CaptureOnce 执行一次采集。
func (r *Reader) CaptureOnce() (string, *IngestResult) {
	info, err := ForegroundWindowInfo()
	if err != nil || info == nil {
		return "no-window", nil
	}
	return r.captureInfo(*info)
}

// captureInfo 对给定窗口执行一次采集。
func (r *Reader) captureInfo(info WindowInfo) (string, *IngestResult) {
	if self := r.ownProcess(); self != "" && strings.EqualFold(info.Process, self) {
		return "self-window", nil
	}
	if info.Minimized {
		return "minimized", nil
	}
	if reason := IsExcluded(info, r.Exclusions); reason != "" {
		return "excluded: " + reason, nil
	}
	x, y, width, height := info.X, info.Y, info.Width, info.Height
	if r.FullScreen {
		width, height = ScreenSize()
		x, y = 0, 0
	}
	// 截的是屏幕像素：叠在前台窗口之上（或落在截取区域里的其它窗口）会一起被 OCR 入库，
	// 所以排除规则必须对「区域里实际可见的窗口」生效，而不只是前台窗口本身。
	if reason := excludedOverlapReason(x, y, width, height, r.Exclusions, info.HWND, r.ownProcess()); reason != "" {
		return "excluded-overlap: " + reason, nil
	}
	pngBytes, err := CaptureRect(x, y, width, height)
	if err != nil {
		return "capture-failed: " + err.Error(), nil
	}
	sig, err := Signature(pngBytes)
	if err != nil {
		return "hash-failed: " + err.Error(), nil
	}
	contextKey := info.Process + "|" + info.Title
	if r.hasLast && contextKey == r.lastCtx && bits.OnesCount64(r.lastSig^sig) <= signatureThreshold {
		return "unchanged", nil
	}
	r.hasLast, r.lastSig, r.lastCtx = true, sig, contextKey

	text, err := r.OCREngine.RecognizePNG(pngBytes)
	if err != nil {
		return "ocr-failed: " + err.Error(), nil
	}
	if strings.TrimSpace(text) == "" {
		return "no-text", nil
	}
	result, err := IngestCapturedText(r.DB, text, "screen", IngestOptions{
		KnownNames: r.KnownNames, DryRun: r.DryRun, Dedup: true,
	})
	if err != nil {
		return "ingest-failed: " + err.Error(), nil
	}
	return "ok", &result
}

// Run 持续采集，直到 ctx 取消。
func (r *Reader) Run(ctx context.Context, onResult func(status string, result *IngestResult)) error {
	if r.Interval <= 0 {
		r.Interval = 2 * time.Second
	}
	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			status, result := r.CaptureOnce()
			if onResult != nil {
				onResult(status, result)
			}
		}
	}
}
