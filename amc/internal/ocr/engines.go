package ocr

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// EngineAsset 描述一个已部署（或缺失）的 OCR 引擎。
type EngineAsset struct {
	Engine    string `json:"engine"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Ready     bool   `json:"ready"`
	Bytes     int64  `json:"bytes"`
}

// EngineAssets 返回 rapid / paddle 两个引擎的部署状态。
func EngineAssets() []EngineAsset {
	out := make([]EngineAsset, 0, 2)
	for _, name := range []string{"rapid", "paddle"} {
		dir := filepath.Join(EnginesDir(), name)
		_, statErr := os.Stat(dir)
		out = append(out, EngineAsset{
			Engine:    name,
			Path:      dir,
			Installed: statErr == nil,
			Ready:     exeExists(name, dir),
			Bytes:     dirSize(dir),
		})
	}
	return out
}

// UninstallEngine 删除指定引擎目录；引擎名非法或删除失败时返回错误。
func UninstallEngine(name string) error {
	if name != "rapid" && name != "paddle" {
		return &Error{"engine 只能是 rapid 或 paddle"}
	}
	dir := filepath.Join(EnginesDir(), name)
	if err := removeAllRetry(dir); err != nil {
		return fmt.Errorf("删除 %s 引擎失败: %w", name, err)
	}
	return nil
}

// removeAllRetry 等待子进程句柄释放，避免 Windows 上偶发的目录占用。
func removeAllRetry(path string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return err
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
