package assets

import (
	"io/fs"
	"os"
	"path/filepath"
)

// VoskRuntimeCacheDir 返回内嵌运行时释放目录；必须是本包显式构造的路径。
func VoskRuntimeCacheDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "AI-Memory-Companion", "vosk-runtime")
}

// RemoveVoskModel 删除解压出的语音模型；内嵌构建下次启动会自动重建。
func RemoveVoskModel() error {
	return os.RemoveAll(VoskModelDir())
}

// RemoveVoskRuntimeCache 删除运行时的本地缓存目录。
// DLL 被当前进程占用时删除会失败，由调用方决定是否提示重启。
func RemoveVoskRuntimeCache() error {
	return os.RemoveAll(VoskRuntimeCacheDir())
}

// VoskModelSize 返回解压后的模型目录大小。
func VoskModelSize() int64 {
	return DirSize(VoskModelDir())
}

// VoskRuntimeCacheSize 返回运行时缓存目录大小。
func VoskRuntimeCacheSize() int64 {
	return DirSize(VoskRuntimeCacheDir())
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
