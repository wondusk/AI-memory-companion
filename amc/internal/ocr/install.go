package ocr

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// InstallReport 描述一次 OCR 引擎安装结果。
type InstallReport struct {
	Engine string `json:"engine"`
	Source string `json:"source"`
	Dest   string `json:"dest"`
	Exe    string `json:"exe"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

// enginesRoot 返回项目私有引擎根目录（与 EnginesDir 保持一致）。
func enginesRoot() string {
	return EnginesDir()
}

// InstalledEngines 列出 vendor/ocr_engines 下可用的引擎名。
func InstalledEngines() []string {
	names := make([]string, 0, 2)
	for _, name := range []string{"paddle", "rapid"} {
		if exeExists(name, filepath.Join(enginesRoot(), name)) {
			names = append(names, name)
		}
	}
	return names
}

// InstallEngine 把 Umi-OCR 等外部的引擎目录整体复制为项目私有引擎。
func InstallEngine(engine, from string) (InstallReport, error) {
	if engine != "paddle" && engine != "rapid" {
		return InstallReport{}, &Error{"engine 只能是 paddle 或 rapid"}
	}
	if from == "" {
		return InstallReport{}, &Error{"缺少源目录"}
	}
	info, err := os.Stat(from)
	if err != nil || !info.IsDir() {
		return InstallReport{}, &Error{"源目录不存在: " + from}
	}
	if !exeExists(engine, from) {
		return InstallReport{}, &Error{fmt.Sprintf("源目录里没有 %s 引擎可执行文件: %s", engine, from)}
	}
	if err := verifyManifest(from); err != nil {
		return InstallReport{}, err
	}
	// 先算总大小，超限直接拒绝，避免「拷到一半把磁盘写满」。
	if size, err := treeSize(from); err != nil {
		return InstallReport{}, err
	} else if size > maxExtractBytes {
		return InstallReport{}, &Error{"源目录超过安装体积上限，已拒绝（防磁盘写满）"}
	}
	dest := filepath.Join(enginesRoot(), engine)
	if err := os.RemoveAll(dest); err != nil {
		return InstallReport{}, err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return InstallReport{}, err
	}
	files, bytes, err := copyTree(from, dest)
	if err != nil {
		return InstallReport{}, err
	}
	exeName := "RapidOCR-json.exe"
	if engine == "paddle" {
		exeName = "PaddleOCR-json.exe"
	}
	exe := filepath.Join(dest, exeName)
	if _, err := os.Stat(exe); err != nil {
		alt := filepath.Join(dest, "PaddleOCR_json.exe")
		if engine == "rapid" {
			alt = filepath.Join(dest, "RapidOCR_json.exe")
		}
		if _, altErr := os.Stat(alt); altErr == nil {
			exe = alt
		}
	}
	return InstallReport{
		Engine: engine, Source: from, Dest: dest, Exe: exe, Files: files, Bytes: bytes,
	}, nil
}

// treeSize 统计目录下普通文件的总字节数。
func treeSize(root string) (int64, error) {
	var total int64
	err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func copyTree(from, to string) (int, int64, error) {
	files := 0
	var bytes int64
	err := filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		dst, err := os.Create(target)
		if err != nil {
			_ = src.Close()
			return err
		}
		n, copyErr := io.Copy(dst, src)
		closeErr := dst.Close()
		srcErr := src.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if srcErr != nil {
			return srcErr
		}
		files++
		bytes += n
		return nil
	})
	return files, bytes, err
}
