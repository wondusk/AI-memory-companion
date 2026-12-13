package capture

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/bits"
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
	// -wheelDelta*step 表示向上滚动 step 格。取 3：实测 step=1 时相邻页几乎相同、
	// 增量文本恒为空而误判到顶；step=3 能稳定翻页并覆盖更多历史，避免跳帧漏消息。
	scrollStep = 3

	wheelEvent = 0x0800 // MOUSEEVENTF_WHEEL
)

var (
	user32Scroll         = windows.NewLazySystemDLL("user32.dll")
	procSetCursorPos     = user32Scroll.NewProc("SetCursorPos")
	procSendInput        = user32Scroll.NewProc("SendInput")
	procGetCursorPos     = user32Scroll.NewProc("GetCursorPos")
	procGetForegroundWnd = user32Scroll.NewProc("GetForegroundWindow")
)

// errForegroundChanged 表示目标窗口已不在前台：绝不能继续注入滚轮事件。
var errForegroundChanged = errors.New("目标窗口已不在前台，已停止滚动（避免把输入事件投给其它程序）")

// mouseInput 用于 SendInput，结构与 MOUSEINPUT 对齐。
type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

// inputItem 对应 Windows INPUT（x64，总大小 40 字节）：DWORD type + 4 字节对齐 + MOUSEINPUT(32)。
// 注意：Type 后 Go 会自动补 4 字节对齐使 MI 落在偏移 8，8+32=40，与系统结构一致。
// 不能在末尾再加填充，否则 cbSize 变大、SendInput 会直接失败返回 0。
type inputItem struct {
	Type uint32
	MI   mouseInput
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
	// ContentLeftRatio 只对窗口右侧这一比例起始的内容区做 OCR/打分（0 表示整窗）。
	// 用于排除聊天软件左侧的会话列表、搜索框等非消息噪声，默认请传 0.3 左右。
	ContentLeftRatio float64
}

// ScrollScan 对指定窗口做「滚动 + OCR」的历史抓取。
// 只作用于前台可见的会话窗口；窗口必须保持可见且非最小化。
type ScrollScan struct {
	// Ctx 可选；取消后不再滚动或启动下一次 OCR，当前系统调用完成后退出。
	Ctx       context.Context
	DB        *sql.DB
	OCREngine interface {
		RecognizePNG([]byte) (string, error)
	}
	// MinChars 去噪阈值：识别文本少于该长度时不纳入计数。
	MinChars int
	// Exclusions 排除规则：截取区域内若有被排除的窗口可见（弹窗、置顶聊天窗等），
	// 不截也不 OCR——滚动抓取采的是屏幕像素，叠在上面的窗口会一起进库。
	Exclusions ExclusionRules
	// OwnProcess 自身进程名（可空，默认取当前可执行文件），用于忽略应用自己的窗口。
	OwnProcess string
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
//
// 安全：SendInput 是全局输入注入，落点取决于「当前前台窗口 + 光标位置」。
// 目标窗口一旦失去前台（用户切窗口、弹窗抢焦点、窗口被关掉），滚轮就会滚到
// 别的程序里（浏览器、编辑器、终端）。所以每次注入前都确认前台仍是目标窗口。
func sendWheel(hwnd uintptr, x, y int32, delta int) error {
	if delta == 0 {
		return nil
	}
	if hwnd != 0 && procGetForegroundWnd != nil {
		fg, _, _ := procGetForegroundWnd.Call()
		if uintptr(fg) != hwnd {
			return errForegroundChanged
		}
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

// sleepContext 等待指定时间，取消时立即返回并停止计时器。
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ScrollForWindow 对指定窗口执行滚动 OCR 抓取，直到到达会话开头或超过页数上限。
func (s *ScrollScan) ScrollForWindow(info WindowInfo, opt ScrollOptions) (*ScrollResult, error) {
	if info.Minimized {
		return nil, errors.New("窗口已最小化，无法滚动抓取")
	}
	if info.Width <= 0 || info.Height <= 0 {
		return nil, errors.New("窗口尺寸无效")
	}
	ctx := s.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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

	// 聊天区命中点：优先落在内容区（右侧）水平中线，避免点到左侧会话列表或标题栏。
	contentX := 0.5
	if opt.ContentLeftRatio > 0 && opt.ContentLeftRatio < 0.9 {
		contentX = (opt.ContentLeftRatio + 0.95) / 2
	}
	cx := info.X + int(float64(info.Width)*contentX)
	cy := info.Y + int(float64(info.Height)*0.5)

	// 内容区矩形（只对右侧聊天区 OCR/打分，排除左栏会话列表与搜索框噪声）。
	shotX, shotW := info.X, info.Width
	if opt.ContentLeftRatio > 0 && opt.ContentLeftRatio < 0.9 {
		shotX = info.X + int(float64(info.Width)*opt.ContentLeftRatio)
		shotW = info.Width - (shotX - info.X)
	}
	shotY := info.Y + int(float64(info.Height)*0.08)
	shotH := info.Height - (shotY - info.Y)

	own := s.OwnProcess
	if own == "" {
		own = selfProcess()
	}
	// 每一页都重新检查：滚动过程中随时可能弹出密码框/验证码通知，
	// 只在开头查一次等于把后半程的窗口都放行。
	if why := excludedOverlapReason(shotX, shotY, shotW, shotH, s.Exclusions, info.HWND, own); why != "" {
		return nil, fmt.Errorf("采集区域内有被排除的窗口可见：%s", why)
	}

	result := &ScrollResult{}
	prevSig := uint64(0)
	noChange := 0
	seen := map[string]bool{}
	var combined strings.Builder

	for page := 1; page <= maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if why := excludedOverlapReason(shotX, shotY, shotW, shotH, s.Exclusions, info.HWND, own); why != "" {
			// 中途出现被排除的窗口：已抓到的页照常返回，但不再继续截。
			break
		}
		// 1) 截图（只截内容区，排除左栏会话列表噪声）
		png, err := CaptureRect(shotX, shotY, shotW, shotH)
		if err != nil {
			if page == 1 {
				return nil, fmt.Errorf("截图失败: %w", err)
			}
			break
		}
		// 2) 计算签名（作为文本判定的兜底）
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

		// 4) 收集增量文本（按行去重，跨页重叠行不重复计入）
		newLineCount := 0
		for _, ln := range strings.Split(text, "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			norm := strings.Join(strings.Fields(ln), "")
			if !seen[norm] {
				seen[norm] = true
				newLineCount++
				result.Captures = append(result.Captures, ln)
				result.Chars += len([]rune(ln))
				if combined.Len() > 0 {
					combined.WriteByte('\n')
				}
				combined.WriteString(ln)
			}
		}
		if s.Callback != nil {
			s.Callback(page, text, false)
		}

		// 5) 变化检测：优先看是否出现未见过的文本行；无新行时再用像素差兜底。
		changed := newLineCount > 0
		if !changed && page > 1 {
			if sig != 0 && prevSig != 0 && popcount64(sig^prevSig) > signatureThreshold {
				changed = true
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
		if err := sendWheel(info.HWND, int32(cx), int32(cy), -step); err != nil {
			break
		}
		if err := sleepContext(ctx, stepDelay); err != nil {
			return result, err
		}
		result.Pages = page
		if page%20 == 0 {
			if err := sleepContext(ctx, 200*time.Millisecond); err != nil {
				return result, err
			}
		}
	}
	result.Combined = combined.String()
	if result.Pages == 0 {
		result.Pages = 1
	}

	// 读完后把视图滚回底部，避免用户回到会话时停在最早的消息处。
	if opt.RestoreBottom {
		for i := 0; i < result.Pages+2; i++ {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if err := sendWheel(info.HWND, int32(cx), int32(cy), step); err != nil {
				break
			}
			if err := sleepContext(ctx, 80*time.Millisecond); err != nil {
				return result, err
			}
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

// popcount64 统计 64 位整数置位个数（海明距离计算）。
func popcount64(x uint64) int {
	return bits.OnesCount64(x)
}
