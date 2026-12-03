package capture

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ------------------------- 滚轮输入所需的 Windows API -------------------------
//
// 滚动抓取的原理：对一个已打开的会话窗口，程序循环执行
//   「把鼠标移到聊天区 → 向上滚动一格 → 截图 OCR → 记录增量文本」，
//   直到画面不再变化（到达会话开头）。全程只做输入模拟与屏幕截图，
//   不读取聊天进程内存、不触碰本地数据库，零封号风险。

const (
	// WHEEL_DELTA 是单格滚动的标准增量和方向基数。
	wheelDelta = 120
	// 向上翻历史用负增量（WM_MOUSEWHEEL / SendInput 的约定）。
	// -wheelDelta*step 表示向上滚动 step 格。
	scrollStep = 3

	wheelEvent = 0x0800 // MOUSEEVENTF_WHEEL
)

var (
	user32Scroll     = windows.NewLazySystemDLL("user32.dll")
	procSetCursorPos = user32Scroll.NewProc("SetCursorPos")
	procSendInput    = user32Scroll.NewProc("SendInput")
	procGetCursorPos = user32Scroll.NewProc("GetCursorPos")
)

// pointW 与 system 的 POINT 结构对齐。
type pointW struct{ X, Y int32 }

// mouseInput 用于 SendInput，结构与 MOUSEINPUT 对齐。
type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

// inputItem 对应 INPUT，type=0 表示鼠标输入。
type inputItem struct {
	Type uint32
	MI   mouseInput
	_    [8]byte // 对齐到 INPUT 的大小（其余为键盘/硬件，这里只填鼠标）
}

// ScrollOptions 是滚动抓取的配置。
type ScrollOptions struct {
	// MaxPages 最大滚动步数，防止异常窗口无限循环。默认 200。
	MaxPages int
	// StepDelay 每次滚动后的稳定等待时长。默认 400ms。
	StepDelay time.Duration
	// LastFrames 连续多少次画面不变判定到达顶部。默认 3。
	LastFrames int
	// WheelDelta 每次滚动的格数（>0）。默认 scrollStep。
	WheelDelta int
	// DryRun 只收集文本，不写库。
	DryRun bool
	// RestoreBottom 结束后把视图滚回底部（多用于读取历史后回到最新消息）。
	RestoreBottom bool
}

// ScrollScan 对指定窗口做「滚动 + OCR」的历史抓取。
// 只作用于前台可见的会话窗口；窗口必须保持可见且非最小化。
type ScrollScan struct {
	DB        *sql.DB
	OCREngine interface {
		RecognizePNG([]byte) (string, error)
	}
	// MinChars 去噪阈值：识别文本少于该长度时不纳入计数。
	MinChars int
	// Callback 可选，每页 OCR 完成后触发，用于展示进度；nil 表示不回调。
	Callback func(page int, text string, finished bool)
}

// ScrollResult 返回捕获历史的原始片段列表。
type ScrollResult struct {
	Pages      int      `json:"pages"`
	Chars      int      `json:"chars"`
	HitTop     bool     `json:"hit_top"`
	Captures   []string `json:"captures"`    // 每页提取的文本（去重后）
	Combined   string   `json:"combined"`    // 全部拼接
	SegmentIDs []int64  `json:"segment_ids"` // 写库成功的 segment id
}

// scrollCursor 记录鼠标位置以便抓取后恢复。
type scrollCursor struct{ x, y int32 }

func (c *scrollCursor) save() error {
	if procGetCursorPos == nil {
		return nil
	}
	ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(c)))
	if ret == 0 {
		return errors.New("GetCursorPos 失败")
	}
	return nil
}

func (c *scrollCursor) restore() {
	if c == nil {
		return
	}
	if procSetCursorPos != nil {
		procSetCursorPos.Call(uintptr(c.x), uintptr(c.y))
	}
}

// sendWheel 在屏幕坐标 (x,y) 附近产生一次滚轮事件。
// delta<0 向上滚动（翻历史），delta>0 向下滚动。每格 wheelDelta=120。
func sendWheel(x, y int32, delta int) error {
	if delta == 0 {
		return nil
	}
	// 先把鼠标移到目标坐标，确保滚轮落在聊天区命中窗口。
	if procSetCursorPos != nil {
		procSetCursorPos.Call(uintptr(x), uintptr(y))
		time.Sleep(30 * time.Millisecond)
	}
	if procSendInput == nil {
		return errors.New("user32.SendInput 不可用")
	}
	mo := mouseInput{DwFlags: wheelEvent}
	if delta > 0 {
		mo.MouseData = uint32(delta * wheelDelta)
	} else {
		// 向上滚动：负值转 uint32，最高位（符号位）=1
		mo.MouseData = uint32(delta * wheelDelta)
	}
	var input inputItem
	input.Type = 0 // INPUT_MOUSE
	input.MI = mo
	ret, _, _ := procSendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(inputItem{}))
	if ret == 0 {
		return errors.New("SendInput 滚轮失败")
	}
	return nil
}

// ScrollForWindow 对指定窗口执行滚动 OCR 抓取，直到到达会话开头或超过页数上限。
func (s *ScrollScan) ScrollForWindow(info WindowInfo, opt ScrollOptions) (*ScrollResult, error) {
	if info.Minimized {
		return nil, errors.New("窗口已最小化，无法滚动抓取")
	}
	if info.Width <= 0 || info.Height <= 0 {
		return nil, errors.New("窗口尺寸无效")
	}
	// 准备参数
	maxPages := opt.MaxPages
	if maxPages <= 0 {
		maxPages = 200
	}
	stepDelay := opt.StepDelay
	if stepDelay <= 0 {
		stepDelay = 400 * time.Millisecond
	}
	lastFrames := opt.LastFrames
	if lastFrames <= 0 {
		lastFrames = 3
	}
	step := opt.WheelDelta
	if step <= 0 {
		step = scrollStep
	}

	// 记录鼠标位置，结束恢复
	var cursor scrollCursor
	_ = cursor.save()
	defer cursor.restore()

	// 聊天区命中点：窗口上部 35% 高度的水平中线，避免点到标题栏。
	cx := info.X + info.Width/2
	cy := info.Y + int(float64(info.Height)*0.35)

	result := &ScrollResult{}
	prevSig := uint64(0)
	noChange := 0
	seen := map[string]bool{}

	for page := 1; page <= maxPages; page++ {
		// 1) 截图
		png, err := CaptureRect(info.X, info.Y, info.Width, info.Height)
		if err != nil {
			if page == 1 {
				return nil, fmt.Errorf("截图失败: %w", err)
			}
			break
		}
		// 2) 计算签名
		sig, _ := Signature(png)

		// 3) OCR
		text := ""
		if s.OCREngine != nil {
			t, oerr := s.OCREngine.RecognizePNG(png)
			if oerr == nil {
				text = strings.TrimSpace(t)
			} else if page == 1 {
				return nil, fmt.Errorf("OCR 失败: %w", oerr)
			}
		}

		// 4) 收集增量文本（去重）
		if cleaned := s.cleanText(text); cleaned != "" {
			key := cleaned
			if !seen[key] {
				seen[key] = true
				result.Captures = append(result.Captures, cleaned)
				result.Chars += len([]rune(cleaned))
				if result.Combined != "" {
					result.Combined += "\n"
				}
				result.Combined += cleaned
			}
		}
		if s.Callback != nil {
			s.Callback(page, text, false)
		}

		// 5) 变化检测：与上一页签名差异
		changed := true
		if sig != 0 && page > 1 && prevSig != 0 {
			if popcount64(sig^prevSig) <= signatureThreshold {
				changed = false
			}
		}
		prevSig = sig

		if !changed {
			noChange++
			if noChange >= lastFrames {
				result.HitTop = true
				break
			}
		} else {
			noChange = 0
		}

		// 6) 滚动一步（向上 = 翻历史）
		if err := sendWheel(int32(cx), int32(cy), -step); err != nil {
			break
		}
		time.Sleep(stepDelay)
		result.Pages = page
		if page%20 == 0 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if result.Pages == 0 {
		result.Pages = 1
	}

	// 读完后把视图滚回底部，避免用户回到会话时停在最早的消息处。
	if opt.RestoreBottom {
		for i := 0; i < result.Pages+2; i++ {
			if err := sendWheel(int32(cx), int32(cy), step); err != nil {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
	}

	// 写库（若配置）
	if s.DB != nil && !opt.DryRun {
		for _, txt := range result.Captures {
			ing, ierr := IngestCapturedText(s.DB, txt, "chat", IngestOptions{
				MinChars: s.MinChars, Dedup: true,
			})
			if ierr == nil && ing.SegmentID > 0 {
				result.SegmentIDs = append(result.SegmentIDs, ing.SegmentID)
			}
		}
	}
	return result, nil
}

// cleanText 对 OCR 出的单页文本做基础清理：归一化、过滤纯状态行。
func (s *ScrollScan) cleanText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if isNoiseLine(l) {
			continue
		}
		lines = append(lines, l)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// isNoiseLine 判断是否为可丢弃的聊天界面噪音行。
func isNoiseLine(l string) bool {
	// 纯时间/日期/网络状态等
	if isDigitsLike(l) && len([]rune(l)) <= 24 {
		return true
	}
	if len([]rune(l)) < 2 {
		return true
	}
	return false
}

// isDigitsLike 判断字符串是否基本由数字与冒号/横线/空格组成（时间戳、日期）。
func isDigitsLike(s string) bool {
	cnt := 0
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == ':' || r == '-' || r == ' ' {
			cnt++
		}
	}
	return cnt > 0 && cnt == len([]rune(s))
}

// popcount64 统计 64 位整数置位个数（海明距离计算）。
func popcount64(x uint64) int {
	c := 0
	for x != 0 {
		x &= x - 1
		c++
	}
	return c
}
