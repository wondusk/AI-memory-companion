// Package assets 负责语音模型等大体积资源的定位、内嵌解压与按需下载。
package assets

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/config"
	"amc/internal/netguard"
)

// VoskModelName 是默认中文小模型目录名。
const VoskModelName = "vosk-model-small-cn-0.22"

// VoskDownloadURL 是官方模型下载地址。
const VoskDownloadURL = "https://alphacephei.com/vosk/models/vosk-model-small-cn-0.22.zip"

// VoskModelSHA256 是官方模型包的 SHA256（alphacephei 发布，约 43898754 字节），
// 用于校验下载完整性，防止镜像/中间人替换。
const VoskModelSHA256 = "3af8b0e7e0f835ae9d414ce5df580237a3cfb08d586c9fbbb0f7ff29ad5b14ba"

// modelMarker 是"解压完成"的标记文件。只有解压/下载的最后一个步骤才写它，
// 因此"目录存在但 marker 不存在"一定是不完整的模型，不能当成可用。
const modelMarker = ".amc-model-ok"

// modelRequiredFiles 是旧版本（没有 marker）留下的模型必须包含的关键文件。
var modelRequiredFiles = []string{
	"am/final.mdl",
	"conf/mfcc.conf",
	"graph/Gr.fst",
	"ivector/final.ie",
}

// ErrModelMissing 表示模型缺失且当前构建未内嵌。
var ErrModelMissing = fmt.Errorf("缺少语音模型 %s：可在设置中下载，或使用内嵌版构建", VoskModelName)

// embeddedVosk 由 embedded.go 在 -tags embedded 构建时填充。
var embeddedVosk []byte

// VoskModelDir 返回模型目录。
func VoskModelDir() string {
	return filepath.Join(config.RootDir(), "models", VoskModelName)
}

// ModelAvailable 检查模型是否完整可用。
//
// 兼容两种来源：
//   - 新写入的模型带 marker 文件；
//   - 旧版本解压出的模型没有 marker，但关键文件齐全时补写 marker 后视为可用。
//
// 解压中断留下的半成品目录（缺关键文件）不会被误判为可用。
func ModelAvailable() bool {
	dir := VoskModelDir()
	if !dirExists(dir) {
		return false
	}
	if fileExists(filepath.Join(dir, modelMarker)) {
		return true
	}
	for _, name := range modelRequiredFiles {
		if !fileExists(filepath.Join(dir, filepath.FromSlash(name))) {
			return false
		}
	}
	_ = os.WriteFile(filepath.Join(dir, modelMarker), []byte("ok"), 0o644)
	return true
}

// Embedded 返回当前构建是否内嵌模型。
func Embedded() bool {
	return len(embeddedVosk) > 0
}

// EnsureVoskModel 确保模型可用：已存在直接返回；内嵌版首启解压。
//
// 解压先落到 `*.extracting`，写好 marker 后再原子替换 `models/<name>`：
// 旧目录先改名成 `*.old`，替换成功才删除；替换失败会把旧目录改回来。
// 因此任何一步失败都不会丢掉用户已经下载/配置好的模型。
func EnsureVoskModel() error {
	if ModelAvailable() {
		return nil
	}
	if len(embeddedVosk) == 0 {
		return ErrModelMissing
	}
	dest := VoskModelDir()
	staging := dest + ".extracting"
	old := dest + ".old"

	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := extractZipBytes(embeddedVosk, staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, modelMarker), []byte("ok"), 0o644); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	return swapDir(staging, dest, old)
}

// DownloadVoskModel 下载并解压官方模型，progress 可为 nil。
//
// 下载后先解压到 `models/.downloading`，校验出 `vosk-model-small-cn-0.22` 目录后
// 再原子替换正式目录，避免"下载中断/压缩包不对"把已有模型弄坏。
func DownloadVoskModel(progress func(downloaded, total int64)) error {
	// 不给 CheckRedirect 就等于默认跟随最多 10 跳：中间人只要回一个 302
	// 就能把 200MB 的下载引到自己的服务器（最后有 SHA256 兜底，但下载过程
	// 本身已经成了攻击面）。
	client := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: netguard.NoSchemeDowngrade(5)}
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
			if written > 200<<20 {
				return fmt.Errorf("模型文件超过 200MB，已中止")
			}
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
	sum := sha256.Sum256(buf.Bytes())
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, VoskModelSHA256) {
		return fmt.Errorf("语音模型校验失败：SHA256 不匹配（期望 %s，实际 %s）", VoskModelSHA256, got)
	}

	modelsDir := filepath.Join(config.RootDir(), "models")
	tmpRoot := filepath.Join(modelsDir, ".downloading")
	_ = os.RemoveAll(tmpRoot)
	if err := extractZipBytes(buf.Bytes(), tmpRoot); err != nil {
		_ = os.RemoveAll(tmpRoot)
		return err
	}
	pulled := filepath.Join(tmpRoot, VoskModelName)
	if !dirExists(pulled) {
		_ = os.RemoveAll(tmpRoot)
		return fmt.Errorf("模型压缩包结构不符合预期：缺少 %s 目录", VoskModelName)
	}
	if err := os.WriteFile(filepath.Join(pulled, modelMarker), []byte("ok"), 0o644); err != nil {
		_ = os.RemoveAll(tmpRoot)
		return err
	}
	dest := VoskModelDir()
	if err := swapDir(pulled, dest, dest+".old"); err != nil {
		_ = os.RemoveAll(tmpRoot)
		return err
	}
	_ = os.RemoveAll(tmpRoot)
	return nil
}

// swapDir 用 src 原子替换 dst：先把 dst 改名备份，替换成功后再删除备份；
// 替换失败则把备份改回 dst，调用方不会丢数据。
func swapDir(src, dst, backup string) error {
	_ = os.RemoveAll(backup)
	hadOld := false
	if dirExists(dst) {
		if err := os.Rename(dst, backup); err != nil {
			return fmt.Errorf("准备替换模型目录失败：%w", err)
		}
		hadOld = true
	}
	if err := os.Rename(src, dst); err != nil {
		if hadOld {
			_ = os.Rename(backup, dst)
		}
		return fmt.Errorf("替换模型目录失败：%w", err)
	}
	if hadOld {
		_ = os.RemoveAll(backup)
	}
	return nil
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
