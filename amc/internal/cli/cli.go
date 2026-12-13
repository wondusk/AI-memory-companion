// Command amc 是 AI 记忆增强伙伴的命令行入口。
package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/asr"
	"amc/internal/backup"
	"amc/internal/capture"
	"amc/internal/chatimport"
	"amc/internal/chatsift"
	"amc/internal/config"
	"amc/internal/demo"
	"amc/internal/docgen"
	"amc/internal/embed"
	"amc/internal/handwriting"
	"amc/internal/importdoc"
	legacypkg "amc/internal/legacy"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/memory"
	"amc/internal/nightly"
	"amc/internal/ocr"
	"amc/internal/pathguard"
	"amc/internal/pipeline"
	"amc/internal/privacy"
	"amc/internal/qqdb"
	"amc/internal/scheduler"
	"amc/internal/store"
	usagepkg "amc/internal/usage"
	"amc/internal/wechatdb"

	"golang.org/x/sys/windows"
)

func configureStdio() {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	kernel32.NewProc("SetConsoleOutputCP").Call(65001)
	kernel32.NewProc("SetConsoleCP").Call(65001)
}

// Run 执行 CLI 子命令并返回进程退出码。
func Run(argv []string) int {
	configureStdio()
	capture.EnsureDPIAware()
	config.LoadEnvWithBackup(config.RootDir())
	logging.Init(filepath.Join(filepath.Dir(config.DBPath()), "app.log"))
	defer logging.Close()
	if len(argv) < 1 {
		usage()
		return 1
	}
	cmd, args := argv[0], argv[1:]
	logging.Info("CLI 启动：amc %s", cmd)
	var err error
	switch cmd {
	case "ingest":
		err = cmdIngest(args)
	case "list":
		err = cmdList(args)
	case "show":
		err = cmdShow(args)
	case "edit":
		err = cmdEdit(args)
	case "delete":
		err = cmdDelete(args)
	case "import":
		err = cmdImport(args)
	case "nightly":
		err = cmdNightly(args)
	case "review":
		err = cmdReview(args)
	case "chat":
		err = cmdChat(args)
	case "chatcap":
		err = cmdChatCap(args)
	case "importchat":
		err = cmdImportChat(args)
	case "wechat":
		err = cmdWeChat(args)
	case "qq":
		err = cmdQQ(args)
	case "ocr":
		err = cmdOCR(args)
	case "screen":
		err = cmdScreen(args)
	case "stats":
		err = cmdStats(args)
	case "usage":
		err = cmdUsage(args)
	case "doctor":
		err = cmdDoctor(args)
	case "feed":
		err = cmdFeed(args)
	case "hot":
		err = cmdHot(args)
	case "index":
		err = cmdIndex(args)
	case "audio":
		err = cmdAudio(args)
	case "doc":
		err = cmdDoc(args)
	case "handwriting":
		err = cmdHandwriting(args)
	case "embed":
		err = cmdEmbed(args)
	case "logs":
		err = cmdLogs(args)
	case "demo":
		err = cmdDemo(args)
	case "transcribe":
		err = cmdTranscribe(args)
	case "record":
		err = cmdRecord(args)
	default:
		usage()
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误："+err.Error())
		return 1
	}
	return 0
}

// IsCommand 报告 name 是否为受支持的 CLI 子命令，供 GUI 入口分流。
func IsCommand(name string) bool {
	switch name {
	case "ingest", "list", "show", "edit", "delete", "import",
		"nightly", "review", "chat", "chatcap", "importchat", "ocr", "screen", "stats",
		"demo", "transcribe", "record", "index", "audio", "logs",
		"doc", "handwriting", "embed", "usage", "doctor", "feed", "hot", "wechat", "qq":
		return true
	}
	return false
}

// Usage 打印命令行帮助（供 amc --help 使用）。
func Usage() { usage() }

func usage() {
	fmt.Println(`AI 记忆增强伙伴 CLI

用法：
  amc ingest --text "..." [--date 2026-11-30] [--name 张三]
  amc list
  amc show --id 3
  amc edit --id 3 --title "新标题" --content "新内容"
  amc edit --id 3 --instruction "改得更简洁"
  amc delete --id 3
  amc import <file> [--defer] [--force] [--dry-run] [--legacy]
  amc index [--date 2026-11-30] [--backfill]
  amc audio --list-devices
  amc logs [--lines 60]
  amc doc --prompt "把最近的线性代数整理成总结" [--kind summary|report|outline|blog|faq]
          [--query 关键词] [--ids 1,2] [--from 2026-11-01] [--to 2026-11-30] [--out notes.md]
  amc handwriting notes.md --out note.html [--paper lined|grid|plain] [--title 标题]
  amc nightly [--date 2026-11-30] [--offline]
  amc review [--offline] [--list]
  amc chat --question "..."
  amc chatcap [--min 0.3] [--max-pages 30] [--write]   # 滚动读取当前前台聊天窗口
  amc importchat <file> [--min 0.3] [--write]          # 导入微信/QQ 导出的聊天记录(txt/html/mht)
  amc ocr [--engine auto|paddle|rapid|windows|umi]
  amc ocr --install [--paddle-from <dir>] [--rapid-from <dir>]
  amc ocr --list-engines
  amc ocr --deploy rapid|paddle [--url <镜像>] [--from <本地目录>]
  amc screen --once [--dry-run] [--full-screen] [--self-test] [--ocr-backend local|umi|windows]
  amc transcribe --wav data/asr_test.wav
  amc record [--model models/...]
  amc stats
  amc usage [--since 2026-11-01] [--task chat] [--csv]
  amc doctor [--restore <备份.zip>]
  amc embed [--status] [--download] [--backfill] [--limit 64]
  amc feed [--add <RSS> --name 名称] [--remove ID] [--run] [--items] [--status] [--date 2026-12-01]
  amc hot [--platform bing] [--refresh] [--on bing] [--off douyin]
  amc demo [--db data/demo.db]

环境变量：MEMORY_DB、ANTHROPIC_AUTH_TOKEN、DEEPSEEK_MODEL`)
}

func connect() (*sql.DB, *llm.Client, error) {
	config.LoadEnvWithBackup(config.RootDir())
	db, err := store.Connect(config.DBPath())
	if err != nil {
		return nil, nil, err
	}
	var client *llm.Client
	if cfg, err := config.FromEnv(); err == nil {
		cfg.Timeout = config.AgentTimeout
		client = llm.New(cfg)
		client.SetUsageSink(func(ev llm.UsageEvent) {
			task := ev.Task
			if task == "" {
				task = "cli"
			}
			_ = usagepkg.Record(db, usagepkg.Event{
				Date: time.Now().Format("2006-01-02"), Task: task, Model: ev.Model,
				Input: ev.Input, Output: ev.Output, Calls: ev.Calls,
			})
		})
	}
	return db, client, nil
}

func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func loadMap(db *sql.DB) (map[string]string, []string, error) {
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

func saveMap(db *sql.DB, mapping map[string]string) error {
	if len(mapping) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for ph, real := range mapping {
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
			ph, real, privacy.KindOf(ph)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func cmdIngest(args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	text := fs.String("text", "", "直接粘贴的文字")
	file := fs.String("file", "", "从 UTF-8 文件读取")
	date := fs.String("date", "", "归入哪一天 YYYY-MM-DD")
	legacyMode := fs.Bool("legacy", false, "使用旧的两步整合")
	var names multiFlag
	fs.Var(&names, "name", "需要脱敏的真实姓名，可重复")
	if err := fs.Parse(args); err != nil {
		return err
	}
	content := *text
	if *file != "" {
		raw, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		content = string(raw)
	}
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("需要 --text 或 --file")
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	dateStr := *date
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	existing, persons, err := loadMap(db)
	if err != nil {
		return err
	}
	known := append([]string{}, names...)
	known = append(known, persons...)
	// 与屏幕采集、手动输入同口径：先整行丢弃密码/密钥/卡号，再做占位符脱敏，
	// 避免明文口令经 segment.text_masked 被夜间整合发往云端 LLM。
	filtered, dropped := privacy.DropSensitiveLines(content)
	if dropped > 0 {
		fmt.Printf("已丢弃 %d 行疑似密码/密钥/卡号内容\n", dropped)
	}
	masked, newMap := privacy.Mask(filtered, known, existing)
	if err := saveMap(db, newMap); err != nil {
		return err
	}
	ts := time.Now().Format("2006-01-02T15:04:05")
	if _, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES (?, ?, ?, 'manual')",
		ts, ts, masked); err != nil {
		return err
	}
	fmt.Println("=== 脱敏后文本 ===")
	fmt.Println(masked)
	if client == nil {
		fmt.Println("\n未配置 API key，已仅入库；可稍后运行 nightly 整合。")
		return nil
	}
	if *legacyMode {
		report, err := legacypkg.Consolidate(db, client, dateStr, nil, time.Now())
		if err != nil {
			return err
		}
		fmt.Println("\n=== 整合报告（legacy） ===")
		return printJSON(report)
	}
	report, err := pipeline.ConsolidateDay(db, client, dateStr, 1)
	if err != nil {
		return err
	}
	fmt.Println("\n=== 整合报告 ===")
	return printJSON(report)
}

func cmdList(args []string) error {
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	nodes, err := memory.ListNodes(db)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		fmt.Println("记忆图为空。")
		return nil
	}
	for _, n := range nodes {
		fmt.Printf("[%d] %-8s %s (importance=%.2f, due=%s, status=%s)\n",
			n.ID, n.Type, n.Title, n.Importance, n.DueAt, n.Status)
	}
	return nil
}

func cmdShow(args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	id := fs.Int64("id", 0, "节点 id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	detail, err := memory.Detail(db, *id)
	if err != nil {
		return err
	}
	return printJSON(detail)
}

func cmdEdit(args []string) error {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	id := fs.Int64("id", 0, "节点 id")
	title := fs.String("title", "", "新标题")
	content := fs.String("content", "", "新内容")
	nodeType := fs.String("type", "", "新类型")
	summary := fs.String("summary", "", "新摘要")
	instruction := fs.String("instruction", "", "自然语言改写要求")
	importance := fs.Float64("importance", -1, "重要度 0-1")
	status := fs.String("status", "", "状态")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if *instruction != "" {
		if client == nil {
			return fmt.Errorf("未配置 API key")
		}
		result, err := memory.EditWithLLM(db, client, *id, *instruction, nil, time.Now())
		if err != nil {
			return err
		}
		return printJSON(result)
	}
	opt := memory.UpdateOptions{Today: time.Now()}
	if *title != "" {
		opt.Title = title
	}
	if *content != "" {
		opt.Content = content
	}
	if *nodeType != "" {
		opt.NodeType = nodeType
	}
	if *summary != "" {
		opt.Summary = summary
	}
	if *status != "" {
		opt.Status = status
	}
	if *importance >= 0 {
		opt.Importance = importance
	}
	result, err := memory.UpdateNode(db, *id, opt)
	if err != nil {
		return err
	}
	return printJSON(result)
}

func cmdDelete(args []string) error {
	fs := flag.NewFlagSet("delete", flag.ContinueOnError)
	id := fs.Int64("id", 0, "节点 id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	ok, err := scheduler.DeleteNode(db, *id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("节点 %d 不存在", *id)
	}
	fmt.Printf("已删除节点 %d\n", *id)
	return nil
}

func cmdImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	deferIt := fs.Bool("defer", false, "留给夜间任务处理")
	force := fs.Bool("force", false, "重跑已导入文档")
	dryRun := fs.Bool("dry-run", false, "只提取不写库")
	legacyMode := fs.Bool("legacy", false, "使用旧的两步整合路径")
	date := fs.String("date", "", "文档日期")
	// 允许 `amc import file.pdf --defer`：先分离 flag 与位置参数再解析。
	flagArgs, rest := splitFlags(fs, args)
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(rest) == 0 {
		return fmt.Errorf("需要文档路径")
	}
	// 与 GUI 的 ImportDocument 保持同一口径：CLI 与 GUI 共用同一个库、同一个云端出口，
	// 防护不该因为入口不同而不同（原先这两条守卫只定义在 package main，CLI 完全没检查）。
	if pathguard.IsSensitiveImportPath(rest[0]) {
		return fmt.Errorf("出于安全，拒绝导入该路径（疑似密钥/系统敏感文件）")
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if client == nil && !*dryRun && !*deferIt {
		return fmt.Errorf("未配置 API key")
	}
	dateStr := *date
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	opt := importdoc.Options{
		Path: rest[0], DateStr: dateStr, Defer: *deferIt, Force: *force, DryRun: *dryRun,
	}
	var report importdoc.Report
	if *legacyMode {
		report, err = importdoc.ImportLegacy(db, client, opt)
	} else {
		report, err = importdoc.Import(db, client, opt)
	}
	if err != nil {
		return err
	}
	return printJSON(report)
}

func cmdNightly(args []string) error {
	fs := flag.NewFlagSet("nightly", flag.ContinueOnError)
	date := fs.String("date", "", "当晚日期")
	offline := fs.Bool("offline", false, "只用本地模板出题")
	legacyMode := fs.Bool("legacy", false, "使用旧的两步整合")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if *offline {
		client = nil
	}
	mode := "agentic"
	if *legacyMode {
		mode = "legacy"
	}
	base := time.Now()
	if *date != "" {
		base, err = time.Parse("2006-01-02", *date)
		if err != nil {
			return err
		}
	}
	report, err := nightly.Run(db, client, base, scheduler.DefaultDailyLimit, mode)
	if err != nil {
		return err
	}
	return printJSON(report)
}

func cmdReview(args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	offline := fs.Bool("offline", false, "不调用云端")
	listOnly := fs.Bool("list", false, "只列出题目和答案")
	limit := fs.Int("limit", scheduler.DefaultDailyLimit, "卡片数量")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if *offline {
		client = nil
	}
	cards, err := scheduler.GetTodayQueue(db, client, time.Now(), *limit, true)
	if err != nil {
		return err
	}
	if len(cards) == 0 {
		fmt.Println("今天没有到期卡片。")
		return nil
	}
	for _, card := range cards {
		fmt.Printf("\n[%s] %s\n%s\n", card.CardType, card.Title, card.Question)
		if *listOnly {
			fmt.Println("答案：" + card.Answer)
			continue
		}
		fmt.Print("按回车查看答案…")
		fmt.Scanln()
		fmt.Println("答案：" + card.Answer)
		fmt.Print("反馈 1=记得 2=模糊 3=不记得 s=跳过 q=退出 > ")
		var input string
		fmt.Scanln(&input)
		switch input {
		case "q":
			return nil
		case "s":
			continue
		}
		feedback := map[string]string{"1": "remembered", "2": "fuzzy", "3": "forgot"}[input]
		if feedback == "" {
			continue
		}
		result, err := scheduler.SubmitFeedback(db, card.NodeID, card.CardType, feedback, time.Now())
		if err != nil {
			fmt.Println("写回失败：" + err.Error())
			continue
		}
		fmt.Printf("已记录，下次到期 %s\n", result.DueAt)
	}
	return nil
}

func cmdChat(args []string) error {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	question := fs.String("question", "", "只问一个问题")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if client == nil {
		return fmt.Errorf("未配置 API key")
	}
	agent := memory.NewChatAgent(db, client)
	if *question != "" {
		result, err := agent.Ask(*question)
		if err != nil {
			return err
		}
		fmt.Println(result.Answer)
		if len(result.Citations) > 0 {
			fmt.Print("依据记忆：")
			for _, c := range result.Citations {
				fmt.Printf("[%d] %s ", c.ID, c.Title)
			}
			fmt.Println()
		}
		return nil
	}
	fmt.Println("MemoryCopilot（只读）。输入问题，Ctrl+C 退出。")
	for {
		fmt.Print("你：")
		var question string
		if _, err := fmt.Scanln(&question); err != nil {
			return nil
		}
		result, err := agent.Ask(question)
		if err != nil {
			fmt.Println("出错：" + err.Error())
			continue
		}
		fmt.Println(result.Answer)
	}
}

// cmdChatCap 滚动读取当前前台聊天窗口，按本地重要度筛选后预览或写入。
func cmdChatCap(args []string) error {
	fs := flag.NewFlagSet("chatcap", flag.ContinueOnError)
	minScore := fs.Float64("min", 0.3, "最低重要度阈值")
	maxPages := fs.Int("max-pages", 30, "最大滚动页数")
	write := fs.Bool("write", false, "预览后直接写入记忆（默认只预览）")
	backend := fs.String("ocr-backend", "local", "local/umi/windows")
	engineName := fs.String("ocr-engine", "auto", "paddle/rapid/auto")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()

	var engine interface {
		RecognizePNG([]byte) (string, error)
	}
	var local *ocr.Engine
	switch *backend {
	case "umi":
		engine = ocr.NewUmi("")
	case "windows":
		engine = ocr.NewWindows()
	default:
		name, dir := *engineName, ""
		if name == "" || name == "auto" {
			name, dir, err = ocr.ResolveAuto()
		} else if name != "windows" {
			name, dir, err = ocr.ResolveEngineDir(name, "")
		}
		if err != nil {
			return err
		}
		if name == "windows" {
			fmt.Fprintln(os.Stderr, "未找到本地 OCR 引擎，回退 Windows 系统 OCR")
			engine = ocr.NewWindows()
			break
		}
		local = ocr.New(name, dir, true, 0)
		if err := local.Start(); err != nil {
			return err
		}
		defer local.Close()
		engine = local
	}

	info, err := capture.ForegroundWindowInfo()
	if err != nil {
		return err
	}
	if info == nil {
		return fmt.Errorf("没有可读取的前台窗口，请先把微信/QQ 聊天窗口切到前台")
	}
	scan := &capture.ScrollScan{OCREngine: engine, MinChars: 6,
		Exclusions: capture.LoadExclusions("", nil, nil)}
	res, err := scan.ScrollForWindow(*info, capture.ScrollOptions{MaxPages: *maxPages, DryRun: true, RestoreBottom: true, ContentLeftRatio: 0.3, LastFrames: 2})
	if err != nil {
		return err
	}
	cands := chatsift.CandidatesFromCaptures(res.Captures, *minScore, chatsift.DefaultRules())
	fmt.Printf("窗口：%s；页数：%d；字符：%d；候选：%d\n", info.Title, res.Pages, res.Chars, len(cands))
	for _, c := range cands {
		fmt.Printf("[%.2f] %s\n", c.Importance, c.Text)
	}
	if *write && len(cands) > 0 {
		written := 0
		for _, c := range cands {
			r, ierr := capture.IngestCapturedText(db, c.Text, "chat", capture.IngestOptions{Dedup: true, MinChars: 6})
			if ierr == nil && r.SegmentID > 0 {
				written++
			}
		}
		fmt.Printf("已写入 %d 条\n", written)
	}
	return nil
}

// cmdImportChat 导入微信/QQ 导出的聊天记录文件，按重要度筛选后预览或写入。
func cmdImportChat(args []string) error {
	fs := flag.NewFlagSet("importchat", flag.ContinueOnError)
	minScore := fs.Float64("min", 0.3, "最低重要度阈值")
	write := fs.Bool("write", false, "预览后直接写入记忆")
	flagArgs, rest := splitFlags(fs, args)
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(rest) == 0 {
		return fmt.Errorf("用法：amc importchat <file.txt|.html|.mht> [--min 0.3] [--write]")
	}
	// 与 GUI 的 ImportChatFile 保持同一口径（原先 CLI 入口没有敏感路径检查）。
	if pathguard.IsSecretPath(rest[0]) {
		return fmt.Errorf("出于安全，拒绝导入该路径（疑似敏感文件）")
	}
	res, err := chatimport.ParseFile(rest[0])
	if err != nil {
		return err
	}
	cands := chatimport.Filter(res.Messages, *minScore)
	fmt.Printf("标题：%s；解析 %d 条消息；候选 %d 条\n", res.Title, res.Parsed, len(cands))
	for _, c := range cands {
		fmt.Printf("[%.2f] %s\n", c.Importance, c.Text)
	}
	if *write && len(cands) > 0 {
		db, _, err := connect()
		if err != nil {
			return err
		}
		defer db.Close()
		written := 0
		for _, c := range cands {
			r, ierr := capture.IngestCapturedText(db, c.Text, "chat", capture.IngestOptions{Dedup: true, MinChars: 6})
			if ierr == nil && r.SegmentID > 0 {
				written++
			}
		}
		fmt.Printf("已写入 %d 条\n", written)
	}
	return nil
}

// cmdWeChat 直接读取微信本地聊天库（高风险：读进程内存取密钥、解密本地库）。
// 子命令：detect / sessions / messages。
func cmdWeChat(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：amc wechat <detect|sessions|messages> [--dir 数据目录] …")
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("wechat", flag.ContinueOnError)
	dir := fs.String("dir", "", "微信 xwechat_files 或 db_storage 目录（留空自动探测）")
	limit := fs.Int("limit", 30, "条数上限")
	minScore := fs.Float64("min", 0.3, "最低重要度（本地筛选）")
	write := fs.Bool("write", false, "把筛选后的候选写入记忆（脱敏 + 指纹去重）")
	yes := fs.Bool("yes", false, "确认高风险操作（读进程内存取密钥并解密本地库）")
	flagArgs, pos := splitFlags(fs, rest)
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}

	fmt.Fprintln(os.Stderr, "⚠ 高风险：本命令会读取正在运行的微信进程内存以提取数据库密钥，并解密本机聊天库副本。")

	if sub == "detect" {
		p := wechatdb.DetectDBDir(*dir)
		fmt.Printf("找到：%v\n数据目录：%s\n说明：%s\n", p.Found, p.DBDir, p.Detail)
		return nil
	}

	// sessions/messages 涉及读进程内存与解密，必须显式 --yes 确认（GUI 有二次确认弹窗，CLI 用参数等价）。
	if !*yes {
		fmt.Fprintln(os.Stderr, "\n  此操作能读到全部历史消息。仅限备份与分析你本人账号的数据；")
		fmt.Fprintln(os.Stderr, "  请勿用于获取他人聊天记录。解密副本在命令结束时删除，密钥不落盘。")
		fmt.Fprintln(os.Stderr, "  解密与读取不联网；如后续使用 AI 摘要，文本会发送到你配置的模型服务商。")
		fmt.Fprintln(os.Stderr, "  确认执行请在命令后追加 --yes，例如：amc wechat sessions --yes")
		return fmt.Errorf("高风险操作未确认（缺少 --yes）")
	}

	reader, err := wechatdb.Open(*dir, func(s string) { fmt.Println("·", s) })
	if err != nil {
		return err
	}
	defer reader.Close()

	switch sub {
	case "sessions":
		sess, err := reader.Sessions("", *limit)
		if err != nil {
			return err
		}
		fmt.Printf("会话 %d 个：\n", len(sess))
		for _, s := range sess {
			fmt.Printf("  %s\t%s\t%s\n", s.Username, s.Nickname, s.LastTime)
		}
		return nil
	case "messages":
		if len(pos) == 0 {
			return fmt.Errorf("用法：amc wechat messages <talker wxid> [--limit 30] [--min 0.3] [--write]")
		}
		msgs, err := reader.Messages(pos[0], "", *limit, 0, 0)
		if err != nil {
			return err
		}
		lines := make([]string, 0, len(msgs))
		for _, m := range msgs {
			if m.Type == 10000 || strings.TrimSpace(m.Content) == "" {
				continue
			}
			fmt.Printf("[%s] %s：%s\n", m.Time, m.Sender, m.Content)
			lines = append(lines, m.Content)
		}
		cands := chatsift.CandidatesFromCaptures(lines, *minScore, chatsift.DefaultRules())
		fmt.Printf("\n本地筛选：候选 %d 条（阈值 %.2f）\n", len(cands), *minScore)
		for _, c := range cands {
			fmt.Printf("  [%.2f] %s\n", c.Importance, c.Text)
		}
		if *write && len(cands) > 0 {
			db, err := store.Connect(config.DBPath())
			if err != nil {
				return err
			}
			defer db.Close()
			written := 0
			for _, c := range cands {
				r, ierr := capture.IngestCapturedText(db, c.Text, "chat", capture.IngestOptions{Dedup: true, MinChars: 6})
				if ierr == nil && r.SegmentID > 0 {
					written++
				}
			}
			fmt.Printf("已写入记忆 %d 条（脱敏后）\n", written)
		}
		return nil
	default:
		return fmt.Errorf("未知子命令：%s（支持 detect / sessions / messages）", sub)
	}
}

// cmdQQ 直接读取 QQ(NTQQ) 本地聊天库（高风险：读进程内存取密钥、解密本地库）。
// 子命令：detect / sessions / messages。
func cmdQQ(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：amc qq <detect|sessions|messages> [--dir 数据目录] …")
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("qq", flag.ContinueOnError)
	dir := fs.String("dir", "", "Tencent Files 或 nt_db 目录（留空自动探测）")
	limit := fs.Int("limit", 30, "条数上限")
	minScore := fs.Float64("min", 0.3, "最低重要度（本地筛选）")
	write := fs.Bool("write", false, "把筛选后的候选写入记忆（脱敏 + 指纹去重）")
	yes := fs.Bool("yes", false, "确认高风险操作（读进程内存取密钥并解密本地库）")
	flagArgs, pos := splitFlags(fs, rest)
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}

	fmt.Fprintln(os.Stderr, "⚠ 高风险：本命令会读取正在运行的 QQ 进程内存以提取数据库密钥，并解密本机聊天库副本。")

	if sub == "detect" {
		p := qqdb.DetectDBDir(*dir)
		fmt.Printf("找到：%v\n数据目录：%s\n账号：%s\n说明：%s\n", p.Found, p.DBDir, p.Account, p.Detail)
		return nil
	}

	// sessions/messages 涉及读进程内存与解密，必须显式 --yes 确认（与 GUI 二次确认等价）。
	if !*yes {
		fmt.Fprintln(os.Stderr, "\n  此操作能读到全部历史消息。仅限备份与分析你本人账号的数据；")
		fmt.Fprintln(os.Stderr, "  请勿用于获取他人聊天记录。解密副本在命令结束时删除，密钥不落盘。")
		fmt.Fprintln(os.Stderr, "  解密与读取不联网；如后续使用 AI 摘要，文本会发送到你配置的模型服务商。")
		fmt.Fprintln(os.Stderr, "  确认执行请在命令后追加 --yes，例如：amc qq sessions --yes")
		return fmt.Errorf("高风险操作未确认（缺少 --yes）")
	}

	reader, err := qqdb.Open(*dir, func(s string) { fmt.Println("·", s) })
	if err != nil {
		return err
	}
	defer reader.Close()

	switch sub {
	case "sessions":
		sess, err := reader.Sessions(*limit)
		if err != nil {
			return err
		}
		fmt.Printf("会话 %d 个：\n", len(sess))
		for _, s := range sess {
			fmt.Printf("  %s\t%s\t%s\t%s\n", s.Title, s.Talker, s.LastTime, s.LastMsg)
		}
		return nil
	case "messages":
		if len(pos) == 0 {
			return fmt.Errorf("用法：amc qq messages <talker> [--limit 30] [--min 0.3] [--write]")
		}
		msgs, err := reader.Messages(pos[0], *limit)
		if err != nil {
			return err
		}
		lines := make([]string, 0, len(msgs))
		for _, m := range msgs {
			if strings.TrimSpace(m.Content) == "" {
				continue
			}
			fmt.Printf("[%s] %s：%s\n", m.Time, m.Sender, m.Content)
			lines = append(lines, m.Content)
		}
		cands := chatsift.CandidatesFromCaptures(lines, *minScore, chatsift.DefaultRules())
		fmt.Printf("\n本地筛选：候选 %d 条（阈值 %.2f）\n", len(cands), *minScore)
		for _, c := range cands {
			fmt.Printf("  [%.2f] %s\n", c.Importance, c.Text)
		}
		if *write && len(cands) > 0 {
			db, err := store.Connect(config.DBPath())
			if err != nil {
				return err
			}
			defer db.Close()
			written := 0
			for _, c := range cands {
				r, ierr := capture.IngestCapturedText(db, c.Text, "chat", capture.IngestOptions{Dedup: true, MinChars: 6})
				if ierr == nil && r.SegmentID > 0 {
					written++
				}
			}
			fmt.Printf("已写入记忆 %d 条（脱敏后）\n", written)
		}
		return nil
	default:
		return fmt.Errorf("未知子命令：%s（支持 detect / sessions / messages）", sub)
	}
}

func cmdOCR(args []string) error {
	fs := flag.NewFlagSet("ocr", flag.ContinueOnError)
	engine := fs.String("engine", "auto", "auto/paddle/rapid/windows/umi")
	install := fs.Bool("install", false, "把外部引擎复制为项目私有引擎")
	paddleFrom := fs.String("paddle-from", "", "PaddleOCR-json 源目录（通常是 Umi-OCR 插件目录）")
	rapidFrom := fs.String("rapid-from", "", "RapidOCR-json 源目录")
	listEngines := fs.Bool("list-engines", false, "列出已安装的本地引擎")
	deploy := fs.String("deploy", "", "下载并部署 rapid/paddle 引擎")
	url := fs.String("url", "", "自定义引擎包地址（镜像）")
	from := fs.String("from", "", "本地引擎目录（配合 --deploy 复制）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *deploy != "" {
		report, err := ocr.Deploy(ocr.DeployOptions{
			Engine: *deploy, URL: *url, Dir: *from,
			Progress: func(stage string, done, total int64) {
				if stage != "download" || total <= 0 {
					return
				}
				fmt.Fprintf(os.Stderr, "\r下载中 %3d%%  %d/%d MB", done*100/total, done/1048576, total/1048576)
			},
		})
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr)
		return printJSON(report)
	}
	if *listEngines {
		return printJSON(map[string]any{"engines": ocr.InstalledEngines()})
	}
	if *install {
		if *paddleFrom == "" && *rapidFrom == "" {
			return fmt.Errorf("需要 --paddle-from 或 --rapid-from")
		}
		reports := make([]ocr.InstallReport, 0, 2)
		if *paddleFrom != "" {
			report, err := ocr.InstallEngine("paddle", *paddleFrom)
			if err != nil {
				return err
			}
			reports = append(reports, report)
		}
		if *rapidFrom != "" {
			report, err := ocr.InstallEngine("rapid", *rapidFrom)
			if err != nil {
				return err
			}
			reports = append(reports, report)
		}
		return printJSON(reports)
	}
	info, err := ocr.Check(*engine, "")
	if err != nil {
		return err
	}
	return printJSON(info)
}

func cmdScreen(args []string) error {
	fs := flag.NewFlagSet("screen", flag.ContinueOnError)
	once := fs.Bool("once", false, "只采集一次")
	selfTest := fs.Bool("self-test", false, "自检截图与 OCR")
	dryRun := fs.Bool("dry-run", false, "不写库")
	fullScreen := fs.Bool("full-screen", false, "读取整屏（隐私风险更高）")
	interval := fs.Int("interval", 2, "轮询间隔秒")
	engineName := fs.String("ocr-engine", "auto", "paddle/rapid/auto")
	backend := fs.String("ocr-backend", "local", "local/umi/windows")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()

	var engine interface {
		RecognizePNG([]byte) (string, error)
	}
	var local *ocr.Engine
	switch *backend {
	case "umi":
		engine = ocr.NewUmi("")
	case "windows":
		engine = ocr.NewWindows()
	default:
		name, dir := *engineName, ""
		if name == "" || name == "auto" {
			var rerr error
			name, dir, rerr = ocr.ResolveAuto()
			if rerr != nil {
				return rerr
			}
		} else if name != "windows" {
			var rerr error
			name, dir, rerr = ocr.ResolveEngineDir(name, "")
			if rerr != nil {
				return rerr
			}
		}
		if name == "windows" {
			fmt.Fprintln(os.Stderr, "未找到可用的本地 OCR 引擎，已回退 Windows 系统 OCR")
			engine = ocr.NewWindows()
			break
		}
		local = ocr.New(name, dir, true, 0)
		if err := local.Start(); err != nil {
			return err
		}
		defer local.Close()
		engine = local
	}

	reader := &capture.Reader{
		DB: db, OCREngine: engine,
		Exclusions: capture.LoadExclusions("", nil, nil),
		FullScreen: *fullScreen,
		DryRun:     *dryRun, Interval: time.Duration(*interval) * time.Second,
	}
	if *once || *selfTest {
		status, result := reader.CaptureOnce()
		fmt.Println("状态：" + status)
		if result != nil {
			return printJSON(result)
		}
		return nil
	}
	fmt.Println("屏幕采集中，按 Ctrl+C 停止。")
	return reader.Run(context.Background(), func(status string, result *capture.IngestResult) {
		fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), status)
		if result != nil && result.MaskedText != "" {
			fmt.Println(result.MaskedText)
		}
	})
}

func cmdUsage(args []string) error {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	since := fs.String("since", time.Now().AddDate(0, 0, -6).Format("2006-01-02"), "开始日期 YYYY-MM-DD")
	task := fs.String("task", "", "只统计某个任务")
	csvOut := fs.Bool("csv", false, "输出 CSV")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := usagepkg.Since(db, *since)
	if err != nil {
		return err
	}
	want := strings.TrimSpace(*task)
	filtered := rows[:0]
	for _, r := range rows {
		if want == "" || r.Task == want {
			filtered = append(filtered, r)
		}
	}
	if *csvOut {
		fmt.Print(usagepkg.CSV(filtered))
		return nil
	}
	if len(filtered) == 0 {
		fmt.Println("没有用量记录")
		return nil
	}
	fmt.Printf("%-10s  %-10s  %-22s  %10s  %10s  %6s\n", "DATE", "TASK", "MODEL", "INPUT", "OUTPUT", "CALLS")
	for _, r := range filtered {
		fmt.Printf("%-10s  %-10s  %-22s  %10d  %10d  %6d\n",
			r.Date, r.Task, r.Model, r.Input, r.Output, r.Calls)
	}
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	restore := fs.String("restore", "", "从备份 zip 恢复（请先退出 GUI）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*restore) != "" {
		return restoreFromCLI(*restore)
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.QuickCheck(db); err != nil {
		return fmt.Errorf("数据库自检失败，可用 amc doctor --restore <备份.zip> 恢复: %w", err)
	}
	fmt.Println("数据库自检：ok")
	dir := filepath.Join(filepath.Dir(config.DBPath()), "backups")
	entries, _ := os.ReadDir(dir)
	shown := 0
	for i := len(entries) - 1; i >= 0 && shown < 7; i-- {
		name := entries[i].Name()
		isBackup := strings.HasPrefix(name, "amc-backup-") || strings.HasPrefix(name, "amc-auto-backup-")
		if isBackup &&
			(strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, backup.EncryptedExt)) {
			fmt.Println("备份：", filepath.Join(dir, name))
			shown++
		}
	}
	if shown == 0 {
		fmt.Println("备份：暂无")
	}
	return nil
}

func restoreFromCLI(path string) error {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("amc-cli-restore-%d.db", time.Now().UnixNano()))
	defer os.Remove(tmp)
	pass := strings.TrimSpace(os.Getenv("AMC_BACKUP_PASSPHRASE"))
	if err := backup.ExtractBackup(path, tmp, pass); err != nil {
		if errors.Is(err, backup.ErrNeedPassword) {
			return fmt.Errorf("这是加密备份，请设置环境变量 AMC_BACKUP_PASSPHRASE 后重试")
		}
		return err
	}
	dbPath := config.DBPath()
	auto := ""
	if db, err := store.Connect(dbPath); err == nil {
		if res, err := backup.Create(db, config.RootDir(), dbPath); err == nil {
			auto = res.Path
		}
		_ = db.Close()
	} else {
		fmt.Println("提示：当前库无法打开，跳过恢复前自动备份")
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.Rename(tmp, dbPath); err != nil {
		return fmt.Errorf("替换数据库失败: %w", err)
	}
	if err := store.CheckFile(dbPath); err != nil {
		return fmt.Errorf("恢复后校验失败: %w", err)
	}
	fmt.Println("恢复完成：", dbPath)
	if auto != "" {
		fmt.Println("恢复前备份：", auto)
	}
	return nil
}

func cmdStats(args []string) error {
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	var stats struct {
		Nodes         int `json:"nodes"`
		Active        int `json:"active"`
		Due           int `json:"due"`
		Pending       int `json:"pending_segments"`
		Documents     int `json:"pending_documents"`
		CardsToday    int `json:"cards_today"`
		CardsTomorrow int `json:"cards_tomorrow"`
	}
	today := time.Now().Format("2006-01-02")
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	_ = db.QueryRow("SELECT COUNT(*) FROM node").Scan(&stats.Nodes)
	_ = db.QueryRow("SELECT COUNT(*) FROM node WHERE status='active' AND type!='day'").Scan(&stats.Active)
	_ = db.QueryRow(
		"SELECT COUNT(*) FROM node WHERE status='active' AND due_at IS NOT NULL AND due_at<=? AND type NOT IN ('day','todo')",
		today).Scan(&stats.Due)
	_ = db.QueryRow("SELECT COUNT(*) FROM segment WHERE processed=0").Scan(&stats.Pending)
	_ = db.QueryRow("SELECT COUNT(*) FROM document WHERE status='pending'").Scan(&stats.Documents)
	_ = db.QueryRow("SELECT COUNT(*) FROM daily_card WHERE review_date=?", today).Scan(&stats.CardsToday)
	_ = db.QueryRow("SELECT COUNT(*) FROM daily_card WHERE review_date=?", tomorrow).Scan(&stats.CardsTomorrow)
	return printJSON(stats)
}

func cmdTranscribe(args []string) error {
	fs := flag.NewFlagSet("transcribe", flag.ContinueOnError)
	wav := fs.String("wav", "", "16 kHz 单声道 16-bit WAV")
	model := fs.String("model", "", "Vosk 模型目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !asr.Available() {
		return asr.ErrUnavailable
	}
	if *wav == "" {
		return fmt.Errorf("需要 --wav")
	}
	if *model == "" {
		*model = filepath.Join(config.RootDir(), "models", "vosk-model-small-cn-0.22")
	}
	text, err := asr.TranscribeWAV(*wav, *model)
	if err != nil {
		return err
	}
	fmt.Println(text)
	return nil
}

func cmdRecord(args []string) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	model := fs.String("model", "", "Vosk 模型目录")
	source := fs.String("source", "microphone", "microphone/system/both")
	seconds := fs.Int("seconds", 0, "运行秒数，0 表示直到 Ctrl+C")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !asr.Available() {
		return asr.ErrUnavailable
	}
	if *model == "" {
		*model = filepath.Join(config.RootDir(), "models", "vosk-model-small-cn-0.22")
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	rec, err := asr.StartRecordingSource(*source, *model, func(kind, text string) {
		result, err := capture.IngestCapturedText(db, text, kind,
			capture.IngestOptions{Dedup: true})
		if err != nil {
			fmt.Println("入库失败：" + err.Error())
			return
		}
		fmt.Printf("[%s] %s\n", result.Action, result.MaskedText)
	})
	if err != nil {
		return err
	}
	fmt.Println("录音中，按 Ctrl+C 停止。")
	if *seconds > 0 {
		time.Sleep(time.Duration(*seconds) * time.Second)
		rec.Stop()
		return nil
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	<-ch
	rec.Stop()
	return nil
}

func cmdDemo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	dbPath := fs.String("db", "", "演示数据库路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dbPath == "" {
		*dbPath = filepath.Join(config.RootDir(), "data", "demo.db")
	}
	db, err := store.Connect(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	count, err := demo.Seed(db)
	if err != nil {
		return err
	}
	fmt.Printf("演示数据已写入 %s（%d 个节点）\n", *dbPath, count)
	return nil
}

// cmdIndex 展示某日的摘要索引与当日卡片；--backfill 回填缺失的 node_ids。
func cmdIndex(args []string) error {
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	date := fs.String("date", time.Now().Format("2006-01-02"), "查询日期")
	backfill := fs.Bool("backfill", false, "回填 daily_summary 的 node_ids")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()

	if *backfill {
		n, err := backfillIndex(db)
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"backfilled_days": n})
	}

	var summary, topics, nodeIDs string
	err = db.QueryRow(
		"SELECT summary, topics, node_ids FROM daily_summary WHERE date = ?", *date,
	).Scan(&summary, &topics, &nodeIDs)
	if err == sql.ErrNoRows {
		return printJSON(map[string]any{"date": *date, "summary": "", "message": "该日期暂无摘要"})
	}
	if err != nil {
		return err
	}
	cards := []map[string]any{}
	rows, err := db.Query(
		"SELECT node_id, card_type, question, answer FROM daily_card WHERE review_date = ? ORDER BY node_id",
		*date,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var nodeID int64
		var cardType, question, answer string
		if err := rows.Scan(&nodeID, &cardType, &question, &answer); err != nil {
			return err
		}
		cards = append(cards, map[string]any{
			"node_id": nodeID, "card_type": cardType,
			"question": question, "answer": answer,
		})
	}
	return printJSON(map[string]any{
		"date": *date, "summary": summary, "topics": topics,
		"node_ids": nodeIDs, "cards": cards,
	})
}

// backfillIndex 为 daily_summary 回填当日创建的 node 编号。
func backfillIndex(db *sql.DB) (int, error) {
	rows, err := db.Query("SELECT date FROM daily_summary ORDER BY date")
	if err != nil {
		return 0, err
	}
	var dates []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return 0, err
		}
		dates = append(dates, d)
	}
	rows.Close()

	filled := 0
	for _, date := range dates {
		idRows, err := db.Query(
			"SELECT id FROM node WHERE status = 'active' AND substr(created_at, 1, 10) = ? ORDER BY id",
			date,
		)
		if err != nil {
			return filled, err
		}
		ids := make([]int64, 0, 8)
		for idRows.Next() {
			var id int64
			if err := idRows.Scan(&id); err != nil {
				idRows.Close()
				return filled, err
			}
			ids = append(ids, id)
		}
		idRows.Close()
		payload, err := json.Marshal(ids)
		if err != nil {
			return filled, err
		}
		if _, err := db.Exec(
			"UPDATE daily_summary SET node_ids = ? WHERE date = ?", string(payload), date,
		); err != nil {
			return filled, err
		}
		filled++
	}
	return filled, nil
}

// cmdAudio 列出可用的录音设备。
func cmdAudio(args []string) error {
	fs := flag.NewFlagSet("audio", flag.ContinueOnError)
	list := fs.Bool("list-devices", false, "列出录音设备")
	// 兼容 --list 写法
	listShort := fs.Bool("list", false, "列出录音设备")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*list && !*listShort {
		return fmt.Errorf("请使用 --list-devices")
	}
	devices, err := asr.ListDevices()
	if err != nil {
		return err
	}
	if devices == nil {
		devices = []string{}
	}
	return printJSON(map[string]any{
		"available": asr.Available(), "count": len(devices), "devices": devices,
	})
}

// cmdLogs 打印运行日志尾部，便于无界面排障。

// cmdEmbed 管理本地语义向量：查看状态、下载运行时/模型、回填向量。
func cmdEmbed(args []string) error {
	fs := flag.NewFlagSet("embed", flag.ContinueOnError)
	download := fs.Bool("download", false, "下载 llama.cpp 运行时与中文语义模型")
	_ = fs.Bool("status", false, "查看语义检索状态（默认行为）")
	backfill := fs.Bool("backfill", false, "为待处理节点生成向量")
	limit := fs.Int("limit", 64, "单次回填上限")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mgr := embed.NewManager()
	defer mgr.Stop()

	if *download {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		if err := mgr.Install(ctx, func(step string) { fmt.Fprintln(os.Stderr, step) }); err != nil {
			return err
		}
	}

	db, _, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()

	result := map[string]any{
		"runtime_ready": embed.RuntimeReady(),
		"model_ready":   embed.ModelReady(),
		"runtime_dir":   embed.RuntimeDir(),
		"model_path":    embed.ModelPath(),
	}
	embedded, pending, err := embed.Counts(db, embed.ModelName)
	if err != nil {
		return err
	}
	result["embedded"] = embedded
	result["pending"] = pending

	if *backfill {
		if !embed.RuntimeReady() || !embed.ModelReady() {
			return embed.ErrNotReady
		}
		nodes, err := embed.Pending(db, embed.ModelName, *limit)
		if err != nil {
			return err
		}
		if len(nodes) > 0 {
			texts := make([]string, len(nodes))
			for i, n := range nodes {
				texts[i] = embed.DocumentText(embed.NodeText{
					ID: n.ID, Title: n.Title, Summary: n.Summary, Content: n.Content,
				})
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			vecs, err := mgr.Embed(ctx, texts)
			if err != nil {
				return err
			}
			saved := make(map[int64][]float32, len(nodes))
			for i, n := range nodes {
				saved[n.ID] = vecs[i]
			}
			if err := embed.SaveVectors(db, embed.ModelName, saved); err != nil {
				return err
			}
		}
		embedded, pending, _ = embed.Counts(db, embed.ModelName)
		result["backfilled"] = len(nodes)
		result["embedded"] = embedded
		result["pending"] = pending
	}
	return printJSON(result)
}

func cmdLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	lines := fs.Int("lines", 60, "行数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	entries := logging.Tail(*lines)
	if len(entries) == 0 {
		fmt.Println("暂无日志。")
		return nil
	}
	for _, line := range entries {
		fmt.Println(line)
	}
	return nil
}

// splitFlags 把参数拆成 flag 与位置参数，支持"位置参数在前"的写法。
func splitFlags(fs *flag.FlagSet, args []string) (flagArgs, positional []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		name := strings.TrimLeft(arg, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		isBool := false
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			isBool = true
		}
		if !isBool && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return flagArgs, positional
}

func cmdDoc(args []string) error {
	fs := flag.NewFlagSet("doc", flag.ContinueOnError)
	prompt := fs.String("prompt", "", "写作需求")
	kind := fs.String("kind", docgen.KindSummary, "文档类型：summary/report/outline/blog/faq")
	query := fs.String("query", "", "按关键词挑记忆")
	ids := fs.String("ids", "", "指定节点 id，逗号分隔")
	from := fs.String("from", "", "起始日期 YYYY-MM-DD")
	to := fs.String("to", "", "结束日期 YYYY-MM-DD")
	out := fs.String("out", "", "输出文件（不给就打印到终端）")
	maxNodes := fs.Int("max-nodes", 30, "最多使用多少个节点")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*prompt) == "" {
		return fmt.Errorf("请用 --prompt 描述你要什么文档")
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	if client == nil {
		return fmt.Errorf("未配置 API key")
	}
	req := docgen.Request{
		Kind: *kind, Requirement: *prompt, Query: *query,
		DateFrom: *from, DateTo: *to, MaxNodes: *maxNodes,
		Today: time.Now().Format("2006-01-02"),
	}
	for _, part := range strings.Split(*ids, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var id int64
		if _, err := fmt.Sscanf(part, "%d", &id); err == nil {
			req.NodeIDs = append(req.NodeIDs, id)
		}
	}
	result, err := docgen.Generate(db, client, req)
	if err != nil {
		return err
	}
	if *out == "" {
		fmt.Println(result.Markdown)
		return nil
	}
	content := result.Markdown
	if strings.HasSuffix(strings.ToLower(*out), ".html") {
		content = handwriting.RenderHTML(handwriting.Options{
			Title: result.Title, Markdown: result.Markdown,
			Date: time.Now().Format("2006-01-02"),
		})
	}
	if err := os.WriteFile(*out, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("已保存：%s（%d 个节点，上下文 %d 字）\n", *out, len(result.NodeIDs), result.ContextChars)
	return nil
}

func cmdHandwriting(args []string) error {
	fs := flag.NewFlagSet("handwriting", flag.ContinueOnError)
	out := fs.String("out", "", "输出 HTML 路径（默认打印到终端）")
	paper := fs.String("paper", "lined", "纸张：lined/grid/plain")
	title := fs.String("title", "", "标题（默认取文内一级标题）")
	date := fs.String("date", "", "日期（默认今天）")
	font := fs.String("font", "", "指定手写体字体名")
	// 允许 amc handwriting note.md --out x.html：先分离 flag 与位置参数
	flagArgs, rest := splitFlags(fs, args)
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(rest) == 0 {
		return fmt.Errorf("用法：amc handwriting <notes.md> [--out note.html]")
	}
	data, err := os.ReadFile(rest[0])
	if err != nil {
		return err
	}
	if *date == "" {
		*date = time.Now().Format("2006-01-02")
	}
	html := handwriting.RenderHTML(handwriting.Options{
		Title: *title, Markdown: string(data), Paper: *paper, Font: *font, Date: *date,
	})
	if *out == "" {
		fmt.Println(html)
		return nil
	}
	if err := os.WriteFile(*out, []byte(html), 0o644); err != nil {
		return err
	}
	fmt.Printf("手写笔记已导出：%s\n", *out)
	return nil
}
