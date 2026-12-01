package embed

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Uninstall 删除本地语义运行时与模型文件。
// 调用前应先停止 sidecar，避免 Windows 上运行时文件被占用。
func Uninstall() error {
	targets := []struct {
		label string
		path  string
	}{
		{"语义运行时", RuntimeDir()},
		{"语义模型", ModelPath()},
	}
	for _, t := range targets {
		if t.path == "" {
			continue
		}
		if err := removeAllRetry(t.path); err != nil {
			return fmt.Errorf("删除%s失败: %w", t.label, err)
		}
	}
	return nil
}

// AssetsSize 返回运行时目录与模型文件的合计字节数。
func AssetsSize() int64 {
	return DirSize(RuntimeDir()) + FileSize(ModelPath())
}

// DirSize 统计目录下普通文件的总字节数；不存在时返回 0。
func DirSize(dir string) int64 {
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

// FileSize 返回单个文件大小；不存在时返回 0。
func FileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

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
