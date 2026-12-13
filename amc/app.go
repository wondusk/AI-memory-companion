package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"amc/internal/asr"
	modelassets "amc/internal/assets"
	"amc/internal/autostart"
	"amc/internal/backup"
	"amc/internal/capture"
	"amc/internal/config"
	"amc/internal/docgen"
	"amc/internal/document"
	"amc/internal/embed"
	"amc/internal/graph"
	"amc/internal/handwriting"
	"amc/internal/hotkey"
	"amc/internal/importdoc"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/memory"
	"amc/internal/nightly"
	"amc/internal/notification"
	"amc/internal/notify"
	"amc/internal/ocr"
	"amc/internal/pathguard"
	"amc/internal/phmap"
	"amc/internal/pipeline"
	"amc/internal/privacy"
	"amc/internal/procenv"
	"amc/internal/reminder"
	"amc/internal/safego"
	"amc/internal/schedule"
	"amc/internal/scheduler"
	"amc/internal/secret"
	"amc/internal/store"
	"amc/internal/transcript"
	"amc/internal/tray"
	"amc/internal/updater"
	"amc/internal/usage"
	"amc/internal/version"
)

// App 是 Wails 绑定对象。
type App struct {
	ctx      context.Context
	ctxReady chan struct{}

	mu             sync.Mutex
	dbInitMu       sync.Mutex
	audioOpMu      sync.Mutex
	captureOpMu    sync.Mutex
	hotkeyOpMu     sync.Mutex
	llmMu          sync.RWMutex
	settingsMu     sync.Mutex
	embedOpMu      sync.Mutex
	vecMu          sync.Mutex
	vecCache       map[int64][]float32
	vecAt          time.Time
	vecTimer       *time.Timer
	backupMu       sync.Mutex
	restoreMu      sync.Mutex
	trayMu         sync.Mutex
	trayLast       tray.State
	dbHealth       string
	quitOnce       sync.Once
	shutdown       chan struct{} // 关闭该通道通知后台循环退出（Quit 时 close）
	shutdownOnce   sync.Once
	reminderMu     sync.Mutex
	reminderSeen   map[string]string
	db             *sql.DB
	connectDB      func(string) (*sql.DB, error)
	// createBackup / replaceDB 是恢复流程的两个可注入点，测试用它确定性地
	// 制造「恢复前备份失败」和「替换数据库失败」，产品代码里是 backup.Create / os.Rename。
	createBackup func(*sql.DB, string, string) (backup.Result, error)
	replaceDB    func(oldPath, newPath string) error
	client         *llm.Client
	chat           *memory.ChatAgent
	ocrEngine      *ocr.Engine
	captureCancel  context.CancelFunc
	captureSeq     uint64
	captureStatus  CaptureStatus
	chatScanPage   int
	chatScanOpMu   sync.Mutex
	chatScanCancel context.CancelFunc
	hotkey         *hotkey.Hotkey
	hotkeyKey      string
	nightlyRunner  *schedule.Runner
	chatAutoRunner *schedule.Runner
	chatAutoMu     sync.Mutex
	feedRunner     *schedule.Runner
	feedMu         sync.Mutex
	hotMu          sync.Mutex
	windowMode     string
	wasMaximised   bool
	embedder       *embed.Manager
	recorder       asr.Recording
	audioStatus    AudioStatus
	// recentSpeech 保存最近若干条语音转写，用于成句纠错时携带上下文。
	recentSpeechMu sync.Mutex
	recentSpeech   []string
	initErr        string
	modelState     string
	modelErr       string
}

// Settings 持久化设置。
type Settings struct {
	NightlyEnabled  bool   `json:"nightly_enabled"`
	NightlyTime     string `json:"nightly_time"`
	ReminderEnabled bool   `json:"reminder_enabled"`
	ReminderMorning string `json:"reminder_morning"`
	ReminderEvening string `json:"reminder_evening"`
	PetX            int    `json:"pet_x,omitempty"`
	PetY            int    `json:"pet_y,omitempty"`
	TodoNotify      bool   `json:"todo_notify"`
	UpdateCheck     bool   `json:"update_check"`
	LastUpdateCheck string `json:"last_update_check"`
	SemanticSearch  bool   `json:"semantic_search"`
	Theme           string `json:"theme"`
	FeedEnabled     bool   `json:"feed_enabled"`
	FeedBriefTime   string `json:"feed_brief_time"`
	FeedDailyPush   bool   `json:"feed_daily_push"`
	FeedUseInterest bool   `json:"feed_use_interest"`
	// InterestTopics / BlockedTopics 是用户手写的关心/不关心主题词，
	// 与记忆库兴趣画像一起参与本地打分；不关心词命中会降分。
	InterestTopics   []string `json:"interest_topics"`
	BlockedTopics    []string `json:"blocked_topics"`
	HotEnabled       bool     `json:"hot_enabled"`
	HotIntervalHours int      `json:"hot_interval_hours"`
	// 存储清理策略：off / startup / daily / weekly；目标类别 logs、backups。
	CleanupPolicy  string   `json:"cleanup_policy"`
	CleanupTargets []string `json:"cleanup_targets"`
	CleanupLast    string   `json:"cleanup_last"`
	// 关闭 WebView2 硬件加速：省显存与 GPU 进程内存，低配/远程桌面可选。
	DisableGPU bool `json:"disable_gpu"`
	// Hotkey 是手动截图的全局快捷键，保存后即时重注册。
	Hotkey string `json:"hotkey"`
	// 聊天日报：每天定时分析指定的微信/QQ 会话并推送汇报。
	ChatAutoEnabled bool     `json:"chat_auto_enabled"`
	ChatAutoTime    string   `json:"chat_auto_time"`
	ChatAutoTargets []string `json:"chat_auto_targets"` // 每行一个：微信:名称 / QQ:名称 / 名称
	ChatAutoUseAI   bool     `json:"chat_auto_use_ai"`
	ChatAutoWrite   bool     `json:"chat_auto_write"`
	// SpeechCorrect 用最近上下文对语音转写做保守纠错（需已配置云端模型）。
	SpeechCorrect bool `json:"speech_correct"`
}

// NewApp 创建应用。
func NewApp() *App {
	return &App{
		ctxReady:      make(chan struct{}),
		connectDB:     store.Connect,
		createBackup:  backup.Create,
		replaceDB:     os.Rename,
		embedder:      embed.NewManager(),
		captureStatus: CaptureStatus{Backend: "local"},
		shutdown:      make(chan struct{}),
	}
}

// sleepOrStop 等待 d；若期间应用开始退出则返回 true，后台循环据此提前结束，
// 避免退出过程中后台任务继续访问已关闭的数据库。
func (a *App) sleepOrStop(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-a.shutdown:
		return true
	case <-t.C:
		return false
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	close(a.ctxReady)
	logging.Init(filepath.Join(config.RootDir(), "data", "app.log"))
	if n := privacy.CleanStaleDumps("amc-qqdump-", "amc-wxdump-"); n > 0 {
		logging.Info("已清理 %d 个陈旧的直连解密副本", n)
	}
	if err := a.init(); err != nil {
		a.initErr = err.Error()
		logging.Error("数据库初始化失败：%v", err)
	} else {
		logging.Info("应用启动，数据库 %s", config.DBPath())
		if !a.consumeCleanMarker() {
			safego.Go("db-health", a.checkDatabaseHealth)
		}
		a.startAutoBackup()
		safego.Go("cleanup-startup", func() { a.applyCleanupPolicy("startup") })
	}
	a.registerHotkey()
	a.startTray()
	safego.Go("reminders", a.reminderLoop)
	a.startScheduler()
	a.startFeedRunner()
	a.startHotRunner()
	a.startTodoReminderLoop()
	a.startUpdateCheck()
	a.startEmbedBackfill()
	safego.Go("models", a.ensureModels)
}

func (a *App) ensureModels() {
	a.mu.Lock()
	a.modelState = "extracting"
	a.mu.Unlock()

	err := modelassets.EnsureVoskModel()

	a.mu.Lock()
	if err != nil {
		a.modelState = "error"
		a.modelErr = err.Error()
	} else {
		a.modelState = "ready"
	}
	a.mu.Unlock()
	if err == nil {
		// 运行时（约 50MB 原生模块）改为首次录音/转写时再加载，
		// 避免不用语音的用户每次启动都常驻这份内存。
		logging.Info("语音模型就绪，运行时将在首次使用时加载")
	}
	if err != nil {
		a.mu.Lock()
		a.audioStatus.Error = err.Error()
		a.mu.Unlock()
		logging.Warn("语音模型不可用：%v", err)
	} else {
		logging.Info("语音模型就绪：%s", modelassets.VoskModelDir())
	}
	// 首启解压内嵌模型会临时占用几十 MB 堆，及时交还系统，避免常驻。
	debug.FreeOSMemory()
}

// ModelStatus 返回语音模型状态。
func (a *App) ModelStatus() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.modelState
	if state == "" {
		state = "unknown"
	}
	return map[string]any{
		"available": modelassets.ModelAvailable(),
		"embedded":  modelassets.Embedded(),
		"state":     state,
		"error":     a.modelErr,
		"dir":       modelassets.VoskModelDir(),
	}
}

// DownloadModel 下载并解压官方 Vosk 中文小模型。
func (a *App) DownloadModel() (bool, error) {
	if err := modelassets.DownloadVoskModel(nil); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) settingsPath() string {
	return filepath.Join(config.RootDir(), "data", "settings.json")
}

func normalizeTime(value, fallback string) string {
	hour, minute, ok := schedule.ParseTime(strings.TrimSpace(value))
	if !ok {
		return fallback
	}
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

func (a *App) loadSettings() Settings {
	s := Settings{NightlyEnabled: true, NightlyTime: "22:00", ReminderEnabled: true,
		ReminderMorning: "09:00", ReminderEvening: "20:00",
		TodoNotify: true, UpdateCheck: true, SemanticSearch: true, Theme: "system",
		FeedEnabled: false, FeedBriefTime: "08:30", FeedDailyPush: true, FeedUseInterest: true,
		HotEnabled: true, HotIntervalHours: 2,
		ChatAutoEnabled: false, ChatAutoTime: "09:00", ChatAutoUseAI: true, SpeechCorrect: true,
		CleanupPolicy: "off", CleanupTargets: []string{"logs", "backups"}, Hotkey: "Ctrl+Alt+E"}
	if data, err := os.ReadFile(a.settingsPath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	switch s.Theme {
	case "light", "dark", "system":
	default:
		s.Theme = "system"
	}
	s.NightlyTime = normalizeTime(s.NightlyTime, "22:00")
	s.ReminderMorning = normalizeTime(s.ReminderMorning, "09:00")
	s.ReminderEvening = normalizeTime(s.ReminderEvening, "20:00")
	s.FeedBriefTime = normalizeTime(s.FeedBriefTime, "08:30")
	s.ChatAutoTime = normalizeTime(s.ChatAutoTime, "09:00")
	_, _, hotkeyName, err := hotkey.Parse(s.Hotkey)
	if err != nil {
		hotkeyName = "Ctrl+Alt+E"
	}
	s.Hotkey = hotkeyName
	return s
}

// GetSettings 返回当前设置。
func (a *App) GetSettings() Settings { return a.loadSettings() }

// SaveSettings 保存设置并立即生效。
func (a *App) SaveSettings(s Settings) (Settings, error) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	s.NightlyTime = normalizeTime(s.NightlyTime, "22:00")
	s.ReminderMorning = normalizeTime(s.ReminderMorning, "09:00")
	s.ReminderEvening = normalizeTime(s.ReminderEvening, "20:00")
	s.FeedBriefTime = normalizeTime(s.FeedBriefTime, "08:30")
	s.ChatAutoTime = normalizeTime(s.ChatAutoTime, "09:00")
	if strings.TrimSpace(s.Hotkey) == "" {
		s.Hotkey = "Ctrl+Alt+E"
	}
	_, _, hotkeyName, err := hotkey.Parse(s.Hotkey)
	if err != nil {
		return s, fmt.Errorf("热键格式无效：%w", err)
	}
	s.Hotkey = hotkeyName
	if s.HotIntervalHours <= 0 {
		s.HotIntervalHours = 2
	}
	switch s.Theme {
	case "light", "dark", "system":
	default:
		s.Theme = "system"
	}
	if err := a.writeSettingsFile(s); err != nil {
		return s, err
	}
	hour, minute, _ := schedule.ParseTime(s.NightlyTime)
	if a.nightlyRunner != nil {
		a.nightlyRunner.Update(hour, minute, s.NightlyEnabled)
	}
	chatHour, chatMinute, _ := schedule.ParseTime(s.ChatAutoTime)
	if a.chatAutoRunner != nil {
		a.chatAutoRunner.Update(chatHour, chatMinute, s.ChatAutoEnabled)
	}
	a.updateFeedRunner(s)
	if a.ctx != nil {
		a.applyHotkey(s.Hotkey)
	}
	return a.loadSettings(), nil
}

// reminderLoop 在设定的时间点检查到期卡片并弹通知。
func (a *App) reminderLoop() {
	sent := map[string]bool{}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	fire := func(slot, hhmm string, now time.Time) {
		if strings.TrimSpace(hhmm) == "" {
			return
		}
		hour, minute, ok := schedule.ParseTime(hhmm)
		if !ok {
			return
		}
		target := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
		if now.Before(target) || now.Sub(target) > 30*time.Minute {
			return
		}
		key := now.Format("2006-01-02") + ":" + slot
		if sent[key] {
			return
		}
		sent[key] = true
		a.mu.Lock()
		db := a.db
		a.mu.Unlock()
		if db == nil {
			return
		}
		due, err := scheduler.SelectDue(db, now, 500)
		if err != nil || len(due) == 0 {
			return
		}
		a.notifyWith("review", "今天有记忆要复习", fmt.Sprintf("有 %d 张卡片到期，点托盘「桌宠模式」开始复习。", len(due)), "pet")
	}
	for {
		select {
		case <-a.shutdown:
			return
		case now := <-ticker.C:
			// 单轮 panic 不能让整个提醒循环停摆——停摆之后用户再也等不到
			// 下一次提醒，而且界面上没有任何迹象。
			safego.Run("reminder-tick", func() {
				s := a.loadSettings()
				if !s.ReminderEnabled {
					return
				}
				fire("morning", s.ReminderMorning, now)
				fire("evening", s.ReminderEvening, now)
			})
		}
	}
}

// writeSettingsFile 先写临时文件再原子替换，避免崩溃或并发写留下半个 JSON。
func (a *App) writeSettingsFile(s Settings) error {
	dir := filepath.Dir(a.settingsPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, a.settingsPath())
}

func (a *App) startScheduler() {
	s := a.loadSettings()
	hour, minute, _ := schedule.ParseTime(s.NightlyTime)
	a.nightlyRunner = schedule.New(hour, minute, s.NightlyEnabled)
	a.nightlyRunner.Start(func() {
		_, _ = a.RunNightly("", false)
	})
	chatHour, chatMinute, _ := schedule.ParseTime(s.ChatAutoTime)
	a.chatAutoRunner = schedule.New(chatHour, chatMinute, s.ChatAutoEnabled)
	a.chatAutoRunner.Start(func() {
		if _, err := a.RunChatAuto(); err != nil {
			logging.Warn("聊天日报失败：%v", err)
		}
	})
}

//go:embed build/windows/icon.ico
var trayIcon []byte

func (a *App) startTray() {
	tray.Start(trayIcon, tray.Handlers{
		Show: func() {
			if a.ctx == nil {
				return
			}
			runtime.WindowShow(a.ctx)
			runtime.WindowUnminimise(a.ctx)
			runtime.WindowSetAlwaysOnTop(a.ctx, false)
			runtime.WindowSetSize(a.ctx, 1100, 760)
		},
		Pet: func() {
			if a.ctx == nil {
				return
			}
			_ = a.SetWindowMode("pet")
			runtime.WindowShow(a.ctx)
		},
		Screenshot: func() {
			_, _ = a.ManualScreenshot()
		},
		Nightly: func() {
			a.runNightlyNotice()
		},
		ToggleCapture: a.toggleScreenCapture,
		ToggleAudio:   a.toggleAudioCapture,
		OpenLog: func() {
			path := filepath.Join(config.RootDir(), "data", "app.log")
			c := exec.Command("notepad.exe", path)
			c.Env = procenv.From(os.Environ())
			_ = c.Start()
		},
		Quit: func() {
			a.Quit()
		},
	})
	safego.Go("tray-ticker", func() {
		// 采集/录音切换时会主动刷新；这里只做兜底，10 秒足够更新最近采集时间。
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-a.shutdown:
				return
			case <-ticker.C:
				safego.Run("tray-tick", a.refreshTray)
			}
		}
	})
}

func (a *App) trayState() tray.State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return tray.State{
		ScreenOn:    a.captureStatus.Running,
		AudioOn:     a.recorder != nil,
		LastCapture: a.captureStatus.LastCaptured,
	}
}

func (a *App) refreshTray() {
	state := a.trayState()
	a.trayMu.Lock()
	changed := state != a.trayLast
	a.trayLast = state
	a.trayMu.Unlock()
	if changed {
		tray.Update(state)
	}
}

func (a *App) toggleScreenCapture() {
	if a.CaptureState().Running {
		_ = a.StopCapture()
		a.refreshTray()
		return
	}
	if _, err := a.StartCapture(CaptureOptions{Engine: "auto", Interval: 2}); err != nil {
		a.notifyWith("capture", "屏幕采集启动失败", err.Error(), "capture")
	}
	a.refreshTray()
}

func (a *App) toggleAudioCapture() {
	if a.AudioState().Running {
		_ = a.StopAudio()
		a.refreshTray()
		return
	}
	if _, err := a.StartAudio("", "microphone"); err != nil {
		a.notifyWith("audio", "录音启动失败", err.Error(), "capture")
	}
	a.refreshTray()
}

func (a *App) registerHotkey() {
	a.applyHotkey(a.loadSettings().Hotkey)
}

func (a *App) applyHotkey(value string) {
	modifiers, vk, normalized, parseErr := hotkey.Parse(value)
	a.hotkeyOpMu.Lock()
	defer a.hotkeyOpMu.Unlock()
	if a.shutdown != nil {
		select {
		case <-a.shutdown:
			return
		default:
		}
	}

	a.mu.Lock()
	if parseErr == nil && a.hotkey != nil && a.hotkeyKey == normalized {
		a.captureStatus.Hotkey = normalized
		a.captureStatus.HotkeyError = ""
		a.mu.Unlock()
		return
	}
	old := a.hotkey
	a.hotkey = nil
	a.hotkeyKey = normalized
	a.captureStatus.Hotkey = normalized
	a.captureStatus.HotkeyError = ""
	a.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	if parseErr != nil {
		a.mu.Lock()
		a.captureStatus.HotkeyError = "热键格式无效：" + parseErr.Error()
		a.mu.Unlock()
		return
	}

	h, err := hotkey.Start(1, modifiers, vk, func() {
		if _, err := a.ManualScreenshot(); err != nil {
			a.mu.Lock()
			a.captureStatus.Error = "热键截图失败：" + err.Error()
			a.mu.Unlock()
		}
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.captureStatus.HotkeyError = err.Error()
		logging.Warn("全局热键 %s 注册失败：%v", normalized, err)
		return
	}
	a.hotkey = h
	logging.Info("全局截图热键：%s", normalized)
}

func (a *App) stopHotkey() {
	a.hotkeyOpMu.Lock()
	defer a.hotkeyOpMu.Unlock()
	a.mu.Lock()
	h := a.hotkey
	a.hotkey = nil
	a.hotkeyKey = ""
	a.mu.Unlock()
	if h != nil {
		h.Stop()
	}
}

func (a *App) init() error {
	a.dbInitMu.Lock()
	defer a.dbInitMu.Unlock()
	return a.initLocked()
}

// initLocked 的调用方必须持有 dbInitMu；连接与幂等迁移全程串行，避免并发首请求重复打开数据库。
func (a *App) initLocked() error {
	config.LoadEnvWithBackup(config.RootDir())
	connect := a.connectDB
	if connect == nil {
		connect = store.Connect
	}
	db, err := connect(config.DBPath())
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.db = db
	a.initErr = ""
	a.mu.Unlock()
	a.rebuildLLM()
	return nil
}

func (a *App) rebuildLLM() {
	cfg, err := config.FromEnv()
	a.llmMu.Lock()
	defer a.llmMu.Unlock()
	if err != nil {
		a.client = nil
		a.chat = nil
		return
	}
	cfg.Timeout = config.AgentTimeout
	client := llm.New(cfg)
	client.SetUsageSink(a.recordLLMUsage)
	// 每日 token 硬上限：db 要在调用时再取（恢复/重开库会换句柄），所以用闭包。
	client.SetBudget(usage.BudgetFunc(func() error {
		a.mu.Lock()
		db := a.db
		a.mu.Unlock()
		return (&usage.Budget{DB: db, Limit: usage.LimitFromEnv()}).Check()
	}))
	a.client = client
	a.chat = memory.NewChatAgent(a.db, client.WithTask("chat"))
	a.chat.SetEmbeddings(a.queryVector, a.loadVectors)
}

// llmClient 返回当前云端客户端；可能在保存 key 时被替换。
func (a *App) llmClient() *llm.Client {
	a.llmMu.RLock()
	defer a.llmMu.RUnlock()
	return a.client
}

// chatAgent 返回当前记忆助手实例。
func (a *App) chatAgent() *memory.ChatAgent {
	a.llmMu.RLock()
	defer a.llmMu.RUnlock()
	return a.chat
}

// ===== 数据结构 =====

// Stats 概览统计。
type Stats struct {
	Nodes            int    `json:"nodes"`
	Active           int    `json:"active"`
	Due              int    `json:"due"`
	PendingSegments  int    `json:"pending_segments"`
	PendingDocuments int    `json:"pending_documents"`
	CardsToday       int    `json:"cards_today"`
	CardsTomorrow    int    `json:"cards_tomorrow"`
	HasLLM           bool   `json:"has_llm"`
	InitError        string `json:"init_error"`
	DBPath           string `json:"db_path"`
	Model            string `json:"model"`
}

// ConfigView 当前配置。
type ConfigView struct {
	DBPath       string   `json:"db_path"`
	Model        string   `json:"model"`
	BaseURL      string   `json:"base_url"`
	HasKey       bool     `json:"has_key"`
	OCR          ocr.Info `json:"ocr"`
	OCRReady     bool     `json:"ocr_ready"`
	OCRError     string   `json:"ocr_error"`
	EnginesDir   string   `json:"engines_dir"`
	WindowsReady bool     `json:"windows_ready"`
	OCRRecommend string   `json:"ocr_recommend"`
}

// IngestResponse 手动文本入库结果。
type IngestResponse struct {
	Masked  string                     `json:"masked"`
	Report  *graph.ConsolidationReport `json:"report"`
	Warning string                     `json:"warning"`
}

// CaptureStatus 采集状态。
type CaptureStatus struct {
	Running      bool   `json:"running"`
	Backend      string `json:"backend"`
	Engine       string `json:"engine"`
	Interval     int    `json:"interval"`
	LastStatus   string `json:"last_status"`
	LastText     string `json:"last_text"`
	LastSegment  int64  `json:"last_segment"`
	LastCaptured string `json:"last_captured"`
	Error        string `json:"error"`
	Hotkey       string `json:"hotkey"`
	HotkeyError  string `json:"hotkey_error"`
}

// CaptureOptions 启动采集参数。
type CaptureOptions struct {
	Engine    string `json:"engine"`
	EngineDir string `json:"engine_dir"`
	Interval  int    `json:"interval"`
	DryRun    bool   `json:"dry_run"`
	NoMkldnn  bool   `json:"no_mkldnn"`
}

// AudioStatus 录音状态。
type AudioStatus struct {
	Running     bool   `json:"running"`
	Available   bool   `json:"available"`
	LastText    string `json:"last_text"`
	LastSegment int64  `json:"last_segment"`
	Error       string `json:"error"`
}

// StartAudio 启动麦克风录音与 Vosk 实时转写。
func (a *App) StartAudio(modelPath, source string) (AudioStatus, error) {
	// 串行化界面、托盘和退出流程的启停，避免并发启动泄漏一个录音会话。
	a.audioOpMu.Lock()
	defer a.audioOpMu.Unlock()
	if err := a.ensureDB(); err != nil {
		return a.audioStatus, err
	}
	if strings.TrimSpace(modelPath) != "" && pathguard.IsSecretPath(modelPath) {
		return a.audioStatus, fmt.Errorf("拒绝使用敏感路径作为模型目录")
	}
	if !asr.Available() {
		return AudioStatus{Available: false, Error: asr.ErrUnavailable.Error()}, asr.ErrUnavailable
	}
	a.mu.Lock()
	if a.recorder != nil {
		status := a.audioStatus
		a.mu.Unlock()
		return status, nil
	}
	a.mu.Unlock()

	if modelPath == "" {
		modelPath = filepath.Join(config.RootDir(), "models", "vosk-model-small-cn-0.22")
	}
	if source == "" {
		source = "microphone"
	}
	rec, err := asr.StartRecordingSource(source, modelPath, func(kind, text string) {
		// 先用最近上下文做一次保守纠错（同音字/术语/标点），失败或不合理时保留原文。
		text = a.correctSpeech(text)
		result, err := capture.IngestCapturedText(a.db, text, kind,
			capture.IngestOptions{Dedup: true})
		a.mu.Lock()
		defer a.mu.Unlock()
		if err != nil {
			a.audioStatus.Error = err.Error()
			return
		}
		a.audioStatus.LastText = result.MaskedText
		a.audioStatus.LastSegment = result.SegmentID
	})
	if err != nil {
		return AudioStatus{Available: true, Error: err.Error()}, err
	}
	a.mu.Lock()
	a.recorder = rec
	a.audioStatus = AudioStatus{Running: true, Available: true}
	a.mu.Unlock()
	a.refreshTray()
	return a.audioStatus, nil
}

// correctSpeech 用最近若干句做保守成句纠错；未配置模型时原样返回。
// 同时把结果记入上下文窗口，供下一句纠错参考。
func (a *App) correctSpeech(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return text
	}
	a.recentSpeechMu.Lock()
	history := append([]string(nil), a.recentSpeech...)
	a.recentSpeechMu.Unlock()

	out := text
	if a.loadSettings().SpeechCorrect {
		if client := a.llmClient(); client != nil && a.ctx != nil {
			safeHist := make([]string, len(history))
			for i, h := range history {
				safeHist[i] = a.redactForCloud(h)
			}
			safeText := a.redactForCloud(text)
			ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
			out = transcript.Guard(ctx, client.WithTask("asr_correct"), safeHist, safeText, transcript.Options{})
			cancel()
		}
	}

	a.recentSpeechMu.Lock()
	a.recentSpeech = append(a.recentSpeech, out)
	if len(a.recentSpeech) > 8 {
		a.recentSpeech = a.recentSpeech[len(a.recentSpeech)-8:]
	}
	a.recentSpeechMu.Unlock()
	return out
}

// StopAudio 停止录音。
func (a *App) StopAudio() AudioStatus {
	a.audioOpMu.Lock()
	defer a.audioOpMu.Unlock()
	a.mu.Lock()
	rec := a.recorder
	a.recorder = nil
	a.audioStatus.Running = false
	a.mu.Unlock()
	if rec != nil {
		rec.Stop()
	}
	a.refreshTray()
	return a.audioStatus
}

// AudioState 返回录音状态。
func (a *App) AudioState() AudioStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	status := a.audioStatus
	status.Available = asr.Available()
	return status
}

// NodeEditRequest 节点编辑请求；nil 字段不修改。
type NodeEditRequest struct {
	ID         int64    `json:"id"`
	Title      *string  `json:"title"`
	Content    *string  `json:"content"`
	Type       *string  `json:"type"`
	Importance *float64 `json:"importance"`
	Status     *string  `json:"status"`
	Summary    *string  `json:"summary"`
	DueAt      *string  `json:"due_at"`
}

// SaveKeyRequest API Key 保存请求。
type SaveKeyRequest struct {
	Key     string `json:"key"`
	Model   string `json:"model"`
	BaseURL string `json:"base_url"`
}

func (a *App) ensureDB() error {
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	if db != nil {
		return nil
	}
	a.dbInitMu.Lock()
	defer a.dbInitMu.Unlock()
	// 等待另一个首次请求完成迁移后再次检查，不能重复覆盖并泄漏旧连接。
	a.mu.Lock()
	db = a.db
	a.mu.Unlock()
	if db != nil {
		return nil
	}
	return a.initLocked()
}

func today() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func parseDate(v string) (time.Time, error) {
	if strings.TrimSpace(v) == "" {
		return today(), nil
	}
	return time.Parse("2006-01-02", v)
}

// ===== 概览 =====

// GetStats 返回概览统计。
func (a *App) GetStats() (Stats, error) {
	if err := a.ensureDB(); err != nil {
		return Stats{}, err
	}
	client := a.llmClient()
	stats := Stats{DBPath: config.DBPath(), HasLLM: client != nil, InitError: a.initErr}
	if client != nil {
		stats.Model = client.Config.Model
	}
	count := func(query string, args ...any) int {
		var n int
		_ = a.db.QueryRow(query, args...).Scan(&n)
		return n
	}
	stats.Nodes = count("SELECT COUNT(*) FROM node")
	stats.Active = count("SELECT COUNT(*) FROM node WHERE status='active' AND type!='day'")
	stats.Due = count("SELECT COUNT(*) FROM node WHERE status='active' AND due_at IS NOT NULL AND due_at<=? AND type NOT IN ('day','todo')", today().Format("2006-01-02"))
	stats.PendingSegments = count("SELECT COUNT(*) FROM segment WHERE processed=0")
	stats.PendingDocuments = count("SELECT COUNT(*) FROM document WHERE status='pending' AND archived=0")
	stats.CardsToday = count("SELECT COUNT(*) FROM daily_card WHERE review_date=?", today().Format("2006-01-02"))
	stats.CardsTomorrow = count("SELECT COUNT(*) FROM daily_card WHERE review_date=?", today().AddDate(0, 0, 1).Format("2006-01-02"))
	return stats, nil
}

// GetConfig 返回配置。
func (a *App) GetConfig() (ConfigView, error) {
	view := ConfigView{DBPath: config.DBPath()}
	cfg, err := config.FromEnv()
	if err == nil {
		view.HasKey = true
		view.Model = cfg.Model
		view.BaseURL = cfg.BaseURL
	}
	view.EnginesDir = ocr.EnginesDir()
	view.WindowsReady = ocr.WindowsAvailable()
	if info, err := ocr.Check("auto", ""); err == nil {
		view.OCR = info
		view.OCRReady = true
		view.OCRRecommend = info.Engine
	} else {
		view.OCRError = err.Error()
		if view.WindowsReady {
			view.OCRRecommend = "windows"
		}
	}
	return view, nil
}

// SaveAPIKey 更新 .env 并重建客户端。
// 只覆盖调用方明确提供的字段：Model/BaseURL 为空时保留原值，Key 为空时保留原 key。
func (a *App) SaveAPIKey(req SaveKeyRequest) (bool, error) {
	path := filepath.Join(config.RootDir(), ".env")
	key := strings.TrimSpace(req.Key)
	model := strings.TrimSpace(req.Model)
	baseURL := strings.TrimSpace(req.BaseURL)

	existing := map[string]string{}
	var others []string
	if data, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			parts := strings.SplitN(trimmed, "=", 2)
			switch parts[0] {
			case "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "DEEPSEEK_MODEL", "ANTHROPIC_BASE_URL":
				if len(parts) == 2 {
					existing[parts[0]] = parts[1]
				}
			default:
				others = append(others, line)
			}
		}
	}
	keyProvided := strings.TrimSpace(req.Key) != ""
	if key == "" {
		// 已有的 key 可能已经加密存在 DPAPI 里，而不是 .env
		if tok, ok, _ := secret.Load(config.SecretPath()); ok {
			key = strings.TrimSpace(tok)
		}
	}
	if key == "" {
		key = existing["ANTHROPIC_AUTH_TOKEN"]
		if key == "" {
			key = existing["ANTHROPIC_API_KEY"]
		}
	}
	if key == "" {
		return false, fmt.Errorf("API key 不能为空")
	}
	if model == "" {
		model = existing["DEEPSEEK_MODEL"]
	}
	prevBase := strings.TrimSpace(existing["ANTHROPIC_BASE_URL"])
	if baseURL == "" {
		baseURL = prevBase
	}
	// 安全：服务地址必须 https（或本地/显式豁免），且不允许 userinfo 等伪装形态。
	if err := config.ValidateBaseURL(baseURL); err != nil {
		return false, fmt.Errorf("服务地址 %q 不可用：%w", config.HostOf(baseURL), err)
	}
	// 安全：换主机时必须重新输入 key——否则一次改了地址就能把旧 key 带去新主机。
	if !keyProvided && prevBase != "" && baseURL != "" && !config.SameBaseHost(prevBase, baseURL) {
		return false, fmt.Errorf(
			"服务地址的主机已从 %q 变更为 %q：换主机时必须重新输入 API Key（防止已保存的 key 被带去其它服务器）",
			config.HostOf(prevBase), config.HostOf(baseURL))
	}

	// 优先把 key 加密存到 DPAPI；失败才回落到明文 .env
	encrypted := secret.Save(config.SecretPath(), key) == nil
	lines := append([]string{}, others...)
	if !encrypted {
		logging.Warn("DPAPI 不可用，API key 只能明文写入 .env（请检查系统环境）")
		lines = append(lines, "ANTHROPIC_AUTH_TOKEN="+key)
	}
	if model != "" {
		lines = append(lines, "DEEPSEEK_MODEL="+model)
	}
	if baseURL != "" {
		lines = append(lines, "ANTHROPIC_BASE_URL="+baseURL)
	}

	// 覆盖前留一份备份，误改可恢复；备份必须经 DPAPI 加密，不能落明文 .env.bak。
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		a.backupEnvEncrypted(data)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return false, err
	}
	// 用户级备份：即使安装目录被清空，重装后也能自动恢复配置。
	config.SaveEnvBackup(config.RootDir())

	_ = os.Setenv("ANTHROPIC_AUTH_TOKEN", key)
	if model != "" {
		_ = os.Setenv("DEEPSEEK_MODEL", model)
	}
	if baseURL != "" {
		_ = os.Setenv("ANTHROPIC_BASE_URL", baseURL)
	}
	a.rebuildLLM()
	return true, nil
}

// ===== API Key 的存储方式 =====

// keyStorageView 描述 key 当前存在哪里。
type keyStorageView struct {
	Encrypted   bool   `json:"encrypted"`
	Path        string `json:"path"`
	EnvHasToken bool   `json:"env_has_token"`
}

func (a *App) keyStorage() keyStorageView {
	view := keyStorageView{Path: config.SecretPath(), Encrypted: secret.Exists(config.SecretPath())}
	data, err := os.ReadFile(filepath.Join(config.RootDir(), ".env"))
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "ANTHROPIC_AUTH_TOKEN=") || strings.HasPrefix(trimmed, "ANTHROPIC_API_KEY=") {
				if strings.TrimSpace(trimmed[strings.Index(trimmed, "=")+1:]) != "" {
					view.EnvHasToken = true
				}
			}
		}
	}
	return view
}

// GetKeyStorage 返回 key 的存储状态。
func (a *App) GetKeyStorage() keyStorageView { return a.keyStorage() }

// BackupEnvEncryptedPath 是 .env 的加密备份（DPAPI，当前用户作用域）。
func backupEnvEncryptedPath() string {
	return filepath.Join(config.RootDir(), "data", "env.bak.bin")
}

// backupEnvEncrypted 把旧 .env 内容加密备份，并清掉历史明文 .env.bak。
// 明文备份等于在磁盘上又留一份 API key，加密存储就白做了。
func (a *App) backupEnvEncrypted(old []byte) {
	if len(old) == 0 {
		return
	}
	if err := secret.Save(backupEnvEncryptedPath(), string(old)); err != nil {
		logging.Warn("备份 .env 失败（已跳过，不影响本次保存）：%v", err)
	}
	removePlaintextEnvBackup()
}

// removePlaintextEnvBackup 删除历史版本留下的明文 .env.bak。
func removePlaintextEnvBackup() {
	for _, p := range []string{
		filepath.Join(config.RootDir(), ".env.bak"),
		filepath.Join(config.RootDir(), ".env.bak.old"),
	} {
		if err := os.Remove(p); err == nil {
			logging.Info("已删除明文 .env 备份：%s", p)
		}
	}
}

// ProtectKeyStorage 把 .env 里的明文 key 迁移到 DPAPI 加密文件。
func (a *App) ProtectKeyStorage() (keyStorageView, error) {
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_AUTH_TOKEN"))
	if key == "" {
		key = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	}
	if key == "" {
		return a.keyStorage(), fmt.Errorf("没有可迁移的 API key，请先保存 key")
	}
	if err := secret.Save(config.SecretPath(), key); err != nil {
		return a.keyStorage(), err
	}
	path := filepath.Join(config.RootDir(), ".env")
	if data, err := os.ReadFile(path); err == nil {
		var keep []string
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "ANTHROPIC_AUTH_TOKEN=") || strings.HasPrefix(trimmed, "ANTHROPIC_API_KEY=") {
				continue
			}
			keep = append(keep, line)
		}
		if err := os.WriteFile(path, []byte(strings.TrimRight(strings.Join(keep, "\n"), "\n")+"\n"), 0o600); err != nil {
			return a.keyStorage(), err
		}
	}
	_ = os.Setenv("ANTHROPIC_AUTH_TOKEN", key)
	// 迁移成功说明 key 已在 DPAPI 里；旧备份（明文 .env.bak 或含明文 token 的加密备份）
	// 都是多余的攻击面，一并清掉。
	removePlaintextEnvBackup()
	_ = secret.Remove(backupEnvEncryptedPath())
	logging.Info("API key 已迁移到 DPAPI 加密存储")
	return a.keyStorage(), nil
}

// RemoveEncryptedKey 删除 DPAPI 加密文件（key 仍可能在 .env 中）。
func (a *App) RemoveEncryptedKey() (keyStorageView, error) {
	if err := secret.Remove(config.SecretPath()); err != nil {
		return a.keyStorage(), err
	}
	logging.Info("DPAPI 加密的 API key 已删除")
	return a.keyStorage(), nil
}

// ===== 整合报告 =====

// reportsView 是报告列表与汇总。
type reportsView struct {
	Rows  []memory.ReportRow `json:"rows"`
	Stats memory.ReportStats `json:"stats"`
}

// ConsolidationReports 返回最近的夜间整合报告。
func (a *App) ConsolidationReports(limit int) (reportsView, error) {
	if err := a.ensureDB(); err != nil {
		return reportsView{}, err
	}
	rows, err := memory.ListReports(a.db, limit)
	if err != nil {
		return reportsView{}, err
	}
	return reportsView{Rows: rows, Stats: memory.SummarizeReports(rows)}, nil
}

// ===== 记忆库 =====

// ListNodes 列出节点。
func (a *App) ListNodes() ([]memory.NodeView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.ListNodes(a.db)
}

// RecentNodes 返回最近更新的活跃节点，供概览页轻量展示。
func (a *App) RecentNodes(limit int) ([]memory.NodeView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.RecentNodes(a.db, limit)
}

// SearchNodes 按相关度检索记忆库（BM25）。
func (a *App) SearchNodes(query string, limit int) ([]memory.NodeView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.SearchNodesWithVectors(a.db, query, limit, a.loadVectors(), a.queryVector(query))
}

// GetNode 节点详情。
func (a *App) GetNode(id int64) (*memory.NodeDetailView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.Detail(a.db, id)
}

// UpdateNode 直接编辑节点。
func (a *App) UpdateNode(req NodeEditRequest) (memory.NodeEditResult, error) {
	if err := a.ensureDB(); err != nil {
		return memory.NodeEditResult{}, err
	}
	return memory.UpdateNode(a.db, req.ID, memory.UpdateOptions{
		Title: req.Title, Content: req.Content, NodeType: req.Type,
		Importance: req.Importance, Status: req.Status, Summary: req.Summary,
		DueAt: req.DueAt, Today: today(),
	})
}

// EditNodeWithLLM 让 LLM 改写节点。
func (a *App) EditNodeWithLLM(id int64, instruction string) (memory.NodeEditResult, error) {
	if err := a.ensureDB(); err != nil {
		return memory.NodeEditResult{}, err
	}
	client := a.llmClient()
	if client == nil {
		return memory.NodeEditResult{}, fmt.Errorf("未配置 API key，无法使用 AI 改写")
	}
	return memory.EditWithLLM(a.db, client.WithTask("edit"), id, instruction, nil, today())
}

// DeleteNode 删除节点。
func (a *App) DeleteNode(id int64) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	ok, err := scheduler.DeleteNode(a.db, id)
	memory.InvalidateSearchCache()
	return ok, err
}

// SetImportance 设置重要度（very_high/high/normal/low）。
func (a *App) SetImportance(id int64, level string) (scheduler.ImportanceResult, error) {
	if err := a.ensureDB(); err != nil {
		return scheduler.ImportanceResult{}, err
	}
	values := map[string]float64{"very_high": 1.0, "high": 0.8, "normal": 0.5, "low": 0.2}
	value, ok := values[level]
	if !ok {
		return scheduler.ImportanceResult{}, fmt.Errorf("未知重要度：%s", level)
	}
	return scheduler.SetNodeImportance(a.db, id, value, today())
}

// ===== 复习 =====

// TodayQueue 今日卡片。
func (a *App) TodayQueue() ([]scheduler.Card, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return scheduler.GetTodayQueue(a.db, a.llmClient().WithTask("review"), today(), scheduler.DefaultDailyLimit, true)
}

// SubmitFeedback 提交反馈。
func (a *App) SubmitFeedback(nodeID int64, cardType, feedback string) (scheduler.ReviewResult, error) {
	if err := a.ensureDB(); err != nil {
		return scheduler.ReviewResult{}, err
	}
	return scheduler.SubmitFeedback(a.db, nodeID, cardType, feedback, today())
}

// ===== 采集与导入 =====

// IngestText 手动文本入库并立即整合。
func (a *App) IngestText(text, dateStr string, names []string) (IngestResponse, error) {
	if err := a.ensureDB(); err != nil {
		return IngestResponse{}, err
	}
	date, err := parseDate(dateStr)
	if err != nil {
		return IngestResponse{}, err
	}
	existing, persons, err := loadPlaceholders(a.db)
	if err != nil {
		return IngestResponse{}, err
	}
	known := append([]string{}, names...)
	known = append(known, persons...)
	// 手动输入与屏幕采集口径一致：先整行丢弃密码/密钥/卡号，再做占位符脱敏。
	// 否则 “password: xxx” 这类行会以明文进入 segment.text_masked，随后被夜间整合
	// 作为 SegmentPayload.Text 发往云端 LLM，违背“云端只收脱敏文本”的承诺。
	filtered, dropped := privacy.DropSensitiveLines(text)
	if dropped > 0 {
		logging.Info("手动输入已丢弃 %d 行疑似密码/密钥/卡号内容", dropped)
	}
	masked, newMap := maskAndSave(a.db, filtered, known, existing)

	ts := time.Now().Format("2006-01-02T15:04:05")
	if !strings.HasPrefix(ts, date.Format("2006-01-02")) {
		ts = date.Format("2006-01-02") + "T" + time.Now().Format("15:04:05")
	}
	if _, err := a.db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES (?, ?, ?, 'manual')",
		ts, ts, masked); err != nil {
		return IngestResponse{}, err
	}
	_ = newMap

	resp := IngestResponse{Masked: masked}
	client := a.llmClient()
	if client == nil {
		resp.Warning = "未配置 API key：文本已入库，夜间任务可稍后整合"
		return resp, nil
	}
	report, err := pipeline.ConsolidateDay(a.db, client.WithTask("ingest"), date.Format("2006-01-02"), 1)
	memory.InvalidateSearchCache()
	if err != nil {
		resp.Warning = "整合失败：" + err.Error()
		return resp, nil
	}
	resp.Report = &report
	return resp, nil
}

// loadPlaceholders 读取占位符表（真实值在库里是 DPAPI 密文，由 phmap 统一解密）。
func loadPlaceholders(db *sql.DB) (map[string]string, []string, error) {
	return phmap.Load(db)
}

func maskAndSave(db *sql.DB, text string, known []string, existing map[string]string) (string, map[string]string) {
	masked, newMap := maskText(text, known, existing)
	if len(newMap) > 0 {
		// 旧实现用 `_, _ =` 把写入失败整个吞掉：映射没落库，同一个真实值下次会拿到
		// 另一个编号，库里的记忆就对不上了。脱敏后的文本本身是安全的，所以这里只告警。
		if err := phmap.Save(db, newMap); err != nil {
			logging.Warn("占位符映射写入失败（%v）；本次文本仍已脱敏，但该真实值下次可能拿到新编号", err)
		}
	}
	return masked, newMap
}

// PickDocument 打开文件选择器。
func (a *App) PickDocument() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择要导入的文档",
		Filters: []runtime.FileFilter{
			{DisplayName: "文档", Pattern: "*.pdf;*.docx;*.txt;*.md"},
		},
	})
}

// ImportDocument 导入文档。
func (a *App) ImportDocument(path, dateStr string, deferIt, force bool) (importdoc.Report, error) {
	if err := a.ensureDB(); err != nil {
		return importdoc.Report{}, err
	}
	if pathguard.IsSensitiveImportPath(path) {
		return importdoc.Report{}, fmt.Errorf("出于安全，拒绝导入该路径（疑似密钥/系统敏感文件）")
	}
	client := a.llmClient()
	if client == nil {
		return importdoc.Report{}, fmt.Errorf("未配置 API key，无法导入并整合文档")
	}
	date, err := parseDate(dateStr)
	if err != nil {
		return importdoc.Report{}, err
	}
	report, err := importdoc.Import(a.db, client.WithTask("import"), importdoc.Options{
		Path: path, DateStr: date.Format("2006-01-02"), Defer: deferIt, Force: force,
	})
	memory.InvalidateSearchCache()
	return report, err
}

// RunNightly 执行夜间任务。
func (a *App) RunNightly(dateStr string, offline bool) (nightly.Report, error) {
	return a.runNightlyMode(dateStr, offline, "agentic")
}

// RunNightlyLegacy 使用旧的两步整合。
func (a *App) RunNightlyLegacy(dateStr string, offline bool) (nightly.Report, error) {
	return a.runNightlyMode(dateStr, offline, "legacy")
}

// nightlyMu 串行化夜间整合，防止托盘/GUI/前端多入口并发导致的重复节点与重复烧钱（N-15）。
var nightlyMu sync.Mutex

func (a *App) runNightlyMode(dateStr string, offline bool, mode string) (nightly.Report, error) {
	if !nightlyMu.TryLock() {
		return nightly.Report{}, fmt.Errorf("夜间整合已在进行中，请稍后再试")
	}
	defer nightlyMu.Unlock()
	if err := a.ensureDB(); err != nil {
		return nightly.Report{}, err
	}
	date, err := parseDate(dateStr)
	if err != nil {
		return nightly.Report{}, err
	}
	var client *llm.Client
	if !offline {
		client = a.llmClient().WithTask("nightly")
	}
	report, err := nightly.Run(a.db, client, date, scheduler.DefaultDailyLimit, mode)
	memory.InvalidateSearchCache()
	return report, err
}

// ===== 对话 =====

// Chat 记忆助手提问。
func (a *App) Chat(question string) (memory.ChatResult, error) {
	if err := a.ensureDB(); err != nil {
		return memory.ChatResult{}, err
	}
	client := a.llmClient()
	if client == nil {
		return memory.ChatResult{}, fmt.Errorf("未配置 API key，记忆助手不可用")
	}
	agent := a.chatAgent()
	if agent == nil {
		a.llmMu.Lock()
		if a.chat == nil {
			a.chat = memory.NewChatAgent(a.db, client.WithTask("chat"))
			a.chat.SetEmbeddings(a.queryVector, a.loadVectors)
		}
		agent = a.chat
		a.llmMu.Unlock()
	}
	return agent.Ask(question)
}

// ResetChat 清空对话历史。
func (a *App) ResetChat() {
	if agent := a.chatAgent(); agent != nil {
		agent.Reset()
	}
}

// ApplyProposal 应用记忆助手提出的修改/删除。
//
// 提议内容（标题/正文/理由）来自模型，属于不可信数据；这里再用本地库复核目标，
// 只有「确实存在且处于 active」的节点才允许写入，避免把已删除/归档的节点当靶子。
func (a *App) ApplyProposal(p memory.Proposal) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	if p.NodeID <= 0 {
		return false, fmt.Errorf("提议缺少有效的目标节点")
	}
	var status string
	err := a.db.QueryRow(`SELECT status FROM node WHERE id=?`, p.NodeID).Scan(&status)
	if err == sql.ErrNoRows {
		return false, fmt.Errorf("目标记忆 #%d 不存在（可能已被删除），提议已失效", p.NodeID)
	}
	if err != nil {
		return false, err
	}
	if status != "active" {
		return false, fmt.Errorf("目标记忆 #%d 当前状态为 %s，不能修改", p.NodeID, status)
	}
	switch p.Action {
	case "delete":
		// 先留快照：ArchiveNode 是软归档，但聊天路径此前不写 node_history，
		// 改错了没有任何回退依据（夜间整合那条路径一直有）。
		graph.SnapshotNodeHistory(a.db, p.NodeID, "proposal_delete")
		ok, err := memory.ArchiveNode(a.db, p.NodeID, time.Now())
		if err != nil {
			return false, err
		}
		// ArchiveNode 对 day 节点返回 (false, nil)——不能当成功报上去，
		// 否则前端会提示"已删除该记忆"而库里什么都没变。
		// （已归档的节点在上面 status != 'active' 那道检查就被挡住了。）
		if !ok {
			return false, fmt.Errorf("目标记忆 #%d 是每日卡片（day 节点），不能删除，提议未生效", p.NodeID)
		}
		return true, nil
	case "update":
		if p.Title == "" && p.Content == "" && p.Summary == "" && p.Importance == nil {
			return false, fmt.Errorf("提议没有给出任何要修改的字段，未生效")
		}
		graph.SnapshotNodeHistory(a.db, p.NodeID, "proposal_update")
		opt := memory.UpdateOptions{Today: today()}
		if p.Title != "" {
			opt.Title = &p.Title
		}
		if p.Content != "" {
			opt.Content = &p.Content
		}
		if p.Summary != "" {
			opt.Summary = &p.Summary
		}
		if p.Importance != nil {
			opt.Importance = p.Importance
		}
		res, err := memory.UpdateNode(a.db, p.NodeID, opt)
		if err != nil {
			return false, err
		}
		// 模型给出的内容可能和库里一模一样：这时什么都没写进去，
		// 同样不能报成功（旧实现直接 return err == nil）。
		if !res.Changed {
			return false, fmt.Errorf("提议的内容与现有记忆一致，没有可写入的修改")
		}
		return true, nil
	default:
		return false, fmt.Errorf("未知提议动作：%s", p.Action)
	}
}

// ===== 屏幕采集 =====

// resolveScreenEngine 把用户选择的引擎名解析成实际后端。
//
// 发布版（便携版/安装包）不捆绑 Rapid/Paddle：auto 必须先回退到 Windows 系统 OCR，
// 否则手动截图、热键截图与托盘启动都会直接报“没有可用的本地 OCR 引擎”。
func resolveScreenEngine(requested string) (engine, dir string, err error) {
	name := strings.TrimSpace(requested)
	switch name {
	case "windows", "umi":
		return name, "", nil
	case "paddle", "rapid":
		resolved, resolvedDir, rerr := ocr.ResolveEngineDir(name, "")
		if rerr != nil {
			return "", "", rerr
		}
		return resolved, resolvedDir, nil
	case "", "auto":
		return ocr.ResolveAuto()
	}
	return "", "", fmt.Errorf("未知的 OCR 引擎 %q：可选 auto/paddle/rapid/windows/umi", requested)
}

// newScreenEngine 按解析结果构造对应后端。
func newScreenEngine(engineName, dir string, noMkldnn bool) (interface {
	RecognizePNG([]byte) (string, error)
}, *ocr.Engine, error) {
	switch engineName {
	case "windows":
		return ocr.NewWindows(), nil, nil
	case "umi":
		return ocr.NewUmi(""), nil, nil
	}
	local := ocr.New(engineName, dir, !noMkldnn, 0)
	if engineName == "paddle" {
		local.Mkldnn = !noMkldnn
	}
	if err := local.Start(); err != nil {
		return nil, nil, err
	}
	return local, local, nil
}

// StartCapture 启动屏幕采集。
func (a *App) StartCapture(opt CaptureOptions) (CaptureStatus, error) {
	if err := a.ensureDB(); err != nil {
		return a.CaptureState(), err
	}
	// 引擎启动可能耗时数秒，用独立操作锁防止重复启动，状态锁只保护短时读写。
	a.captureOpMu.Lock()
	defer a.captureOpMu.Unlock()
	a.mu.Lock()
	if a.captureCancel != nil {
		status := a.captureStatus
		a.mu.Unlock()
		return status, nil
	}
	a.mu.Unlock()

	engineName, dir, err := resolveScreenEngine(opt.Engine)
	if err != nil {
		return a.CaptureState(), err
	}
	engine, localEngine, err := newScreenEngine(engineName, dir, opt.NoMkldnn)
	if err != nil {
		return a.CaptureState(), err
	}
	interval := opt.Interval
	if interval <= 0 {
		interval = 2
	}
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	reader := &capture.Reader{
		DB: db, OCREngine: engine,
		Exclusions: capture.LoadExclusions("", nil, nil),
		DryRun:     opt.DryRun, Interval: time.Duration(interval) * time.Second,
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.captureSeq++
	seq := a.captureSeq
	a.captureCancel = cancel
	a.ocrEngine = localEngine
	a.captureStatus = CaptureStatus{
		Running: true, Backend: engineName, Engine: engineName, Interval: interval,
	}
	status := a.captureStatus
	a.mu.Unlock()
	tray.SetTooltip("AI 记忆增强伙伴 · 正在采集（" + status.Backend + "）")
	safego.Go("tray", a.refreshTray)
	safego.Go("capture", func() {
		_ = reader.Run(ctx, func(status string, result *capture.IngestResult) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if seq != a.captureSeq {
				return
			}
			a.captureStatus.LastStatus = status
			a.captureStatus.LastCaptured = time.Now().Format("15:04:05")
			if result != nil {
				a.captureStatus.LastText = result.MaskedText
				a.captureStatus.LastSegment = result.SegmentID
				if result.Action != "written" && result.Action != "dry_run" {
					a.captureStatus.Error = result.Reason
				} else {
					a.captureStatus.Error = ""
				}
			}
		})
		a.finishCapture(seq)
	})
	return status, nil
}

func (a *App) finishCapture(seq uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if seq == a.captureSeq {
		a.captureStatus.Running = false
	}
}

// StopCapture 停止屏幕采集。
func (a *App) StopCapture() CaptureStatus {
	a.captureOpMu.Lock()
	defer a.captureOpMu.Unlock()
	a.mu.Lock()
	a.captureSeq++ // 使旧采集循环的迟到回调失效，不能覆盖下一次启动的状态
	cancel := a.captureCancel
	engine := a.ocrEngine
	a.captureCancel = nil
	a.ocrEngine = nil
	a.captureStatus.Running = false
	status := a.captureStatus
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if engine != nil {
		// Close 可能等待正在执行的 OCR；不能同时卡住所有状态查询。
		engine.Close()
	}
	tray.SetTooltip("AI 记忆增强伙伴 · 采集已暂停")
	safego.Go("tray", a.refreshTray)
	return status
}

// CaptureState 返回采集状态。
func (a *App) CaptureState() CaptureStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.captureStatus
}

// ManualScreenshot 手动截取一次前台窗口。
//
// 与 StartCapture 共用同一套引擎解析：没有本地引擎时回退 Windows 系统 OCR，
// 否则便携版点「手动截图」或按热键都会直接失败。
func (a *App) ManualScreenshot() (capture.IngestResult, error) {
	if err := a.ensureDB(); err != nil {
		return capture.IngestResult{}, err
	}
	a.captureOpMu.Lock()
	defer a.captureOpMu.Unlock()
	a.mu.Lock()
	running := a.ocrEngine
	a.mu.Unlock()

	var engine interface {
		RecognizePNG([]byte) (string, error)
	}
	if running != nil {
		engine = running
	} else {
		engineName, dir, err := resolveScreenEngine("auto")
		if err != nil {
			return capture.IngestResult{}, err
		}
		created, localEngine, err := newScreenEngine(engineName, dir, false)
		if err != nil {
			return capture.IngestResult{}, err
		}
		engine = created
		if localEngine != nil {
			defer localEngine.Close()
		}
	}
	reader := &capture.Reader{
		DB: a.db, OCREngine: engine,
		Exclusions: capture.LoadExclusions("", nil, nil),
		DryRun:     false,
	}
	status, result := reader.CaptureOnce()
	if result == nil {
		return statusResult(status), nil
	}
	return *result, nil
}

// statusResult 把「动作码: 详情」拆成稳定的动作码与可读原因；
// 前端与测试只依赖动作码，不必解析错误详情。
func statusResult(status string) capture.IngestResult {
	action := status
	for _, prefix := range []string{"excluded", "capture-failed", "ocr-failed", "hash-failed", "ingest-failed"} {
		if strings.HasPrefix(status, prefix+": ") {
			action = prefix
			break
		}
	}
	return capture.IngestResult{Action: action, Reason: statusReason(status)}
}

// statusReason 把采集状态码翻译成用户可读的原因，避免界面只显示英文状态码。
func statusReason(status string) string {
	switch status {
	case "no-window":
		return "没有可读取的前台窗口"
	case "self-window":
		return "前台是本应用自己；请先切换到要记录的窗口，再按 Ctrl+Alt+E 或点托盘截图"
	case "minimized":
		return "当前窗口已最小化"
	case "no-text":
		return "窗口里没有识别到文字"
	case "unchanged":
		return "画面与上次相同，已跳过"
	}
	if reason, ok := strings.CutPrefix(status, "excluded: "); ok {
		return "已按排除规则跳过（" + reason + "）"
	}
	if reason, ok := strings.CutPrefix(status, "capture-failed: "); ok {
		return "截图失败：" + reason
	}
	if reason, ok := strings.CutPrefix(status, "ocr-failed: "); ok {
		return "OCR 失败：" + reason
	}
	if reason, ok := strings.CutPrefix(status, "hash-failed: "); ok {
		return "画面比对失败：" + reason
	}
	if reason, ok := strings.CutPrefix(status, "ingest-failed: "); ok {
		return "入库失败：" + reason
	}
	return status
}

// CheckOCR 检查本地 OCR 引擎。
//
// 传 auto 时按实际可用性回退：本地引擎缺失但系统 OCR 可用，就报告 windows，
// 让界面显示的后端和真正会用的后端一致。
func (a *App) CheckOCR(engineName, dir string) (ocr.Info, error) {
	if engineName == "umi" {
		return ocr.NewUmi("").Info(), nil
	}
	if engineName == "" || engineName == "auto" {
		resolved, resolvedDir, err := resolveScreenEngine("auto")
		if err != nil {
			return ocr.Info{}, err
		}
		return a.CheckOCR(resolved, resolvedDir)
	}
	if engineName == "windows" {
		return ocr.Info{Engine: "windows", EngineDir: "Windows.Media.Ocr", CPUThreads: 1}, nil
	}
	if dir != "" && pathguard.IsSecretPath(dir) {
		return ocr.Info{}, fmt.Errorf("拒绝使用敏感路径作为引擎目录")
	}
	return ocr.Check(engineName, dir)
}

// ===== 常驻、通知与更新 =====

// notifyWith 发系统通知并落库，link 供通知中心「查看」跳转（如 feed/hot/pet）。
//
// 标题/正文常来自外部内容（热榜标题、夜间整合的报错文本、捕获摘要），里面可能带
// 手机号、邮箱、证件号。通知会长期存在 notification 表里并显示在通知中心，
// 所以落库与弹窗之前先过一遍 ScrubPII——与日志同一口径。
func (a *App) notifyWith(kind, title, body, link string) {
	title = privacy.ScrubPII(title)
	body = privacy.ScrubPII(body)
	if err := notify.Send(title, body); err != nil {
		logging.Warn("发送系统通知失败：%v", err)
	}
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	if db == nil {
		return
	}
	if _, err := notification.Add(db, kind, title, body, link); err != nil {
		logging.Warn("写入通知中心失败：%v", err)
	}
}

// runNightlyNotice 执行夜间整合，并把结果推到系统通知。
func (a *App) runNightlyNotice() {
	report, err := a.RunNightly("", false)
	if err != nil {
		// 锁被另一个实例占用是正常抢占，不该报成失败——旧实现把任何错误都当成
		// "夜间整合失败"推送出去，用户会以为记忆库坏了。
		if errors.Is(err, nightly.ErrLocked) {
			logging.Info("夜间整合已在其它进程中运行，本次跳过")
			return
		}
		logging.Error("夜间整合失败：%v", err)
		a.notifyWith("nightly", "夜间整合失败", err.Error(), "reports")
		return
	}
	a.notifyWith("nightly", "夜间整合完成", nightlyBody(report), "reports")
}

func nightlyBody(report nightly.Report) string {
	created, merged := 0, 0
	consolidations := append(append([]graph.ConsolidationReport{}, report.Documents...), report.Consolidations...)
	for _, c := range consolidations {
		created += c.Created
		merged += c.Merged
	}
	cards := 0
	if report.Preparation != nil {
		cards = report.Preparation.Total
	}
	parts := make([]string, 0, 3)
	if created+merged > 0 {
		parts = append(parts, fmt.Sprintf("新增或更新 %d 条记忆", created+merged))
	}
	if cards > 0 {
		parts = append(parts, fmt.Sprintf("预生成 %d 张卡片", cards))
	}
	if len(parts) == 0 {
		parts = append(parts, "没有需要整合的内容")
	}
	if len(report.Errors) > 0 {
		parts = append(parts, fmt.Sprintf("有 %d 条警告", len(report.Errors)))
	}
	return strings.Join(parts, "，")
}

// startTodoReminderLoop 每 10 分钟检查一次到期待办，同一项每天只提醒一次。
func (a *App) startTodoReminderLoop() {
	a.reminderMu.Lock()
	a.reminderSeen = reminder.LoadState(a.reminderStatePath())
	a.reminderMu.Unlock()
	safego.Go("todo-reminders", func() {
		if a.sleepOrStop(20 * time.Second) {
			return
		}
		for {
			safego.Run("todo-reminder-tick", a.checkTodoReminders)
			if a.sleepOrStop(10 * time.Minute) {
				return
			}
		}
	})
}

func (a *App) reminderStatePath() string {
	return filepath.Join(config.RootDir(), "data", "reminder_state.json")
}

func (a *App) checkTodoReminders() {
	if a.db == nil || !a.loadSettings().TodoNotify {
		return
	}
	nodes, err := memory.TodoReminders(a.db, time.Now().AddDate(0, 0, 1).Format("2006-01-02"))
	if err != nil {
		logging.Warn("读取待办提醒失败：%v", err)
		return
	}
	items := make([]reminder.Candidate, 0, len(nodes))
	for _, n := range nodes {
		items = append(items, reminder.Candidate{ID: n.ID, Title: n.Title, DueAt: n.DueAt})
	}
	today := time.Now().Format("2006-01-02")
	a.reminderMu.Lock()
	fresh := reminder.Filter(items, today, a.reminderSeen)
	if len(fresh) > 0 {
		if err := reminder.SaveState(a.reminderStatePath(), a.reminderSeen); err != nil {
			logging.Warn("保存提醒状态失败：%v", err)
		}
	}
	a.reminderMu.Unlock()
	if len(fresh) == 0 {
		return
	}
	titles := make([]string, 0, len(fresh))
	for _, item := range fresh {
		titles = append(titles, item.Title)
	}
	if len(titles) > 3 {
		titles = append(titles[:3], "等")
	}
	a.notifyWith("todo", "待办提醒", fmt.Sprintf("%d 项待办已到期或明天到期：%s", len(fresh), strings.Join(titles, "、")), "dashboard")
}

// AppVersion 返回构建版本。
func (a *App) AppVersion() string { return version.Version }

// IsInstalled 判断是否运行在安装目录；便携版不执行自动安装。
func (a *App) IsInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	dir := filepath.Clean(filepath.Dir(exe))
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\AIMemoryCompanion`, registry.QUERY_VALUE); err == nil {
		installDir, _, err := k.GetStringValue("InstallDir")
		_ = k.Close()
		if err == nil && installDir != "" {
			return strings.EqualFold(dir, filepath.Clean(installDir))
		}
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return false
	}
	want := filepath.Join(local, "Programs", "AIMemoryCompanion")
	return strings.EqualFold(dir, filepath.Clean(want))
}

// CheckUpdate 立即检查 GitHub Release；已是最新时返回 nil。
func (a *App) CheckUpdate() (*updater.Release, error) {
	return updater.Check(context.Background(), nil, updater.Repo(), version.Version)
}

// DownloadAndInstallUpdate 下载新版安装包，退出后静默安装并重新启动。
func (a *App) DownloadAndInstallUpdate() (string, error) {
	if !a.IsInstalled() {
		return "", fmt.Errorf("便携版请从 Releases 下载新版本")
	}
	release, err := updater.Check(context.Background(), nil, updater.Repo(), version.Version)
	if err != nil {
		return "", err
	}
	if release == nil {
		return "", fmt.Errorf("已经是最新版本")
	}
	if release.AssetURL == "" {
		return "", fmt.Errorf("该版本没有可用的安装包，请到 Releases 手动下载")
	}
	path, err := updater.Download(context.Background(),
		nil, release.AssetURL, release.Version,
		filepath.Join(os.TempDir(), "amc-update"), release.Digest)
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := launchInstallerAndRestart(path, exe); err != nil {
		return "", err
	}
	return release.Version, nil
}

// launchInstallerAndRestart 等当前进程真正退出后静默安装，再启动新版。
// 固定 sleep 在慢机器上会让安装器撞上仍在运行的 exe；这里轮询 PID 直到退出。
func launchInstallerAndRestart(installer, exe string) error {
	pid := os.Getpid()
	for _, p := range []string{installer, exe} {
		if strings.ContainsAny(p, "\"&|<>^%\r\n") {
			return fmt.Errorf("安装路径包含非法字符，已拒绝（防命令注入）：%s", p)
		}
	}
	scriptPath := filepath.Join(os.TempDir(), fmt.Sprintf("amc-update-%d.cmd", time.Now().UnixNano()))
	// 最多等 120 秒；超时后仍尝试安装（安装器会提示占用）。
	script := fmt.Sprintf(`@echo off
set "TARGET_PID=%d"
set /a TRIES=0
:wait
set /a TRIES+=1
tasklist /FI "PID eq %%TARGET_PID%%" 2>nul | find "%%TARGET_PID%%" >nul
if errorlevel 1 goto install
if %%TRIES%% GEQ 60 goto install
ping -n 2 127.0.0.1 >nul
goto wait
:install
"%s" /S
start "" "%s"
del "%%~f0" >nul 2>&1
`, pid, installer, exe)
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		return err
	}
	cmd := exec.Command("cmd", "/c", scriptPath)
	cmd.Env = procenv.From(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(scriptPath)
		return err
	}
	return cmd.Process.Release()
}

// OpenReleases 在浏览器中打开 Release 页面（便携版兜底）。
func (a *App) OpenReleases() {
	if a.ctx != nil {
		runtime.BrowserOpenURL(a.ctx, "https://github.com/"+updater.Repo()+"/releases/latest")
	}
}

// startUpdateCheck 每天检查一次更新，只发通知，不自动下载。
func (a *App) startUpdateCheck() {
	s := a.loadSettings()
	if !s.UpdateCheck {
		return
	}
	today := time.Now().Format("2006-01-02")
	if s.LastUpdateCheck == today {
		return
	}
	safego.Go("update-check", func() {
		if a.sleepOrStop(45 * time.Second) {
			return
		}
		release, err := updater.Check(context.Background(),
			nil, updater.Repo(), version.Version)
		if err != nil {
			logging.Warn("检查更新失败：%v", err)
			return
		}
		a.markUpdateChecked(today)
		if release == nil {
			return
		}
		body := "可在「设置 → 关于与更新」下载安装。"
		if !a.IsInstalled() {
			body = "便携版请到 Releases 下载新版本。"
		}
		a.notifyWith("update", "发现新版本 "+release.Version, body, "settings")
	})
}

func (a *App) markUpdateChecked(day string) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	s := a.loadSettings()
	s.LastUpdateCheck = day
	if err := a.writeSettingsFile(s); err != nil {
		logging.Warn("记录更新检查时间失败：%v", err)
	}
}

// HideWindow 隐藏到托盘，后台采集与定时任务继续运行。
func (a *App) HideWindow() {
	if a.ctx != nil {
		runtime.WindowHide(a.ctx)
	}
}

// ShowFromSecondInstance 单实例模式下，重复启动时唤起已运行窗口。
func (a *App) ShowFromSecondInstance() {
	safego.Go("show-window", func() {
		select {
		case <-a.ctxReady:
		case <-time.After(5 * time.Second):
			return
		}
		runtime.WindowShow(a.ctx)
		runtime.WindowUnminimise(a.ctx)
	})
}

// ===== 窗口与文档 =====

// SetWindowMode 切换桌宠/控制中心布局。
func (a *App) SetWindowMode(mode string) error {
	if a.ctx == nil {
		return fmt.Errorf("应用尚未启动")
	}
	if a.windowMode == "pet" && mode != "pet" {
		a.saveWindowPos()
	}
	switch mode {
	case "pet":
		a.wasMaximised = runtime.WindowIsMaximised(a.ctx)
		runtime.WindowUnmaximise(a.ctx)
		runtime.WindowSetSize(a.ctx, 540, 620)
		runtime.WindowSetAlwaysOnTop(a.ctx, true)
		if s := a.loadSettings(); s.PetX != 0 || s.PetY != 0 {
			runtime.WindowSetPosition(a.ctx, s.PetX, s.PetY)
		} else {
			runtime.WindowCenter(a.ctx)
		}
	case "center":
		runtime.WindowSetSize(a.ctx, 1100, 760)
		runtime.WindowSetAlwaysOnTop(a.ctx, false)
		if a.wasMaximised {
			runtime.WindowMaximise(a.ctx)
		} else {
			runtime.WindowCenter(a.ctx)
		}
	default:
		return fmt.Errorf("未知窗口模式：%s", mode)
	}
	a.windowMode = mode
	return nil
}

// saveWindowPos 把当前窗口位置写进 settings.json，供下次进入桌宠时恢复。
func (a *App) saveWindowPos() {
	if a.ctx == nil {
		return
	}
	x, y := runtime.WindowGetPosition(a.ctx)
	if x <= -20000 || y <= -20000 {
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	s := a.loadSettings()
	s.PetX, s.PetY = x, y
	_ = a.writeSettingsFile(s)
}

// Minimise 最小化窗口。
func (a *App) Minimise() {
	if a.ctx != nil {
		runtime.WindowMinimise(a.ctx)
	}
}

// ToggleMaximise 在最大化与还原之间切换。
func (a *App) ToggleMaximise() {
	if a.ctx != nil {
		runtime.WindowToggleMaximise(a.ctx)
	}
}

// Quit 退出应用。
func (a *App) Quit() {
	a.quitOnce.Do(func() {
		// 通知所有后台定时循环退出，避免它们在数据库关闭后继续访问。
		a.shutdownOnce.Do(func() {
			if a.shutdown != nil {
				close(a.shutdown)
			}
		})
		// 直连读取的解密副本必须随进程退出删除，不能只依赖用户点「断开」。
		a.QQClose()
		a.WeChatClose()
		a.CancelChatScan()
		a.StopCapture()
		a.stopHotkey()
		if a.nightlyRunner != nil {
			a.nightlyRunner.Stop()
		}
		if a.chatAutoRunner != nil {
			a.chatAutoRunner.Stop()
		}
		a.feedMu.Lock()
		if a.feedRunner != nil {
			a.feedRunner.Stop()
		}
		a.feedMu.Unlock()
		a.StopAudio()
		if a.embedder != nil {
			a.embedder.Stop()
		}
		a.mu.Lock()
		db := a.db
		a.mu.Unlock()
		if db != nil {
			// 退出前合并 WAL 并刷新查询统计，避免 -wal 长期膨胀。
			_, _ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
			_, _ = db.Exec("PRAGMA optimize")
			_ = db.Close()
			_ = os.WriteFile(a.cleanExitPath(), []byte(time.Now().Format(time.RFC3339)), 0o644)
		}
		tray.Quit()
		if a.ctx != nil {
			runtime.Quit(a.ctx)
		}
	})
}

// ListDocuments 列出文档。
func (a *App) ListDocuments() ([]DocumentView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	rows, err := a.db.Query(`
		SELECT id, title, path, date, chars, part_count, status, archived, attempts, last_error
		FROM document ORDER BY archived, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out = make([]DocumentView, 0)
	for rows.Next() {
		var d DocumentView
		if err := rows.Scan(&d.ID, &d.Title, &d.Path, &d.Date, &d.Chars,
			&d.PartCount, &d.Status, &d.Archived, &d.Attempts, &d.LastError); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ArchiveDocument 归档或恢复文档，归档后不再参与夜间自动重试。
func (a *App) ArchiveDocument(id int64, archived bool) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	return document.SetArchived(a.db, id, archived)
}

// DocumentView 文档列表项。
type DocumentView struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Path      string `json:"path"`
	Date      string `json:"date"`
	Chars     int    `json:"chars"`
	PartCount int    `json:"part_count"`
	Status    string `json:"status"`
	Archived  bool   `json:"archived"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"last_error"`
}

// DeleteDocument 删除文档及其 part 节点。
func (a *App) DeleteDocument(id int64) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM node WHERE document_id=?", id); err != nil {
		return false, err
	}
	if _, err := tx.Exec("DELETE FROM segment WHERE document_id=?", id); err != nil {
		return false, err
	}
	if _, err := tx.Exec("DELETE FROM document WHERE id=?", id); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// LoadDemo 载入演示数据到当前库。
func (a *App) LoadDemo() (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	n, err := seedDemo(a.db)
	memory.InvalidateSearchCache()
	return n, err
}

// BackfillSummaries 回填节点摘要。
func (a *App) BackfillSummaries(limit int, force bool) (pipeline.BackfillResult, error) {
	if err := a.ensureDB(); err != nil {
		return pipeline.BackfillResult{}, err
	}
	client := a.llmClient()
	if client == nil {
		return pipeline.BackfillResult{}, fmt.Errorf("未配置 API key")
	}
	res, err := pipeline.BackfillSummaries(a.db, client.WithTask("summary"), limit, force, 6)
	memory.InvalidateSearchCache()
	return res, err
}

// ReviewLevels 返回重要度选项。
func (a *App) ReviewLevels() map[string]float64 {
	return map[string]float64{"very_high": 1.0, "high": 0.8, "normal": 0.5, "low": 0.2}
}

// TodoReminders 返回已到期或明天到期的待办。
func (a *App) TodoReminders() ([]memory.NodeView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.TodoReminders(a.db, time.Now().AddDate(0, 0, 1).Format("2006-01-02"))
}

func maskText(text string, known []string, existing map[string]string) (string, map[string]string) {
	return privacy.Mask(text, known, existing)
}

// knownPersons 读取占位符表中已登记的人物真名，供云端脱敏复用。
func (a *App) knownPersons() []string {
	if a.db == nil {
		return nil
	}
	persons, err := phmap.Persons(a.db)
	if err != nil {
		return nil
	}
	return persons
}

// redactForCloud 在把文本发往云端 LLM 前统一做本地脱敏（证件/手机/卡/邮箱/姓名等）。
// 与 IngestCapturedText 的入库脱敏口径一致：原始值绝不离开本机。
//
// 两道防线，缺一不可：
//  1. DropSensitiveLines 整行丢弃密码/密钥/令牌/卡号（Mask 只能替换，不能整行丢弃，
//     否则 “password: hunter2” 这类行会带着口令原样上云）；
//  2. Mask 把可分段的手机号/证件/银行卡/IBAN/姓名替换成稳定占位符。
//
// 必须带上库里已有的占位符表（existing），不能传 nil：
//   - 记忆正文、上一轮回答里本来就带着 [人物1] 这类占位符。existing 为 nil 时
//     escapeLiteralPlaceholders 会把它们当成「没有真实值支撑的字面量」改写成
//     [L人物1]，而这次新出现的真人又可能恰好被分配到 [人物1]——同一段 prompt 里
//     两个实体共用一个编号，模型据此合并/指代就会张冠李戴。
//   - 新映射也要落库（maskAndSave）：否则同一个人在不同入口拿到不同编号，
//     而库里已有的记忆用的是另一套编号，模型无法把两者对上。
func (a *App) redactForCloud(text string) string {
	return a.redactForCloudWith(text, nil)
}

// redactForCloudWith 与 redactForCloud 相同，但把 extraNames 也当作人物脱敏。
//
// 用于聊天记录转录：会话名、发言人昵称/备注都是真实身份，而它们既不在
// placeholder_map 里、也不符合手机号/证件号的形状，Mask 认不出来——
// 过去的实现只脱敏正文，昵称原样发给了模型。
func (a *App) redactForCloudWith(text string, extraNames []string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	filtered, dropped := privacy.DropSensitiveLines(text)
	if dropped > 0 {
		logging.Info("发往云端前已丢弃 %d 行疑似密码/密钥/卡号内容", dropped)
	}
	if a.db == nil {
		known := append(a.knownPersons(), extraNames...)
		masked, _ := privacy.Mask(filtered, known, nil)
		return masked
	}
	existing, persons, err := loadPlaceholders(a.db)
	if err != nil {
		// 读不到占位符表时宁可退回「不持久化」的脱敏，也不能把原文发出去。
		known := append(a.knownPersons(), extraNames...)
		masked, _ := privacy.Mask(filtered, known, nil)
		return masked
	}
	masked, _ := maskAndSave(a.db, filtered, append(persons, extraNames...), existing)
	return masked
}

// speakerLabels 把发言人昵称换成不会泄露身份的写法，返回 (昵称→转录里的标签, 需按人物脱敏的昵称)。
//
// 两类昵称分开处理：
//   - 长度 ≥2 的昵称：转录里仍写原名，交给 Mask 按人物脱敏（得到 [人物N] 这样的稳定编号，
//     模型仍能区分谁在说话，也能和库里已有的记忆对上）。
//   - 单字昵称（「爸」「妈」「我」这类）：Mask 对 knownNames 是整篇 ReplaceAll，
//     传进去会把正文里所有这个字都换掉（「妈妈」变成「[人物1]妈」），把转录搅坏。
//     所以单字昵称只在发言人这一列换成「发言人N」，不参与整篇替换。
//
// 空昵称与占位的「对方」原样跳过。
func speakerLabels(senders []string) (map[string]string, []string) {
	labels := make(map[string]string, len(senders))
	var maskNames []string
	n := 0
	for _, s := range senders {
		s = strings.TrimSpace(s)
		if s == "" || s == "对方" {
			continue
		}
		if _, ok := labels[s]; ok {
			continue
		}
		if utf8.RuneCountInString(s) >= 2 {
			labels[s] = s
			maskNames = append(maskNames, s)
			continue
		}
		n++
		labels[s] = fmt.Sprintf("发言人%d", n)
	}
	return labels, maskNames
}

// chatTitleLabel 会话名同理：多字交给 Mask 脱敏，单字直接换成「某会话」。
func chatTitleLabel(title string) (string, []string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", nil
	}
	if utf8.RuneCountInString(title) >= 2 {
		return title, []string{title}
	}
	return "某会话", nil
}

func kindOf(placeholder string) string { return privacy.KindOf(placeholder) }

// GetLogs 返回运行日志的最后若干行。
func (a *App) GetLogs(lines int) []string {
	return logging.Tail(lines)
}

// ListAudioDevices 列出可用的录音设备。
func (a *App) ListAudioDevices() ([]string, error) {
	devices, err := asr.ListDevices()
	if devices == nil {
		devices = []string{}
	}
	return devices, err
}

// OpenDataDir 在资源管理器中打开数据目录。
func (a *App) OpenDataDir() error {
	dir := filepath.Dir(config.DBPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	c := exec.Command("explorer", dir)
	c.Env = procenv.From(os.Environ())
	return c.Start()
}

// OpenLogFile 用系统默认程序打开日志文件。
func (a *App) OpenLogFile() error {
	target := filepath.Join(filepath.Dir(config.DBPath()), "app.log")
	if _, err := os.Stat(target); err != nil {
		return fmt.Errorf("日志文件尚未生成")
	}
	c := exec.Command("explorer", target)
	c.Env = procenv.From(os.Environ())
	return c.Start()
}

// OpenEngineDir 创建并打开 OCR 引擎目录，方便用户放入 PaddleOCR-json / RapidOCR-json。
func (a *App) OpenEngineDir() error {
	dir := ocr.EnginesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	c := exec.Command("explorer", dir)
	c.Env = procenv.From(os.Environ())
	return c.Start()
}

// DeployOCREngine 下载（或从本地目录复制）并部署 OCR 引擎，通过事件推送进度。
func (a *App) DeployOCREngine(engine, url, dir string) (ocr.DeployReport, error) {
	// 安全：从本地目录/压缩包安装 = 把一个本地文件提升为「之后采集屏幕时会被执行」
	// 的引擎。这条路径必须由用户在**原生对话框**里确认，页面里的一次 IPC 调用
	// 不能单独完成（渲染层失守时也就无法静默装一个可执行文件）。
	if strings.TrimSpace(dir) != "" && strings.TrimSpace(url) == "" {
		if err := a.confirmLocalEngineInstall(engine, dir); err != nil {
			return ocr.DeployReport{}, err
		}
	}
	report, err := ocr.Deploy(ocr.DeployOptions{
		Engine: engine, URL: url, Dir: dir,
		Progress: func(stage string, done, total int64) {
			if a.ctx == nil {
				return
			}
			runtime.EventsEmit(a.ctx, "ocr-progress", map[string]any{
				"stage": stage, "done": done, "total": total,
			})
		},
	})
	if err == nil {
		logging.Info("OCR 引擎已部署：%s（exe=%s sha256=%s）", report.Engine, report.Exe, report.ExeSHA256)
	}
	return report, err
}

// confirmLocalEngineInstall 用原生对话框二次确认本地引擎安装。
func (a *App) confirmLocalEngineInstall(engine, dir string) error {
	if a.ctx == nil {
		return fmt.Errorf("无界面环境不允许从本地目录安装 OCR 引擎")
	}
	result, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         "确认安装 OCR 引擎",
		Message:       fmt.Sprintf("即将把本地路径\n\n%s\n\n安装为 %s OCR 引擎，并在之后采集屏幕时运行其中的可执行文件。\n\n只在你确认这个路径来自可信来源时继续。", dir, engine),
		Buttons:       []string{"安装", "取消"},
		DefaultButton: "取消",
		CancelButton:  "取消",
	})
	if err != nil {
		return err
	}
	if result != "安装" {
		return fmt.Errorf("已取消安装 OCR 引擎")
	}
	return nil
}

// TestLLM 用当前配置做一次最小调用，验证 key / 模型 / 网关是否可用。
func (a *App) TestLLM() (map[string]any, error) {
	client := a.llmClient()
	if client == nil {
		return nil, fmt.Errorf("尚未配置 API Key")
	}
	start := time.Now()
	if _, err := client.WithTask("test").Complete("你是连通性测试助手，只回复 OK。", "ping", 8, nil); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":         true,
		"elapsed_ms": time.Since(start).Milliseconds(),
		"model":      client.Config.Model,
		"base_url":   client.Config.BaseURL,
	}, nil
}

// FlagCard 记录卡片质量反馈：删掉该节点的缓存卡，下次重新出题。
func (a *App) FlagCard(nodeID int64, reason string) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM daily_card WHERE node_id=?", nodeID); err != nil {
		return false, err
	}
	if reason == "too_easy" {
		// 太简单：下次用更高一档的题型（step 决定 clue/cloze/scenario/relation）
		if _, err := tx.Exec("UPDATE node SET step = MIN(step + 1, 6), updated_at=? WHERE id=?",
			time.Now().Format("2006-01-02T15:04:05"), nodeID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	logging.Info("卡片反馈：node=%d reason=%s", nodeID, reason)
	return true, nil
}

// ===== 语义检索 =====

func (a *App) semanticReady() bool {
	return a.embedder != nil && embed.RuntimeReady() && embed.ModelReady() && a.loadSettings().SemanticSearch
}

func (a *App) queryVector(text string) []float32 {
	if !a.semanticReady() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	vecs, err := a.embedder.Embed(ctx, []string{text})
	if err != nil || len(vecs) != 1 {
		return nil
	}
	return vecs[0]
}

func (a *App) loadVectors() map[int64][]float32 {
	if !a.semanticReady() || a.db == nil {
		return nil
	}
	a.vecMu.Lock()
	defer a.vecMu.Unlock()
	// 向量只在回填/卸载/恢复时变化，缓存 5 分钟可显著减少 BLOB 解码 CPU。
	if a.vecCache != nil && time.Since(a.vecAt) < 5*time.Minute {
		a.vecAt = time.Now()
		a.scheduleVecReleaseLocked()
		return a.vecCache
	}
	vectors, err := embed.LoadVectors(a.db, embed.ModelName)
	if err != nil {
		return nil
	}
	a.vecCache = vectors
	a.vecAt = time.Now()
	a.scheduleVecReleaseLocked()
	return vectors
}

// scheduleVecReleaseLocked 在最后一次使用 5 分钟后释放向量缓存；
// 之前的实现只在下次检索时覆盖，空闲时这份内存会一直常驻。
func (a *App) scheduleVecReleaseLocked() {
	if a.vecTimer != nil {
		a.vecTimer.Stop()
	}
	a.vecTimer = time.AfterFunc(5*time.Minute, func() {
		a.vecMu.Lock()
		if a.vecCache != nil && time.Since(a.vecAt) >= 5*time.Minute {
			a.vecCache = nil
			a.vecAt = time.Time{}
		}
		a.vecMu.Unlock()
	})
}

func (a *App) invalidateVectorCache() {
	a.vecMu.Lock()
	if a.vecTimer != nil {
		a.vecTimer.Stop()
		a.vecTimer = nil
	}
	a.vecCache = nil
	a.vecAt = time.Time{}
	a.vecMu.Unlock()
}

func (a *App) startEmbedBackfill() {
	safego.Go("embed-backfill", func() {
		if a.sleepOrStop(90 * time.Second) {
			return
		}
		for {
			safego.Run("embed-backfill-tick", func() {
				if n := a.BackfillEmbeddings(32); n > 0 {
					logging.Info("语义向量回填：%d 条", n)
				}
			})
			if a.sleepOrStop(5 * time.Minute) {
				return
			}
		}
	})
}

// BackfillEmbeddings 为待处理节点生成向量，返回本次处理数量。
func (a *App) BackfillEmbeddings(limit int) int {
	if !a.semanticReady() || a.db == nil {
		return 0
	}
	if limit <= 0 {
		limit = 32
	}
	pending, err := embed.Pending(a.db, embed.ModelName, limit)
	if err != nil {
		logging.Warn("读取待生成向量的节点失败：%v", err)
		return 0
	}
	if len(pending) == 0 {
		return 0
	}
	texts := make([]string, len(pending))
	for i, n := range pending {
		texts[i] = embed.DocumentText(embed.NodeText{
			ID: n.ID, Title: n.Title, Summary: n.Summary, Content: n.Content,
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	vecs, err := a.embedder.Embed(ctx, texts)
	if err != nil {
		logging.Warn("生成语义向量失败：%v", err)
		return 0
	}
	if len(vecs) != len(pending) {
		logging.Warn("语义向量数量不匹配：%d/%d", len(vecs), len(pending))
		return 0
	}
	saved := make(map[int64][]float32, len(pending))
	for i, n := range pending {
		saved[n.ID] = vecs[i]
	}
	a.embedOpMu.Lock()
	if !a.semanticReady() {
		a.embedOpMu.Unlock()
		return 0
	}
	if err := embed.SaveVectors(a.db, embed.ModelName, saved); err != nil {
		a.embedOpMu.Unlock()
		logging.Warn("保存语义向量失败：%v", err)
		return 0
	}
	a.embedOpMu.Unlock()
	a.invalidateVectorCache()
	return len(saved)
}

// EmbedStatus 返回语义检索状态与向量进度。
func (a *App) EmbedStatus() map[string]any {
	st := a.embedder.Status()
	embedded, pending := 0, 0
	if a.db != nil {
		embedded, pending, _ = embed.Counts(a.db, embed.ModelName)
	}
	return map[string]any{
		"runtime_ready": st.RuntimeReady,
		"model_ready":   st.ModelReady,
		"running":       st.Running,
		"model":         st.Model,
		"dim":           st.Dim,
		"error":         st.Error,
		"embedded":      embedded,
		"pending":       pending,
		"enabled":       a.loadSettings().SemanticSearch,
	}
}

// ModelAsset 是设置页「模型与存储」里的一项。
type ModelAsset struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Detail    string `json:"detail"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Ready     bool   `json:"ready"`
	Embedded  bool   `json:"embedded"`
	Bytes     int64  `json:"bytes"`
	Removable bool   `json:"removable"`
	Note      string `json:"note"`
	State     string `json:"state"`
}

// ModelCenter 汇总本地模型的安装状态、路径与占用空间。
func (a *App) ModelCenter() []ModelAsset {
	st := a.embedder.Status()
	semanticBytes := embed.AssetsSize()
	out := []ModelAsset{{
		Kind:      "semantic",
		Name:      "本地语义检索",
		Detail:    "llama.cpp 运行时 + bge-small-zh-v1.5（512 维）",
		Path:      st.RuntimeDir + " ; " + st.ModelPath,
		Ready:     st.RuntimeReady && st.ModelReady,
		Bytes:     semanticBytes,
		Removable: semanticBytes > 0 || st.RuntimeReady || st.ModelReady,
		Note:      "卸载会停止向量服务并清空已生成的记忆向量；之后可在设置页重新下载。",
		State:     readyState(st.RuntimeReady && st.ModelReady),
	}}
	for _, e := range ocr.EngineAssets() {
		label := "RapidOCR"
		if e.Engine == "paddle" {
			label = "PaddleOCR"
		}
		out = append(out, ModelAsset{
			Kind:      "ocr:" + e.Engine,
			Name:      label + " 引擎",
			Detail:    "截图文字识别（本地子进程）",
			Path:      e.Path,
			Installed: e.Installed,
			Ready:     e.Ready,
			Bytes:     e.Bytes,
			Removable: e.Installed,
			Note:      "未部署时自动回退 Windows 系统 OCR。",
			State:     readyState(e.Ready),
		})
	}
	speechBytes := modelassets.VoskModelSize() + modelassets.VoskRuntimeCacheSize()
	a.mu.Lock()
	speechState := a.modelState
	a.mu.Unlock()
	if speechState == "" {
		speechState = "unknown"
	}
	out = append(out, ModelAsset{
		Kind:      "speech",
		Name:      "语音转写（Vosk）",
		Detail:    "内嵌中文小模型与运行时，解压到本机",
		Path:      modelassets.VoskModelDir() + " ; " + modelassets.VoskRuntimeCacheDir(),
		Ready:     modelassets.ModelAvailable(),
		Embedded:  modelassets.Embedded(),
		Bytes:     speechBytes,
		Removable: speechBytes > 0,
		Note:      "内嵌资源：释放空间后，下次启动会自动重新解压。",
		State:     speechState,
	})
	return out
}

func readyState(ready bool) string {
	if ready {
		return "ready"
	}
	return "missing"
}

// UninstallModel 卸载本地模型；kind 为 semantic / speech / ocr:rapid / ocr:paddle。
func (a *App) UninstallModel(kind string) ([]ModelAsset, error) {
	switch {
	case kind == "semantic":
		a.embedOpMu.Lock()
		defer a.embedOpMu.Unlock()
		a.embedder.Stop()
		if err := embed.Uninstall(); err != nil {
			return a.ModelCenter(), err
		}
		a.mu.Lock()
		db := a.db
		a.mu.Unlock()
		if db != nil {
			if err := embed.ClearVectors(db); err != nil {
				return a.ModelCenter(), fmt.Errorf("清空向量失败: %w", err)
			}
		}
		a.invalidateVectorCache()
		logging.Info("已卸载本地语义模型与运行时")
	case kind == "speech":
		a.StopAudio()
		if err := modelassets.RemoveVoskModel(); err != nil {
			return a.ModelCenter(), fmt.Errorf("删除语音模型失败: %w", err)
		}
		if err := modelassets.RemoveVoskRuntimeCache(); err != nil {
			logging.Warn("语音运行时仍被占用，重启后可释放：%v", err)
		}
		a.mu.Lock()
		a.modelState = "missing"
		a.modelErr = ""
		a.mu.Unlock()
		logging.Info("已释放语音模型缓存，下次启动自动解压")
	case strings.HasPrefix(kind, "ocr:"):
		// 正在采集时先停掉 OCR 子进程，否则 Windows 会因文件占用删不干净。
		a.StopCapture()
		if err := ocr.UninstallEngine(strings.TrimPrefix(kind, "ocr:")); err != nil {
			return a.ModelCenter(), err
		}
		logging.Info("已卸载 OCR 引擎：%s", kind)
	default:
		return a.ModelCenter(), fmt.Errorf("未知的模型类型：%s", kind)
	}
	return a.ModelCenter(), nil
}

// InstallEmbedAssets 下载语义运行时与模型；首次启用时调用。
func (a *App) InstallEmbedAssets() (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	err := a.embedder.Install(ctx, func(step string) { logging.Info("[语义] %s", step) })
	return a.EmbedStatus(), err
}

// GraphData 返回记忆关系图（节点按重要度取前 limit 个）。
func (a *App) GraphData(limit int) (memory.GraphData, error) {
	if err := a.ensureDB(); err != nil {
		return memory.GraphData{}, err
	}
	data, err := memory.GraphWithVectors(a.db, limit, nil)
	if err != nil || !a.semanticReady() || len(data.Nodes) == 0 {
		return data, err
	}
	ids := make([]int64, 0, len(data.Nodes))
	for _, n := range data.Nodes {
		ids = append(ids, n.ID)
	}
	vectors, err := embed.LoadVectorsFor(a.db, embed.ModelName, ids)
	if err != nil {
		logging.Warn("加载图谱向量失败：%v", err)
		return data, nil
	}
	memory.AddSimilarEdges(&data, vectors)
	return data, nil
}

// ===== 屏幕采集的排除规则 =====

// exclusionsView 是排除规则的返回结构。
type exclusionsView struct {
	Path       string                 `json:"path"`
	Custom     capture.ExclusionRules `json:"custom"`
	Defaults   capture.ExclusionRules `json:"defaults"`
	Foreground *capture.WindowInfo    `json:"foreground,omitempty"`
}

func (a *App) buildExclusionsView() exclusionsView {
	path := capture.ExclusionsPath()
	view := exclusionsView{
		Path:     path,
		Custom:   capture.CustomExclusions(path),
		Defaults: capture.DefaultExclusions(),
	}
	if info, err := capture.ForegroundWindowInfo(); err == nil {
		view.Foreground = info
	}
	return view
}

// GetScreenExclusions 返回当前排除规则与前台窗口信息。
func (a *App) GetScreenExclusions() exclusionsView {
	return a.buildExclusionsView()
}

// AddScreenExclusion 追加一条排除规则（kind: title / process）。
func (a *App) AddScreenExclusion(kind, value string) (exclusionsView, error) {
	if _, err := capture.AddExclusion(capture.ExclusionsPath(), kind, value); err != nil {
		return a.buildExclusionsView(), err
	}
	logging.Info("新增采集排除规则：%s=%s", kind, value)
	return a.buildExclusionsView(), nil
}

// RemoveScreenExclusion 删除一条排除规则。
func (a *App) RemoveScreenExclusion(kind, value string) (exclusionsView, error) {
	if _, err := capture.RemoveExclusion(capture.ExclusionsPath(), kind, value); err != nil {
		return a.buildExclusionsView(), err
	}
	logging.Info("删除采集排除规则：%s=%s", kind, value)
	return a.buildExclusionsView(), nil
}

// ===== 回收站 =====

// ArchiveNode 把节点移入回收站（可在记忆库的「回收站」里恢复）。
func (a *App) ArchiveNode(nodeID int64) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	ok, err := memory.ArchiveNode(a.db, nodeID, time.Now())
	if err == nil && ok {
		logging.Info("节点 %d 已移入回收站", nodeID)
	}
	return ok, err
}

// RestoreNode 从回收站恢复节点。
func (a *App) RestoreNode(nodeID int64) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	return memory.RestoreNode(a.db, nodeID, today())
}

// ListArchivedNodes 列出回收站节点。
func (a *App) ListArchivedNodes() ([]memory.NodeView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return memory.ListArchived(a.db, 200)
}

// ===== 备份 / 导出 / 开机自启 =====

func (a *App) cleanExitPath() string {
	return filepath.Join(config.RootDir(), "data", "clean.exit")
}

// consumeCleanMarker 返回上次是否正常退出，并清掉标记。
func (a *App) consumeCleanMarker() bool {
	path := a.cleanExitPath()
	if _, err := os.Stat(path); err != nil {
		return false
	}
	_ = os.Remove(path)
	return true
}

func (a *App) checkDatabaseHealth() {
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	if db == nil {
		return
	}
	if err := store.QuickCheck(db); err != nil {
		a.mu.Lock()
		a.dbHealth = err.Error()
		a.mu.Unlock()
		logging.Error("数据库自检失败：%v，可在设置页从备份恢复", err)
		return
	}
	a.mu.Lock()
	a.dbHealth = ""
	a.mu.Unlock()
}

// DbHealth 返回最近一次数据库自检结果。
func (a *App) DbHealth() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{"ok": a.dbHealth == "", "error": a.dbHealth}
}

func (a *App) startAutoBackup() {
	safego.Go("auto-backup", func() {
		if a.sleepOrStop(25 * time.Second) {
			return
		}
		safego.Run("auto-backup-first", a.autoBackupDaily)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-a.shutdown:
				return
			case <-ticker.C:
				// 备份与清理分开兜底：清理 panic 不该让备份也停摆。
				safego.Run("auto-backup-tick", a.autoBackupDaily)
				safego.Run("cleanup-tick", func() { a.applyCleanupPolicy("tick") })
			}
		}
	})
}

// autoBackupDaily 每天最多生成一份自动备份，并只保留最近 7 份。
func (a *App) autoBackupDaily() {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	a.mu.Lock()
	db, health := a.db, a.dbHealth
	a.mu.Unlock()
	if db == nil || health != "" {
		return
	}
	dir := filepath.Join(config.RootDir(), "data", "backups")
	if newest, ok := newestBackup(dir, "amc-auto-backup-"); ok && newest.Format("2006-01-02") == time.Now().Format("2006-01-02") {
		return
	}
	res, err := backup.AutoBackup(db, config.RootDir(), config.DBPath())
	if err != nil {
		logging.Warn("自动备份失败：%v", err)
		return
	}
	if removed, err := backup.Prune(dir, "amc-auto-backup-", 7); err != nil {
		logging.Warn("清理旧备份失败：%v", err)
	} else if removed > 0 {
		logging.Info("已清理 %d 份旧备份", removed)
	}
	if res.Encrypted {
		logging.Info("自动备份完成（已加密）：%s", res.Path)
	} else {
		logging.Info("自动备份完成（明文 zip，未配置备份口令）：%s", res.Path)
	}
}

func newestBackup(dir, prefix string) (time.Time, bool) {
	var newest time.Time
	found := false
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if !strings.HasSuffix(e.Name(), ".zip") && !strings.HasSuffix(e.Name(), backup.EncryptedExt) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if !found || info.ModTime().After(newest) {
			newest = info.ModTime()
			found = true
		}
	}
	return newest, found
}

// RestoreResult 描述一次恢复结果。
type RestoreResult struct {
	Path       string `json:"path"`
	BackupPath string `json:"backup_path"`
	Nodes      int    `json:"nodes"`
	Warning    string `json:"warning"`
}

// RestoreBackup 选择备份文件并恢复数据库；加密备份需提供口令。
func (a *App) RestoreBackup(passphrase string) (RestoreResult, error) {
	if a.ctx == nil {
		return RestoreResult{}, fmt.Errorf("应用尚未启动")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择备份文件",
		Filters: []runtime.FileFilter{
			{DisplayName: "备份 (*.zip, *.amcbackup)", Pattern: "*.zip;*.amcbackup"},
		},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return RestoreResult{}, err
	}
	return a.restoreFromBackup(path, passphrase)
}

// lockDBExclusive 用 Win32 LockFileEx 对数据库文件取独占锁；失败表示仍有其它进程占用（N-14）。
func lockDBExclusive(path string) (func(), error) {
	lockPath := path + ".restore.lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ol win.Overlapped
	if err := win.LockFileEx(win.Handle(f.Fd()),
		win.LOCKFILE_EXCLUSIVE_LOCK|win.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		var o2 win.Overlapped
		_ = win.UnlockFileEx(win.Handle(f.Fd()), 0, 1, 0, &o2)
		f.Close()
	}, nil
}

func (a *App) restoreFromBackup(path, passphrase string) (RestoreResult, error) {
	a.restoreMu.Lock()
	defer a.restoreMu.Unlock()

	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("amc-restore-%d.db", time.Now().UnixNano()))
	defer os.Remove(tmp)
	if err := backup.ExtractBackup(path, tmp, passphrase); err != nil {
		return RestoreResult{}, err
	}

	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	backupPath := ""
	warning := ""
	if db != nil {
		create := a.createBackup
		if create == nil {
			create = backup.Create
		}
		res, err := create(db, config.RootDir(), config.DBPath())
		if err != nil {
			// 恢复前备份失败必须**中止**，而不是带着警告继续：旧库马上会被整个替换掉，
			// 没有备份就等于没有退路。界面过去只在替换完成之后才显示 warning，
			// 用户看到那句提示时数据已经没了。
			logging.Error("恢复前自动备份失败，已中止恢复：%v", err)
			return RestoreResult{}, fmt.Errorf("恢复前自动备份失败，已中止（%v）；数据库未被改动", err)
		}
		backupPath = res.Path
	} else {
		warning = "当前没有已打开的数据库，未做恢复前备份"
		logging.Warn("恢复前没有已打开的数据库，跳过自动备份")
	}
	a.StopCapture()
	a.StopAudio()
	if a.embedder != nil {
		a.embedder.Stop()
	}
	// N-14：恢复前确认数据库空闲（wal_checkpoint busy≠0 表示仍有其它连接/进程在写），
	// 有占用则中止，避免静默丢弃其它进程尚未落盘的事务。
	if db != nil {
		var busy, wlog, ckpt int
		if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &wlog, &ckpt); err != nil {
			return RestoreResult{}, fmt.Errorf("恢复前无法确认数据库空闲（%v），已中止", err)
		}
		if busy != 0 {
			return RestoreResult{}, fmt.Errorf("数据库仍被其它连接/进程占用（busy=%d），请先关闭其它实例后再恢复", busy)
		}
	}

	// 关闭、替换、重开必须是一个初始化临界区；否则其他请求可能在替换途中重开旧库。
	a.dbInitMu.Lock()
	defer a.dbInitMu.Unlock()
	a.mu.Lock()
	db = a.db
	a.db = nil
	a.mu.Unlock()
	if db != nil {
		// Close 失败不能忽略：连接池没关干净时文件仍被占用，接下来的重命名要么失败、
		// 要么把还在写的旧库挪走。这里直接中止并把原库重新打开。
		if err := db.Close(); err != nil {
			logging.Error("恢复前关闭数据库失败：%v", err)
			if initErr := a.initLocked(); initErr != nil {
				logging.Error("恢复中止且重新打开原库失败：%v", initErr)
			}
			return RestoreResult{}, fmt.Errorf("恢复前关闭数据库失败（%v），已中止", err)
		}
	}
	dbPath := config.DBPath()
	releaseLock, lerr := lockDBExclusive(dbPath)
	if lerr != nil {
		if initErr := a.initLocked(); initErr != nil {
			logging.Error("恢复中止且重新打开原库失败：%v", initErr)
		}
		return RestoreResult{}, fmt.Errorf("数据库仍被其它进程占用，无法安全恢复：%w", lerr)
	}
	defer releaseLock()

	// 旧库的三件套（主库、-wal、-shm）先**挪走**而不是删除。
	//
	// 过去的实现直接 os.Remove(-wal)/os.Remove(-shm) 再 os.Rename(tmp, dbPath)：
	// 一旦重命名失败（目标被占用、跨卷、权限……），用户就只剩下一个丢掉全部
	// 未 checkpoint 事务的主库——恢复没成功，数据反而少了。挪走 + 失败回滚
	// 才是可逆的；全部成功后再清理挪走的副本。
	stamp := time.Now().Format("20060102-150405")
	type movedFile struct{ from, to string }
	var moved []movedFile
	moveAside := func(suffix string) error {
		src := dbPath + suffix
		if _, err := os.Stat(src); err != nil {
			return nil // 不存在就跳过（主库可能从未创建）
		}
		dst := src + ".restore-old-" + stamp
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		moved = append(moved, movedFile{from: src, to: dst})
		return nil
	}
	rollback := func() {
		// 逆序挪回，保证 -shm/-wal 回到主库旁边。
		for i := len(moved) - 1; i >= 0; i-- {
			m := moved[i]
			if err := os.Rename(m.to, m.from); err != nil {
				logging.Error("回滚失败：无法把 %s 挪回 %s：%v", m.to, m.from, err)
			}
		}
		moved = nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := moveAside(suffix); err != nil {
			logging.Error("恢复失败：无法挪开旧库文件 %s：%v", dbPath+suffix, err)
			rollback()
			if initErr := a.initLocked(); initErr != nil {
				logging.Error("恢复失败且重新打开原库失败：%v", initErr)
			}
			return RestoreResult{}, fmt.Errorf("替换数据库失败（无法挪开旧库）: %w", err)
		}
	}

	replace := a.replaceDB
	if replace == nil {
		replace = os.Rename
	}
	if err := replace(tmp, dbPath); err != nil {
		rollback()
		if initErr := a.initLocked(); initErr != nil {
			logging.Error("恢复失败且重新打开原库失败：%v", initErr)
		}
		return RestoreResult{}, fmt.Errorf("替换数据库失败: %w", err)
	}
	if err := a.initLocked(); err != nil {
		// 新库打不开（备份本身损坏、或与当前 schema 不兼容）：把旧库原样放回去，
		// 应用继续用原来的数据，而不是留下一个谁也打不开的库。
		logging.Error("恢复后打开数据库失败，回滚到原库：%v", err)
		for _, suffix := range []string{"-wal", "-shm"} {
			_ = os.Remove(dbPath + suffix)
		}
		_ = os.Remove(dbPath)
		rollback()
		if initErr := a.initLocked(); initErr != nil {
			logging.Error("回滚后重新打开原库失败：%v", initErr)
			return RestoreResult{}, fmt.Errorf("恢复失败（%v），且回滚后原库无法打开：%v", err, initErr)
		}
		return RestoreResult{}, fmt.Errorf("恢复失败（%v），已回滚到恢复前的数据库", err)
	}
	// 一切就绪，旧库副本才允许清理。
	for _, m := range moved {
		if err := os.Remove(m.to); err != nil {
			logging.Warn("清理旧库副本 %s 失败（可手动删除）：%v", m.to, err)
		}
	}
	a.invalidateVectorCache()
	memory.InvalidateSearchCache()
	var nodes int
	_ = a.db.QueryRow("SELECT COUNT(*) FROM node").Scan(&nodes)
	logging.Info("已从备份恢复：%s（节点 %d）", path, nodes)
	return RestoreResult{Path: path, BackupPath: backupPath, Nodes: nodes, Warning: warning}, nil
}

// CreateBackup 生成备份；passphrase 非空时输出口令加密的 .amcbackup。
func (a *App) CreateBackup(passphrase string) (backup.Result, error) {
	if err := a.ensureDB(); err != nil {
		return backup.Result{}, err
	}
	var res backup.Result
	var err error
	if strings.TrimSpace(passphrase) != "" {
		res, err = backup.CreateEncrypted(a.db, config.RootDir(), config.DBPath(), passphrase)
	} else {
		res, err = backup.Create(a.db, config.RootDir(), config.DBPath())
	}
	if err != nil {
		return backup.Result{}, err
	}
	logging.Info("备份完成：%s（含 .env=%v 加密=%v）", res.Path, res.IncludedEnv, res.Encrypted)
	return res, nil
}

// SetBackupPassphrase 保存**自动备份**口令（DPAPI 保护，仅本机当前用户可解）。
// 配置后每日自动备份输出加密的 .amcbackup；口令丢失将无法恢复这些备份。
func (a *App) SetBackupPassphrase(passphrase string) error {
	if err := backup.SetPassphrase(config.RootDir(), passphrase); err != nil {
		return err
	}
	logging.Info("已保存备份口令：自动备份将生成加密 .amcbackup")
	return nil
}

// BackupPassphraseStatus 返回自动备份口令是否已配置（绝不回传口令本身）。
// error 非空表示口令文件存在但解不开——此时自动备份会停止，需要重新设置口令。
func (a *App) BackupPassphraseStatus() map[string]any {
	_, ok, err := backup.LoadPassphrase(config.RootDir())
	out := map[string]any{"configured": ok}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

// ClearBackupPassphrase 删除自动备份口令；自动备份回到明文 zip。
func (a *App) ClearBackupPassphrase() error {
	if err := backup.ClearPassphrase(config.RootDir()); err != nil {
		return err
	}
	logging.Info("已删除备份口令：自动备份恢复为明文 zip")
	return nil
}

// ExportAllMarkdown 把全部活跃记忆导出成一个 Markdown 文件。
func (a *App) ExportAllMarkdown() (string, error) {
	if err := a.ensureDB(); err != nil {
		return "", err
	}
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	md, err := backup.ExportMarkdown(a.db, time.Now())
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出记忆库",
		DefaultFilename: "amc-memories-" + time.Now().Format("20060102") + ".md",
		Filters:         []runtime.FileFilter{{DisplayName: "Markdown (*.md)", Pattern: "*.md"}},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ".md"
	}
	if err := os.WriteFile(path, []byte(md), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// GetAutostart 返回开机自启状态。
func (a *App) GetAutostart() map[string]any {
	return map[string]any{"enabled": autostart.Enabled(), "exe": os.Args[0]}
}

// SetAutostart 打开/关闭开机自启。
func (a *App) SetAutostart(on bool) (map[string]any, error) {
	var err error
	if on {
		err = autostart.Enable()
	} else {
		err = autostart.Disable()
	}
	if err != nil {
		return nil, err
	}
	logging.Info("开机自启已设置为：%v", on)
	return a.GetAutostart(), nil
}

// ===== 写作：按需求生成文档 / 手写笔记导出 =====

// GenerateDocument 根据用户需求，把记忆库里的节点写成一份 Markdown 文档。
func (a *App) GenerateDocument(req docgen.Request) (docgen.Result, error) {
	if err := a.ensureDB(); err != nil {
		return docgen.Result{}, err
	}
	client := a.llmClient()
	if client == nil {
		return docgen.Result{}, fmt.Errorf("未配置 API key，无法生成文档")
	}
	req.Today = today().Format("2006-01-02")
	return docgen.Generate(a.db, client.WithTask("docgen"), req)
}

// SaveDocument 弹出保存对话框，把文档写到用户选择的位置。
func (a *App) SaveDocument(suggested, content string) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("文档内容为空")
	}
	name := safeFileName(suggested, "amc-document")
	if filepath.Ext(name) == "" {
		name += ".md"
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "保存文档",
		DefaultFilename: name,
		Filters: []runtime.FileFilter{
			{DisplayName: "Markdown (*.md)", Pattern: "*.md"},
			{DisplayName: "HTML (*.html)", Pattern: "*.html"},
		},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ".md"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	logging.Info("文档已保存：%s", path)
	return path, nil
}

// ExportHandwriting 把 Markdown 渲染成手写笔记风格的 HTML 并保存。
func (a *App) ExportHandwriting(opt handwriting.Options) (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	if strings.TrimSpace(opt.Markdown) == "" {
		return "", fmt.Errorf("没有可导出的内容")
	}
	html := handwriting.RenderHTML(opt)
	name := safeFileName(opt.Title, "handwriting") + ".html"
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出手写笔记",
		DefaultFilename: name,
		Filters:         []runtime.FileFilter{{DisplayName: "HTML (*.html)", Pattern: "*.html"}},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ".html"
	}
	if err := os.WriteFile(path, []byte(html), 0o644); err != nil {
		return "", err
	}
	logging.Info("手写笔记已导出：%s", path)
	return path, nil
}

// recordLLMUsage 把每次成功调用的用量写入 llm_usage。
func (a *App) recordLLMUsage(ev llm.UsageEvent) {
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	if db == nil {
		return
	}
	err := usage.Record(db, usage.Event{
		Date: time.Now().Format("2006-01-02"),
		Task: ev.Task, Model: ev.Model,
		Input: ev.Input, Output: ev.Output, Calls: ev.Calls,
	})
	if err != nil {
		logging.Warn("记录 LLM 用量失败：%v", err)
	}
}

// UsageHistory 返回最近 days 天的用量汇总。
func (a *App) UsageHistory(days int) ([]usage.Day, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return usage.Daily(a.db, days)
}

// ExportUsageCSV 导出最近 days 天的用量明细。
func (a *App) ExportUsageCSV(days int) (string, error) {
	if err := a.ensureDB(); err != nil {
		return "", err
	}
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	since := time.Now().AddDate(0, 0, 1-days).Format("2006-01-02")
	rows, err := usage.Since(a.db, since)
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出 LLM 用量",
		DefaultFilename: "amc-usage-" + time.Now().Format("20060102") + ".csv",
		Filters:         []runtime.FileFilter{{DisplayName: "CSV (*.csv)", Pattern: "*.csv"}},
	})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	if err := os.WriteFile(path, []byte(usage.CSV(rows)), 0o644); err != nil {
		return "", err
	}
	logging.Info("LLM 用量已导出：%s", path)
	return path, nil
}

// GetUsage 返回本次运行累计的 LLM token 用量。
func (a *App) GetUsage() llm.UsageStats {
	client := a.llmClient()
	if client == nil {
		return llm.UsageStats{}
	}
	return client.Usage()
}

// safeFileName 去掉 Windows 不允许的文件名字符。
func safeFileName(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return fallback
	}
	replacer := strings.NewReplacer("\\", "-", "/", "-", ":", "-", "*", "-", "?", "-", "\"", "-", "<", "-", ">", "-", "|", "-")
	name = replacer.Replace(name)
	name = strings.Trim(name, " .")
	if name == "" {
		return fallback
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return name
}

// PickEnginePackage 选择本地 OCR 引擎包（.7z / .zip），供弱网环境离线安装。
func (a *App) PickEnginePackage() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择 OCR 引擎包（.7z / .zip）",
		Filters: []runtime.FileFilter{
			{DisplayName: "引擎包", Pattern: "*.7z;*.zip"},
		},
	})
}
