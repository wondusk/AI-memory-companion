package embed

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/config"
)

const (
	RuntimeVersion = "b12887"
	runtimeURL     = "https://github.com/ggml-org/llama.cpp/releases/download/b12887/llama-b12887-bin-win-cpu-x64.zip"
	runtimeSHA256  = "540f7319af587d106f64de930eeb6707d3a32a08b87becfddeb08e6068f47c4e"

	modelFile   = "bge-small-zh-v1.5-q8_0.gguf"
	modelSHA256 = "5a88d266870fbd27c6f329df60de80e2d4cf3bbd5e6f080bd5c1b2e5abb12039"
)

var modelURLs = []string{
	"https://hf-mirror.com/CompendiumLabs/bge-small-zh-v1.5-gguf/resolve/main/" + modelFile,
	"https://huggingface.co/CompendiumLabs/bge-small-zh-v1.5-gguf/resolve/main/" + modelFile,
}

// RuntimeDir 返回 llama.cpp 运行时目录（用户级，重装不丢）。
func RuntimeDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "AI-Memory-Companion", "llama-runtime")
	}
	return filepath.Join(config.RootDir(), "data", "llama-runtime")
}

// ModelPath 返回语义模型路径（跟安装目录走，便携版可迁移）。
func ModelPath() string {
	return filepath.Join(config.RootDir(), "models", modelFile)
}

// RuntimeReady 判断 llama-server 是否已就位。
func RuntimeReady() bool {
	dir := RuntimeDir()
	info, err := os.Stat(filepath.Join(dir, "llama-server.exe"))
	if err != nil || info.Size() < 4<<10 {
		return false
	}
	impl, err := os.Stat(filepath.Join(dir, "llama-server-impl.dll"))
	return err == nil && impl.Size() > 1<<20
}

// ModelReady 判断模型文件是否存在且是 GGUF。
func ModelReady() bool {
	file, err := os.Open(ModelPath())
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() < 10<<20 {
		return false
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(file, header); err != nil {
		return false
	}
	return string(header) == "GGUF"
}

// InstallAssets 下载并解压运行时，再下载模型（已存在的跳过）。
func InstallAssets(ctx context.Context, step func(string)) error {
	if step == nil {
		step = func(string) {}
	}
	if !RuntimeReady() {
		step("下载 llama.cpp 运行时…")
		zipPath, err := downloadTemp(ctx, runtimeURL, runtimeSHA256, maxRuntimeBytes)
		if err != nil {
			return fmt.Errorf("下载语义运行时失败: %w", err)
		}
		defer os.Remove(zipPath)
		step("解压运行时…")
		if err := extractRuntime(zipPath, RuntimeDir()); err != nil {
			return err
		}
	}
	if !ModelReady() {
		step("下载中文语义模型（约 26 MB）…")
		if err := downloadModel(ctx); err != nil {
			return err
		}
	}
	return nil
}

func downloadModel(ctx context.Context) error {
	target := ModelPath()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	var lastErr error
	for _, url := range modelURLs {
		tmp, err := downloadTemp(ctx, url, modelSHA256, maxModelBytes)
		if err != nil {
			lastErr = err
			continue
		}
		if err := os.Rename(tmp, target); err != nil {
			os.Remove(tmp)
			lastErr = err
			continue
		}
		return nil
	}
	return fmt.Errorf("所有模型源均不可用: %w", lastErr)
}

// 下载体积上限。运行时压缩包与模型都是从远端拉的，SHA256 只在**整份下载完成后**
// 才校验（见下方 wantSHA 分支），所以下载过程本身必须限流——否则一个被劫持的镜像
// 只要无限流地推数据，就能把临时目录所在磁盘写满。assets.DownloadVoskModel
// 早就有 200MB 上限，这条路径此前完全没管。
const (
	maxRuntimeBytes = 1 << 30   // llama.cpp 运行时压缩包：放宽到 1GiB，仍是有界
	maxModelBytes   = 128 << 20 // 中文语义模型约 26MB
)

// noSchemeDowngrade 拒绝 https → http 的重定向：下载内容虽然有 SHA256 兜底，
// 但明文链路上仍可能被替换成另一个同样"长度合理"的文件。
func noSchemeDowngrade(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("重定向过多")
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Scheme, via[0].URL.Scheme) {
		return errors.New("拒绝协议变更重定向")
	}
	return nil
}

func downloadTemp(ctx context.Context, url, wantSHA string, maxBytes int64) (string, error) {
	client := &http.Client{Timeout: 15 * time.Minute, CheckRedirect: noSchemeDowngrade}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("user-agent", "AI-Memory-Companion")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Content-Length 先粗筛：声明值就超限时不必开始落盘。
	if resp.ContentLength > maxBytes {
		return "", fmt.Errorf("下载文件声明 %d 字节，超过上限 %d 字节，已拒绝", resp.ContentLength, maxBytes)
	}
	tmp, err := os.CreateTemp("", "amc-embed-*")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	hash := sha256.New()
	// LimitReader 读到 maxBytes+1 仍不结束就说明超限，不能只在事后检查长度。
	written, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		os.Remove(path)
		return "", copyErr
	}
	if closeErr != nil {
		os.Remove(path)
		return "", closeErr
	}
	if written > maxBytes {
		os.Remove(path)
		return "", fmt.Errorf("下载文件超过上限 %d 字节，已中止", maxBytes)
	}
	if written == 0 {
		os.Remove(path)
		return "", errors.New("下载内容为空")
	}
	if wantSHA != "" && hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(wantSHA) {
		os.Remove(path)
		return "", errors.New("下载文件校验失败")
	}
	return path, nil
}

func extractRuntime(zipPath, dir string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开运行时压缩包失败: %w", err)
	}
	defer reader.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || strings.Contains(file.Name, "/") {
			continue
		}
		lower := strings.ToLower(file.Name)
		if !strings.HasSuffix(lower, ".exe") && !strings.HasSuffix(lower, ".dll") {
			continue
		}
		src, err := file.Open()
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dir, filepath.Base(file.Name))
		dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			src.Close()
			return err
		}
		_, copyErr := io.Copy(dst, src)
		src.Close()
		closeErr := dst.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	info, err := os.Stat(filepath.Join(dir, "llama-server.exe"))
	if err != nil || info.Size() < 4<<10 {
		return errors.New("运行时解压后缺少 llama-server.exe")
	}
	if impl, err := os.Stat(filepath.Join(dir, "llama-server-impl.dll")); err != nil || impl.Size() <= 1<<20 {
		return errors.New("运行时解压后缺少 llama-server-impl.dll")
	}
	return nil
}
