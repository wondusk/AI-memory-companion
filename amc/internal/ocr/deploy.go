package ocr

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bodgit/sevenzip"

	"amc/internal/netguard"
	"amc/internal/safego"
)

// 官方发行包地址（GitHub Releases）。
const (
	RapidOCRURL  = "https://github.com/hiroi-sora/RapidOCR-json/releases/download/v0.2.0/RapidOCR-json_v0.2.0.7z"
	PaddleOCRURL = "https://github.com/hiroi-sora/PaddleOCR-json/releases/download/v1.4.1/PaddleOCR-json_v1.4.1_windows_x64.7z"

	// 官方发布说明里公布的 SHA256；用于校验加速镜像，防止中间人替换安装包。
	RapidOCRSHA256  = "7ad9b283d03436c6cd0296723188699299cb4e5cf9140b410c59543aa5793c40"
	PaddleOCRSHA256 = "c0912a70acb1f8f18fafe1f438a2935292a6ec7e2859156fa48a33e91358d71d"
)

// DeployOptions 描述一次引擎部署。
type DeployOptions struct {
	Engine   string // rapid / paddle
	URL      string // 为空时用默认发行包地址；可填镜像
	Dir      string // 非空时从本地目录复制（Umi-OCR 插件目录）
	SHA256   string // 自定义 URL 时必须提供期望 SHA256（安全校验）
	Progress func(stage string, done, total int64)
}

// DeployReport 描述部署结果。
type DeployReport struct {
	Engine    string `json:"engine"`
	Source    string `json:"source"`
	Dest      string `json:"dest"`
	Exe       string `json:"exe"`
	ExeSHA256 string `json:"exe_sha256"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
}

// 解压资源上限：小压缩包 → GB 级解压是廉价 DoS，必须有硬上限。
const (
	maxExtractBytes   = 1 << 30 // 累计解压后字节
	maxExtractFile    = 512 << 20
	maxExtractEntries = 5000
)

// ManifestName 是可选完整性清单文件名（`<sha256>  <相对路径>`）。
const ManifestName = "SHA256SUMS"

// verifyManifest 若目录里带 SHA256SUMS，就逐条核对散列；没有清单时不阻断，
// 只用于「加速镜像/第三方转存包」被篡改的检测。
func verifyManifest(root string) error {
	path := filepath.Join(root, ManifestName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	checked := 0
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		want := strings.ToLower(fields[0])
		name := strings.TrimPrefix(strings.Join(fields[1:], " "), "*")
		target, ok := safeJoin(root, name)
		if !ok {
			return &Error{"引擎包完整性清单里出现非法路径：" + name}
		}
		got, err := fileSHA256(target)
		if err != nil {
			return &Error{"引擎包缺少清单里声明的文件：" + name}
		}
		if !strings.EqualFold(got, want) {
			return &Error{"引擎包校验失败（" + name + "）：清单 " + want + "，实际 " + got}
		}
		checked++
	}
	if checked == 0 {
		return &Error{"引擎包里的 " + ManifestName + " 没有任何有效条目"}
	}
	return nil
}

// fileSHA256 计算文件摘要。
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Deploy 下载（或复制）并部署 OCR 引擎到 vendor/ocr_engines/<engine>。
func Deploy(opt DeployOptions) (DeployReport, error) {
	if opt.Engine != "rapid" && opt.Engine != "paddle" {
		return DeployReport{}, &Error{"engine 只能是 rapid 或 paddle"}
	}
	if strings.TrimSpace(opt.Dir) != "" {
		// 传入的是 .7z/.zip 压缩包：先解压，再从解压目录里找可执行文件
		if isArchiveFile(opt.Dir) {
			tmpDir, err := os.MkdirTemp("", "amc-ocr-*")
			if err != nil {
				return DeployReport{}, err
			}
			defer os.RemoveAll(tmpDir)
			unpacked := filepath.Join(tmpDir, "unpacked")
			if err := extractArchive(opt.Dir, unpacked); err != nil {
				return DeployReport{}, err
			}
			root, err := findEngineRoot(unpacked, opt.Engine)
			if err != nil {
				return DeployReport{}, err
			}
			if err := verifyManifest(root); err != nil {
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
			exeSHA, _ := fileSHA256(exe)
			return DeployReport{
				Engine: opt.Engine, Source: "archive:" + opt.Dir, Dest: dest,
				Exe: exe, ExeSHA256: exeSHA, Files: files, Bytes: bytes,
			}, nil
		}
		report, err := InstallEngine(opt.Engine, opt.Dir)
		if err != nil {
			return DeployReport{}, err
		}
		exeSHA, _ := fileSHA256(report.Exe)
		return DeployReport{
			Engine: report.Engine, Source: "dir:" + report.Source, Dest: report.Dest,
			Exe: report.Exe, ExeSHA256: exeSHA, Files: report.Files, Bytes: report.Bytes,
		}, nil
	}

	source := opt.URL
	if source == "" {
		if opt.Engine == "rapid" {
			source = RapidOCRURL
		} else {
			source = PaddleOCRURL
		}
	} else {
		// 安全：自定义下载地址必须 https + 公网 + 同时提供期望 SHA256，杜绝"下载即执行"与 SSRF。
		if strings.TrimSpace(opt.SHA256) == "" {
			return DeployReport{}, &Error{"自定义下载地址必须同时提供 SHA256 校验值，已拒绝"}
		}
		if err := validateHTTPSPublic(source); err != nil {
			return DeployReport{}, err
		}
	}

	tmpDir, err := os.MkdirTemp("", "amc-ocr-*")
	if err != nil {
		return DeployReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	archive := filepath.Join(tmpDir, filepath.Base(source))
	usedSource := ""
	var lastErr error
	wantSHA := ""
	if opt.URL == "" {
		if opt.Engine == "rapid" {
			wantSHA = RapidOCRSHA256
		} else {
			wantSHA = PaddleOCRSHA256
		}
	} else {
		wantSHA = strings.TrimSpace(opt.SHA256)
	}
	for _, candidate := range downloadCandidates(source, opt.URL == "") {
		if err := download(candidate, archive, opt.Progress); err != nil {
			lastErr = err
			continue
		}
		if wantSHA != "" {
			if err := verifySHA256(archive, wantSHA); err != nil {
				_ = os.Remove(archive)
				lastErr = fmt.Errorf("下载源校验失败（%s）：%w", candidate, err)
				continue
			}
		}
		usedSource = candidate
		break
	}
	if usedSource == "" {
		return DeployReport{}, fmt.Errorf("所有下载源都失败了：%v", lastErr)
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
	if err := verifyManifest(root); err != nil {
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
		Engine: opt.Engine, Source: usedSource, Dest: dest, Exe: exe,
		Files: files, Bytes: bytes,
	}, nil
}

// ProxyPrefixes 是 GitHub Release 的加速镜像前缀，只对 github.com 链接追加。
var ProxyPrefixes = []string{
	"https://ghfast.top/",
	"https://ghproxy.net/",
	"https://gh-proxy.com/",
}

// verifySHA256 校验文件摘要，防止第三方加速镜像返回被替换的安装包。
func verifySHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("SHA256 不匹配：得到 %s", got)
	}
	return nil
}

// validateHTTPSPublic 要求 URL 必须 https，且主机解析到的 IP 不是私网/回环/链路本地/云元数据。
func validateHTTPSPublic(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return &Error{"下载地址无效：" + err.Error()}
	}
	if u.Scheme != "https" {
		return &Error{"自定义下载地址必须是 https"}
	}
	host := u.Hostname()
	if host == "" {
		return &Error{"下载地址缺少主机名"}
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return &Error{"无法解析下载主机：" + host}
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return &Error{"拒绝访问私网/回环/链路本地/元数据地址：" + ip.String()}
		}
	}
	return nil
}

// isBlockedIP 拦截回环、私网、链路本地、组播、CGNAT、特殊段地址。
func isBlockedIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 { // 100.64/10 CGNAT
			return true
		}
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 0 { // 192.0.0.0/24
			return true
		}
	}
	return false
}

// downloadCandidates 返回候选地址：先试加速镜像，最后回落到原始地址。
func downloadCandidates(source string, allowProxy bool) []string {
	out := make([]string, 0, len(ProxyPrefixes)+1)
	if allowProxy && strings.HasPrefix(source, "https://github.com/") {
		for _, prefix := range ProxyPrefixes {
			out = append(out, prefix+source)
		}
	}
	return append(out, source)
}

// errRangeUnsupported 表示服务端不支持 Range（返回 200 或 Content-Range 不匹配）。
var errRangeUnsupported = errors.New("服务端不支持 Range 下载")

// download 下载文件：服务端支持 Range 时用 4 个分片并发下载，否则单流下载。
func download(url, target string, progress func(stage string, done, total int64)) error {
	total, rangeOK := probeRange(url)
	if !rangeOK || total <= 0 {
		return downloadRange(url, target, 0, -1, nil, 0, progress)
	}

	const workers = 4
	_ = os.Remove(target)
	partFiles := make([]string, 0, workers)
	size := (total + workers - 1) / workers
	var wg sync.WaitGroup
	var downloaded atomic.Int64
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		from := int64(i) * size
		to := from + size - 1
		if to >= total {
			to = total - 1
		}
		if from > to {
			continue
		}
		part := fmt.Sprintf("%s.part%d", target, i)
		partFiles = append(partFiles, part)
		wg.Add(1)
		safego.Go("ocr-download", func() {
			defer wg.Done()
			if err := downloadRange(url, part, from, to, &downloaded, total, progress); err != nil {
				errCh <- err
			}
		})
	}
	wg.Wait()
	close(errCh)
	if err := <-errCh; err != nil {
		for _, part := range partFiles {
			_ = os.Remove(part)
		}
		if errors.Is(err, errRangeUnsupported) {
			// 服务端忽略 Range：回退到单流下载，避免把多份完整文件拼成坏包
			return downloadRange(url, target, 0, -1, nil, 0, progress)
		}
		return err
	}

	out, err := os.Create(target)
	if err != nil {
		return err
	}
	for _, part := range partFiles {
		src, err := os.Open(part)
		if err != nil {
			out.Close()
			return err
		}
		if _, err := io.Copy(out, src); err != nil {
			src.Close()
			out.Close()
			return err
		}
		src.Close()
		_ = os.Remove(part)
	}
	if err := out.Close(); err != nil {
		return err
	}
	if progress != nil {
		progress("download", total, total)
	}
	return nil
}

// probeRange 探测服务端是否支持 Range，并返回文件总大小。
func probeRange(url string) (int64, bool) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", "amc-engine-deploy/1.0")
	req.Header.Set("Range", "bytes=0-0")
	resp, err := (&http.Client{Timeout: 30 * time.Second, CheckRedirect: netguard.NoSchemeDowngrade(5)}).Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	cr := resp.Header.Get("Content-Range")
	if i := strings.LastIndex(cr, "/"); i > 0 {
		if n, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}

// downloadRange 下载 [from,to] 区间；to<0 表示下载剩余全部；downloaded 用于累加进度。
func downloadRange(url, target string, from, to int64, downloaded *atomic.Int64, total int64, progress func(stage string, done, total int64)) error {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "amc-engine-deploy/1.0")
	if to >= 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	} else if from > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute, CheckRedirect: netguard.NoSchemeDowngrade(5)}).Do(req)
	if err != nil {
		return fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	wantRange := to >= 0 || from > 0
	if wantRange {
		if resp.StatusCode != http.StatusPartialContent {
			return errRangeUnsupported
		}
		if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, fmt.Sprintf("bytes %d-", from)) {
			return errRangeUnsupported
		}
	} else if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败：HTTP %d（可以用 --from 指定本地包，或 --url 指定镜像）", resp.StatusCode)
	}
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 256*1024)
	lastReport := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			if downloaded != nil {
				downloaded.Add(int64(n))
			}
			if progress != nil && time.Since(lastReport) > 250*time.Millisecond {
				done := int64(0)
				if downloaded != nil {
					done = downloaded.Load()
				}
				progress("download", done, total)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("读取下载内容失败：%w", readErr)
		}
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
	budget := int64(maxExtractBytes)
	entries := 0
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
		entries++
		if entries > maxExtractEntries {
			return &Error{fmt.Sprintf("引擎包条目数超过上限（%d），已中止（防解压炸弹）", maxExtractEntries)}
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
		copyErr := copyWithBudget(out, rc, &budget)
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
	budget := int64(maxExtractBytes)
	entries := 0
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
		entries++
		if entries > maxExtractEntries {
			return &Error{fmt.Sprintf("引擎包条目数超过上限（%d），已中止（防解压炸弹）", maxExtractEntries)}
		}
		// 头部声明值也要挡一次：清单里写着 10GB 的条目没必要真的去解。
		if f.UncompressedSize64 > maxExtractFile {
			return &Error{"引擎包内单个文件解压后过大，已中止（防解压炸弹）"}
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
		copyErr := copyWithBudget(out, rc, &budget)
		rc.Close()
		out.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// copyWithBudget 在解压时累计字节数，超过 maxExtractFile / maxExtractBytes 立即中止。
// 不信任头部声明（UncompressedSize 可以造假），按实际写入量计。
func copyWithBudget(dst io.Writer, src io.Reader, budget *int64) error {
	limit := int64(maxExtractFile)
	if *budget < limit {
		limit = *budget
	}
	written, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if written > limit {
		return &Error{"引擎包解压后体积超过上限，已中止（防解压炸弹）"}
	}
	*budget -= written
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

// isArchiveFile 判断是否是可解压的引擎包（.7z/.zip）。
func isArchiveFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".7z" || ext == ".zip"
}
