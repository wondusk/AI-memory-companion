// Package assets 负责语音模型等大体积资源的定位、内嵌解压与按需下载。
package assets

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/config"
)

// VoskModelName 是默认中文小模型目录名。
const VoskModelName = "vosk-model-small-cn-0.22"

// VoskDownloadURL 是官方模型下载地址。
const VoskDownloadURL = "https://alphacephei.com/vosk/models/vosk-model-small-cn-0.22.zip"

// ErrModelMissing 表示模型缺失且当前构建未内嵌。
var ErrModelMissing = fmt.Errorf("缺少语音模型 %s：可在设置中下载，或使用内嵌版构建", VoskModelName)

// embeddedVosk 由 embedded.go 在 -tags embedded 构建时填充。
var embeddedVosk []byte

// VoskModelDir 返回模型目录。
func VoskModelDir() string {
	return filepath.Join(config.RootDir(), "models", VoskModelName)
}

// ModelAvailable 检查模型是否就位。
func ModelAvailable() bool {
	return dirExists(VoskModelDir())
}

// Embedded 返回当前构建是否内嵌模型。
func Embedded() bool {
	return len(embeddedVosk) > 0
}

// EnsureVoskModel 确保模型可用：已存在直接返回；内嵌版首启解压。
// 内嵌 zip 由 build-embedded.ps1 以模型目录内容为根打包，因此解压到模型目录本身。
func EnsureVoskModel() error {
	if ModelAvailable() {
		return nil
	}
	if len(embeddedVosk) == 0 {
		return ErrModelMissing
	}
	// 先解压到临时目录，成功后再改名，避免半成品目录被误判为可用。
	dest := VoskModelDir()
	staging := dest + ".extracting"
	_ = os.RemoveAll(staging)
	if err := extractZipBytes(embeddedVosk, staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	_ = os.RemoveAll(dest)
	if err := os.Rename(staging, dest); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("启用内嵌模型失败：%w", err)
	}
	return nil
}

// DownloadVoskModel 下载并解压官方模型，progress 可为 nil。
func DownloadVoskModel(progress func(downloaded, total int64)) error {
	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Get(VoskDownloadURL)
	if err != nil {
		return fmt.Errorf("下载模型失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载模型失败：HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	var buf bytes.Buffer
	written := int64(0)
	chunk := make([]byte, 256*1024)
	for {
		n, err := resp.Body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			written += int64(n)
			if progress != nil {
				progress(written, total)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取模型失败：%w", err)
		}
	}
	if buf.Len() == 0 {
		return fmt.Errorf("下载到的模型为空")
	}
	return extractZipBytes(buf.Bytes(), filepath.Join(config.RootDir(), "models"))
}

// ExtractZipFile 解压本地 zip 文件。
func ExtractZipFile(path, dest string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return extractZipBytes(data, dest)
}

func extractZipBytes(data []byte, dest string) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("模型压缩包损坏：%w", err)
	}
	for _, file := range reader.File {
		target, ok := safeJoin(dest, file.Name)
		if !ok {
			continue
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := file.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		out.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// safeJoin 防止 zip 路径穿越。
func safeJoin(dest, name string) (string, bool) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", false
	}
	target := filepath.Join(dest, clean)
	rel, err := filepath.Rel(dest, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return target, true
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}