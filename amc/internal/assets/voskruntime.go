package assets

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"amc/internal/config"
)

// VoskDLLName 是 Vosk 主库文件名。
const VoskDLLName = "libvosk.dll"

// voskDLLNames 是 libvosk.dll 运行时需要的全部 DLL。
var voskDLLNames = []string{
	"libvosk.dll",
	"libstdc++-6.dll",
	"libwinpthread-1.dll",
	"libgcc_s_seh-1.dll",
}

// embeddedVoskDLLs 由 vosk-dlls_embedded.go（-tags embedded）填充；默认构建为 nil。
var embeddedVoskDLLs map[string][]byte

var (
	runtimeOnce sync.Once
	runtimeDir  string
	runtimeErr  error
)

// VoskRuntimeDir 返回包含 libvosk.dll 及其依赖的目录；内嵌构建会先释放到本地缓存。
func VoskRuntimeDir() (string, error) {
	runtimeOnce.Do(func() { runtimeDir, runtimeErr = resolveVoskRuntime() })
	return runtimeDir, runtimeErr
}

func resolveVoskRuntime() (string, error) {
	if len(embeddedVoskDLLs) > 0 {
		if dir, err := releaseEmbeddedDLLs(); err == nil {
			return dir, nil
		}
	}
	for _, dir := range voskRuntimeCandidates() {
		if fileExists(filepath.Join(dir, VoskDLLName)) {
			return dir, nil
		}
	}
	return "", fmt.Errorf(
		"缺少 Vosk 运行时：需要 %s 与其依赖 DLL（内嵌版会自动释放）", VoskDLLName)
}

func voskRuntimeCandidates() []string {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		base := filepath.Dir(exe)
		dirs = append(dirs,
			base,
			filepath.Join(base, "vosk"),
			filepath.Join(base, "third_party", "vosk"),
		)
	}
	root := config.RootDir()
	dirs = append(dirs,
		filepath.Join(root, "third_party", "vosk"),
		filepath.Join(root, "build", "bin"),
	)
	return dirs
}

// releaseEmbeddedDLLs 把内嵌 DLL 释放到 %LOCALAPPDATA%\AI-Memory-Companion\vosk-runtime。
// 已存在且大小一致时直接复用，避免每次启动重复写盘。
func releaseEmbeddedDLLs() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "AI-Memory-Companion", "vosk-runtime")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, name := range voskDLLNames {
		data, ok := embeddedVoskDLLs[name]
		if !ok {
			return "", fmt.Errorf("内嵌运行时缺少 %s", name)
		}
		target := filepath.Join(dir, name)
		if info, err := os.Stat(target); err == nil && info.Size() == int64(len(data)) {
			continue
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			return "", err
		}
		_ = os.Remove(target)
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	}
	return dir, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}