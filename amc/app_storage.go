package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/backup"
	"amc/internal/config"
	"amc/internal/logging"
	"amc/internal/ocr"
)

// StorageEntry 是一类可查看/清理的磁盘占用。
type StorageEntry struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
	Clean bool   `json:"cleanable"`
	Note  string `json:"note"`
}

func dirSize(path string) (int64, int) {
	var total int64
	files := 0
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		total += info.Size()
		files++
		return nil
	})
	return total, files
}

func pathStats(path string) (int64, int) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, 0
	}
	if !st.IsDir() {
		return st.Size(), 1
	}
	return dirSize(path)
}

// StorageAudit 统计数据库、备份、日志、模型与引擎的占用。
func (a *App) StorageAudit() []StorageEntry {
	root := config.RootDir()
	dbPath := config.DBPath()
	dbBytes := int64(0)
	dbFiles := 0
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		b, n := pathStats(p)
		dbBytes += b
		dbFiles += n
	}
	backupsDir := filepath.Join(root, "data", "backups")
	backupsBytes, backupsFiles := dirSize(backupsDir)
	logsDir := filepath.Join(root, "data")
	logBytes, logFiles := pathStats(filepath.Join(logsDir, "app.log"))
	rot, rotN := pathStats(filepath.Join(logsDir, "app.log.1"))
	logBytes += rot
	logFiles += rotN
	runtimeBytes, runtimeFiles := dirSize(filepath.Join(root, "data", "llama-runtime"))
	modelsBytes, modelsFiles := dirSize(filepath.Join(root, "models"))
	engineBytes, engineFiles := dirSize(ocr.EnginesDir())
	legacyBytes, legacyFiles := legacyBackupStats(root)

	return []StorageEntry{
		{Key: "db", Label: "记忆数据库", Path: dbPath, Bytes: dbBytes, Files: dbFiles, Clean: false, Note: "核心数据，不可清理；可用备份迁移"},
		{Key: "backups", Label: "本地备份", Path: backupsDir, Bytes: backupsBytes, Files: backupsFiles, Clean: true, Note: "自动备份保留最近 7 份，手动备份不自动删"},
		{Key: "logs", Label: "运行日志", Path: filepath.Join(logsDir, "app.log"), Bytes: logBytes, Files: logFiles, Clean: true, Note: "仅用于排查问题，清理不影响功能"},
		{Key: "runtime", Label: "语义运行时", Path: filepath.Join(root, "data", "llama-runtime"), Bytes: runtimeBytes, Files: runtimeFiles, Clean: false, Note: "卸载语义模型时可一并移除"},
		{Key: "models", Label: "模型文件", Path: filepath.Join(root, "models"), Bytes: modelsBytes, Files: modelsFiles, Clean: false, Note: "语义/语音模型，请在模型卡片里卸载"},
		{Key: "engines", Label: "OCR 引擎", Path: ocr.EnginesDir(), Bytes: engineBytes, Files: engineFiles, Clean: false, Note: "请在模型卡片里卸载"},
		{Key: "legacy", Label: "旧版本安装文件", Path: filepath.Join(root, "amc.exe.bak-*"), Bytes: legacyBytes, Files: legacyFiles, Clean: true, Note: "升级前的旧 amc.exe 备份，删除不影响当前版本与数据"},
	}
}

// legacyBackupStats 统计安装目录里升级时留下的 amc.exe.bak-* 备份。
func legacyBackupStats(root string) (int64, int) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, 0
	}
	var total int64
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "amc.exe.bak-") {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
			n++
		}
	}
	return total, n
}

// CleanStorage 清理指定类别（logs/backups），返回释放字节数。
func (a *App) CleanStorage(targets []string) (int64, error) {
	var freed int64
	root := config.RootDir()
	for _, t := range targets {
		switch strings.TrimSpace(t) {
		case "logs":
			for _, p := range []string{filepath.Join(root, "data", "app.log.1")} {
				if b, _ := pathStats(p); b > 0 {
					if err := os.Remove(p); err == nil {
						freed += b
					}
				}
			}
		case "backups":
			dir := filepath.Join(root, "data", "backups")
			before := sizeBackupDir(dir)
			if _, err := backup.Prune(dir, "amc-auto-backup-", 7); err != nil {
				return freed, err
			}
			after := sizeBackupDir(dir)
			if before > after {
				freed += before - after
			}
		case "legacy":
			entries, err := os.ReadDir(root)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.IsDir() || !strings.HasPrefix(e.Name(), "amc.exe.bak-") {
					continue
				}
				p := filepath.Join(root, e.Name())
				if info, ierr := e.Info(); ierr == nil {
					if os.Remove(p) == nil {
						freed += info.Size()
					}
				}
			}
		}
	}
	logging.Info("存储清理完成，释放 %d 字节", freed)
	return freed, nil
}

func sizeBackupDir(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !(strings.HasSuffix(e.Name(), ".zip") || strings.HasSuffix(e.Name(), backup.EncryptedExt)) {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// applyCleanupPolicy 按设置里的策略决定是否在该时机清理日志/备份。
func (a *App) applyCleanupPolicy(stage string) {
	s := a.loadSettings()
	policy := strings.TrimSpace(s.CleanupPolicy)
	if policy == "" || policy == "off" {
		return
	}
	if stage == "startup" && policy != "startup" {
		return
	}
	if stage == "tick" && policy != "daily" && policy != "weekly" {
		return
	}
	today := time.Now().Format("2006-01-02")
	if s.CleanupLast == today {
		return
	}
	if policy == "weekly" {
		if t, err := time.Parse("2006-01-02", s.CleanupLast); err == nil && time.Since(t) < 7*24*time.Hour {
			return
		}
	}
	targets := s.CleanupTargets
	if len(targets) == 0 {
		targets = []string{"logs", "backups"}
	}
	if _, err := a.CleanStorage(targets); err != nil {
		logging.Warn("自动清理失败：%v", err)
		return
	}
	s.CleanupLast = today
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if err := a.writeSettingsFile(s); err != nil {
		logging.Warn("记录清理时间失败：%v", err)
	}
}
