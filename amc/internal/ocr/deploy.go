package ocr

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bodgit/sevenzip"
)

// 官方发行包地址（GitHub Releases）。
const (
	RapidOCRURL  = "https://github.com/hiroi-sora/RapidOCR-json/releases/download/v0.2.0/RapidOCR-json_v0.2.0.7z"
	PaddleOCRURL = "https://github.com/hiroi-sora/PaddleOCR-json/releases/download/v1.4.1/PaddleOCR-json_v1.4.1_windows_x64.7z"
)

// DeployOptions 描述一次引擎部署。
type DeployOptions struct {
	Engine   string // rapid / paddle
	URL      string // 为空时用默认发行包地址；可填镜像
	Dir      string // 非空时从本地目录复制（Umi-OCR 插件目录）
	Progress func(stage string, done, total int64)
}

// DeployReport 描述部署结果。
type DeployReport struct {
	Engine string `json:"engine"`
	Source string `json:"source"`
	Dest   string `json:"dest"`
	Exe    string `json:"exe"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

// Deploy 下载（或复制）并部署 OCR 引擎到 vendor/ocr_engines/<engine>。
func Deploy(opt DeployOptions) (DeployReport, error) {
	if opt.Engine != "rapid" && opt.Engine != "paddle" {
		return DeployReport{}, &Error{"engine 只能是 rapid 或 paddle"}
	}
	if strings.TrimSpace(opt.Dir) != "" {
		report, err := InstallEngine(opt.Engine, opt.Dir)
		if err != nil {
			return DeployReport{}, err
		}
		return DeployReport{
			Engine: report.Engine, Source: "dir:" + report.Source, Dest: report.Dest,
			Exe: report.Exe, Files: report.Files, Bytes: report.Bytes,
		}, nil
	}

	source := opt.URL
	if source == "" {
		if opt.Engine == "rapid" {
			source = RapidOCRURL
		} else {
			source = PaddleOCRURL
		}
	}

	tmpDir, err := os.MkdirTemp("", "amc-ocr-*")
	if err != nil {
		return DeployReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	archive := filepath.Join(tmpDir, filepath.Base(source))
	if err := download(source, archive, opt.Progress); err != nil {
		return DeployReport{}, err
	}
	if opt.Progress != nil {
		opt.Progress("extract", 0, 0)
	}
	unpacked := filepath.Join(tmpDir, "unpacked")
	if err := extractArchive(archive, unpacked); err != nil {
		return DeployReport{}, err
	}
	root, err := findEngineRoot(unpacked, opt.Engine)
	if err != nil {
		return DeployReport{}, err
	}

	dest := filepath.Join(EnginesDir(), opt.Engine)
	if err := os.RemoveAll(dest); err != nil {
		return DeployReport{}, err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return DeployReport{}, err
	}
	files, bytes, err := copyTree(root, dest)
	if err != nil {
		return DeployReport{}, err
	}
	exe := engineExePath(opt.Engine, dest)
	if exe == "" {
		return DeployReport{}, &Error{"解压后没有找到 " + opt.Engine + " 引擎可执行文件"}
	}
	return DeployReport{
		Engine: opt.Engine, Source: source, Dest: dest, Exe: exe,
		Files: files, Bytes: bytes,
	}, nil
}

func download(url, target string, progress func(stage string, done, total int64)) error {
	client := &http.Client{Timeout: 0}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("下载引擎失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载引擎失败：HTTP %d（可改用 --from 指定本地目录，或 --url 指定镜像）", resp.StatusCode)
	}
	total := resp.ContentLength
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 512*1024)
	var done int64
	lastReport := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			if progress != nil && time.Since(lastReport) > 200*time.Millisecond {
				progress("download", done, total)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("下载引擎失败：%w", readErr)
		}
	}
	if progress != nil {
		progress("download", done, total)
	}
	return nil
}

func extractArchive(archivePath, dest string) error {
	switch strings.ToLower(filepath.Ext(archivePath)) {
	case ".7z":
		return extract7z(archivePath, dest)
	case ".zip":
		return extractZip(archivePath, dest)
	default:
		return &Error{"不支持的引擎包格式：" + filepath.Ext(archivePath) + "（支持 .7z / .zip）"}
	}
}

func extract7z(archivePath, dest string) error {
	r, err := sevenzip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 7z 失败：%w", err)
	}
	defer r.Close()
	for _, f := range r.File {
		target, ok := safeJoin(dest, f.Name)
		if !ok {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("解压 %s 失败：%w", f.Name, err)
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

func extractZip(archivePath, dest string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 zip 失败：%w", err)
	}
	defer r.Close()
	for _, f := range r.File {
		target, ok := safeJoin(dest, f.Name)
		if !ok {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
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

// findEngineRoot 在解压目录中定位引擎可执行文件所在目录。
func findEngineRoot(root, engine string) (string, error) {
	names := []string{"RapidOCR-json.exe", "RapidOCR_json.exe"}
	if engine == "paddle" {
		names = []string{"PaddleOCR-json.exe", "PaddleOCR_json.exe"}
	}
	var found string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		for _, name := range names {
			if strings.EqualFold(info.Name(), name) {
				found = filepath.Dir(path)
				return errors.New("found")
			}
		}
		return nil
	})
	if found == "" {
		if err != nil && err.Error() != "found" {
			return "", err
		}
		return "", &Error{"压缩包里没有 " + engine + " 引擎可执行文件"}
	}
	return found, nil
}

func engineExePath(engine, dir string) string {
	names := []string{"RapidOCR-json.exe", "RapidOCR_json.exe"}
	if engine == "paddle" {
		names = []string{"PaddleOCR-json.exe", "PaddleOCR_json.exe"}
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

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