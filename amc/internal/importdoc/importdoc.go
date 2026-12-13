// Package importdoc 导入 PDF/DOCX/TXT/Markdown 并整合成记忆。
package importdoc

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jh125486/pdf"

	"amc/internal/document"
	"amc/internal/graph"
	"amc/internal/legacy"
	"amc/internal/llm"
	"amc/internal/pipeline"
	"amc/internal/privacy"
	"amc/internal/textutil"
)

// MaxSectionChars 单段字符预算。
const MaxSectionChars = 20000

// maxDocTextBytes 是「解压/解析后文本」的硬上限：输入文件 ≤64MB 并不能阻止
// 小压缩包膨胀出 GB 级文本。
const maxDocTextBytes = 32 << 20

// Report 导入结果。
type Report struct {
	DocumentID   int64                      `json:"document_id"`
	Title        string                     `json:"title"`
	SHA256       string                     `json:"sha256"`
	Chars        int                        `json:"chars"`
	Status       string                     `json:"status"`
	Sections     int                        `json:"sections"`
	Duplicated   bool                       `json:"duplicated"`
	DryRun       bool                       `json:"dry_run"`
	Warning      string                     `json:"warning"`
	DroppedLines int                        `json:"dropped_lines"`
	Report       *graph.ConsolidationReport `json:"report,omitempty"`
}

// ExtractSections 从文件提取文本段。
func ExtractSections(path string) (string, []document.SectionInput, error) {
	if info, e := os.Stat(path); e == nil && info.Size() > 64<<20 {
		return "", nil, fmt.Errorf("文件超过 64MB，已拒绝解析（防解析器资源耗尽）")
	}
	ext := strings.ToLower(filepath.Ext(path))
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if ext == ".pdf" {
		return extractPDFSections(path, title)
	}
	var text string
	var err error
	switch ext {
	case ".docx":
		text, err = extractDOCX(path)
	case ".txt", ".md", ".markdown":
		var raw []byte
		raw, err = os.ReadFile(path)
		text = string(raw)
	default:
		return "", nil, fmt.Errorf("不支持的文件类型：%s", ext)
	}
	if err != nil {
		return "", nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil, fmt.Errorf("文档没有可提取的文本（扫描版 PDF 请先 OCR）")
	}
	chunks := textutil.SplitText(text, MaxSectionChars)
	sections := make([]document.SectionInput, 0, len(chunks))
	for i, chunk := range chunks {
		sections = append(sections, document.SectionInput{
			Label: fmt.Sprintf("第%d段", i+1),
			Text:  chunk,
		})
	}
	return title, sections, nil
}

// extractPDFSections 逐页提取并保留 [[p.N]] 页码标签。
// safeExtract 在解析不可信文档时兜底 recover，避免第三方解析库 panic 拖垮整个进程。
func safeExtract(path string) (t string, s []document.SectionInput, err error) {
	defer func() {
		if r := recover(); r != nil {
			t, s, err = "", nil, fmt.Errorf("文档解析崩溃（已拦截）：%v", r)
		}
	}()
	t, s, err = ExtractSections(path)
	return
}

func extractPDFSections(path, title string) (string, []document.SectionInput, error) {
	f, reader, err := pdf.Open(path)
	if err != nil {
		return "", nil, fmt.Errorf("打开 PDF 失败：%w", err)
	}
	defer f.Close()

	var sections []document.SectionInput
	extracted := 0
	for i := 1; i <= reader.NumPage(); i++ {
		page := reader.Page(i)
		text, err := page.GetPlainText(nil)
		if err != nil {
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		extracted += len(text)
		if extracted > maxDocTextBytes {
			return "", nil, fmt.Errorf("PDF 文本超过 %d MB，已中止解析（防内存耗尽）", maxDocTextBytes>>20)
		}
		chunks := textutil.SplitText(text, MaxSectionChars)
		for j, chunk := range chunks {
			label := fmt.Sprintf("[[p.%d]]", i)
			if len(chunks) > 1 {
				label = fmt.Sprintf("[[p.%d-%d]]", i, j+1)
			}
			sections = append(sections, document.SectionInput{Label: label, Text: chunk})
		}
	}
	if len(sections) == 0 {
		return "", nil, fmt.Errorf("PDF 没有可提取的文本（扫描版请先 OCR）")
	}
	return title, sections, nil
}

func extractDOCX(path string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("打开 DOCX 失败：%w", err)
	}
	defer zr.Close()
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return "", fmt.Errorf("DOCX 缺少 word/document.xml")
	}
	// 压缩包炸弹：文件本身可能只有几十 KB，解压后却是 GB 级文本。
	// 64MB 的输入上限只管「压缩后」，这里必须再管「解压后」。
	if doc.UncompressedSize64 > uint64(maxDocTextBytes) {
		return "", fmt.Errorf("DOCX 正文解压后超过 %d MB，已拒绝（防解压炸弹）", maxDocTextBytes>>20)
	}
	rc, err := doc.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var buf strings.Builder
	inText := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "t" {
				inText = true
			}
		case xml.CharData:
			if inText {
				if buf.Len()+len(t) > maxDocTextBytes {
					return "", fmt.Errorf("DOCX 正文超过 %d MB，已中止解析（防内存耗尽）", maxDocTextBytes>>20)
				}
				buf.Write([]byte(t))
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inText = false
			}
			if t.Name.Local == "p" {
				buf.WriteString("\n")
			}
		}
	}
	return buf.String(), nil
}

// Options 导入参数。
type Options struct {
	Path       string
	DateStr    string
	Defer      bool
	Force      bool
	DryRun     bool
	KnownNames []string
}

// Import 执行导入。
func Import(db *sql.DB, client *llm.Client, opt Options) (Report, error) {
	title, sections, err := safeExtract(opt.Path)
	if err != nil {
		return Report{}, err
	}
	maskedSections, maskedAll, dropped, err := maskSections(db, sections, opt.KnownNames)
	if err != nil {
		return Report{}, err
	}
	sha := document.NormalizedSHA256(maskedAll)
	existing, err := document.FindDocument(db, sha)
	if err != nil {
		return Report{}, err
	}
	if existing != nil && !opt.Force {
		return Report{
			DocumentID: existing.ID, Title: existing.Title, SHA256: sha,
			Chars: existing.Chars, Status: existing.Status, DroppedLines: dropped,
			Duplicated: true, Warning: "同一份文档已导入过；如需重跑请使用 force",
		}, nil
	}
	if opt.DryRun {
		return Report{
			Title: title, SHA256: sha, Chars: len([]rune(maskedAll)),
			Status: "dry_run", Sections: len(maskedSections), DryRun: true,
			DroppedLines: dropped,
		}, nil
	}

	var documentID int64
	if existing != nil {
		documentID = existing.ID
		if err := document.ResetDocumentForForce(db, documentID); err != nil {
			return Report{}, err
		}
	} else {
		documentID, _, err = document.StoreDocument(
			db, sha, opt.Path, title, opt.DateStr, maskedSections, "")
		if err != nil {
			return Report{}, err
		}
	}

	report := Report{
		DocumentID: documentID, Title: title, SHA256: sha,
		Chars: len([]rune(maskedAll)), Status: "pending", Sections: len(maskedSections),
		DroppedLines: dropped,
	}
	if opt.Defer {
		return report, nil
	}
	result, err := pipeline.ProcessDocument(db, client, documentID, false, 1)
	if err != nil {
		report.Warning = "文档已保存为 pending，夜间任务会重试：" + err.Error()
		return report, nil
	}
	report.Status = "processed"
	report.Report = &result
	return report, nil
}

// maskSections 逐段脱敏，返回脱敏后的片段、拼接全文与被整行丢弃的行数。
//
// 两道防线缺一不可（与 app.redactForCloud 同口径）：
//  1. DropSensitiveLines 整行丢弃密码/密钥/令牌/卡号——Mask 只能替换不能丢行，
//     否则文档里的 "password: hunter2" 会带着口令原样进 prompt；
//  2. Mask 把手机号/证件/银行卡/IBAN/邮箱/已知姓名换成稳定占位符。
//
// 旧实现只做了第 2 步，导入文档这条路径等于没有整行丢弃这道防线。
func maskSections(db *sql.DB, sections []document.SectionInput, knownNames []string) ([]document.SectionInput, string, int, error) {
	existing, err := loadEntityMap(db)
	if err != nil {
		return nil, "", 0, err
	}
	persons, err := loadPersons(db)
	if err != nil {
		return nil, "", 0, err
	}
	known := append([]string{}, knownNames...)
	known = append(known, persons...)

	out := make([]document.SectionInput, 0, len(sections))
	var all strings.Builder
	droppedTotal := 0
	for _, section := range sections {
		filtered, dropped := privacy.DropSensitiveLines(section.Text)
		droppedTotal += dropped
		masked, newMap := privacy.Mask(filtered, known, existing)
		for ph, real := range newMap {
			existing[ph] = real
		}
		out = append(out, document.SectionInput{Label: section.Label, Text: masked})
		all.WriteString(masked)
		all.WriteString("\n\n")
	}
	if err := saveEntityMap(db, existing); err != nil {
		return nil, "", 0, err
	}
	return out, all.String(), droppedTotal, nil
}

func loadEntityMap(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query("SELECT placeholder, real_value FROM placeholder_map")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ph, real string
		if err := rows.Scan(&ph, &real); err != nil {
			return nil, err
		}
		out[ph] = real
	}
	return out, rows.Err()
}

func loadPersons(db *sql.DB) ([]string, error) {
	rows, err := db.Query("SELECT real_value FROM placeholder_map WHERE kind='person'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var people []string
	for rows.Next() {
		var real string
		if err := rows.Scan(&real); err != nil {
			return nil, err
		}
		people = append(people, real)
	}
	return people, rows.Err()
}

func saveEntityMap(db *sql.DB, mapping map[string]string) error {
	if len(mapping) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for ph, real := range mapping {
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
			ph, real, privacy.KindOf(ph)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ImportLegacy 旧路径：4000 字切块，逐块调用 legacy 两步整合。
func ImportLegacy(db *sql.DB, client *llm.Client, opt Options) (Report, error) {
	title, sections, err := safeExtract(opt.Path)
	if err != nil {
		return Report{}, err
	}
	var blocks []document.SectionInput
	for _, section := range sections {
		for _, chunk := range textutil.SplitText(section.Text, 4000) {
			blocks = append(blocks, document.SectionInput{Label: section.Label, Text: chunk})
		}
	}
	maskedSections, maskedAll, dropped, err := maskSections(db, blocks, opt.KnownNames)
	if err != nil {
		return Report{}, err
	}
	sha := document.NormalizedSHA256(maskedAll)
	existing, err := document.FindDocument(db, sha)
	if err != nil {
		return Report{}, err
	}
	if existing != nil && !opt.Force {
		return Report{
			DocumentID: existing.ID, Title: existing.Title, SHA256: sha,
			Chars: existing.Chars, Status: existing.Status, DroppedLines: dropped,
			Duplicated: true, Warning: "同一份文档已导入过；如需重跑请使用 force",
		}, nil
	}
	if opt.DryRun {
		return Report{
			Title: title, SHA256: sha, Chars: len([]rune(maskedAll)),
			Status: "dry_run", Sections: len(maskedSections), DryRun: true,
			DroppedLines: dropped,
		}, nil
	}

	var documentID int64
	var sectionsJSON string
	if existing != nil {
		documentID = existing.ID
		sectionsJSON = existing.SectionsJSON
		if err := document.ResetDocumentForForce(db, documentID); err != nil {
			return Report{}, err
		}
	} else {
		documentID, sectionsJSON, err = document.StoreDocument(
			db, sha, opt.Path, title, opt.DateStr, maskedSections, "")
		if err != nil {
			return Report{}, err
		}
	}

	var meta []struct {
		SegmentIDs []int64 `json:"segment_ids"`
	}
	_ = json.Unmarshal([]byte(sectionsJSON), &meta)

	total := graph.ConsolidationReport{Date: opt.DateStr, Mode: "legacy"}
	for _, item := range meta {
		result, err := legacy.Consolidate(db, client, opt.DateStr, item.SegmentIDs, time.Now())
		if err != nil {
			continue
		}
		total.Created += result.Created
		total.Merged += result.Merged
		total.Linked += result.Linked
		total.Ignored += result.Ignored
		total.Superseded += result.Superseded
		total.NodeIDs = append(total.NodeIDs, result.NodeIDs...)
	}
	now := time.Now().Format("2006-01-02T15:04:05")
	_, _ = db.Exec(
		"UPDATE document SET status='processed', processed_at=?, part_count=? WHERE id=?",
		now, len(meta), documentID)

	return Report{
		DocumentID: documentID, Title: title, SHA256: sha,
		Chars: len([]rune(maskedAll)), Status: "processed",
		Sections: len(maskedSections), DroppedLines: dropped, Report: &total,
	}, nil
}
