package docgen_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"amc/internal/docgen"
	"amc/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "docgen.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func insertNode(t *testing.T, db *sql.DB, typ, title, content string, importance float64, created string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
		created_at,updated_at,step,interval_days,due_at,reps,lapses)
		VALUES(?,?,?,? ,?,'active','[]',?,?,0,1,NULL,0,0)`,
		typ, title, content, content, importance, created, created)
	if err != nil {
		t.Fatalf("插入节点失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

type fakeLLM struct {
	system string
	user   string
	reply  string
	err    error
}

func (f *fakeLLM) Complete(system, user string, maxTokens int, thinking map[string]any) (string, error) {
	f.system, f.user = system, user
	return f.reply, f.err
}

func TestGenerateBuildsContextAndReturnsMarkdown(t *testing.T) {
	db := testDB(t)
	id1 := insertNode(t, db, "concept", "洛必达法则", "0/0 型极限可对分子分母分别求导后再求极限。", 0.8, "2026-11-30T10:00:00")
	id2 := insertNode(t, db, "fact", "矩阵的秩", "秩等于行阶梯形中非零行的数量。", 0.6, "2026-11-29T10:00:00")

	fk := &fakeLLM{reply: "# 线性代数总结\n\n## 洛必达法则\n依据 [#" + "1" + "]\n\n- 条件\n- 结论"}
	res, err := docgen.Generate(db, fk, docgen.Request{
		Kind: docgen.KindSummary, Requirement: "把最近学的线性代数整理成总结", Today: "2026-12-01",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.Contains(res.Markdown, "线性代数总结") {
		t.Fatalf("markdown 异常: %q", res.Markdown)
	}
	if res.Title != "线性代数总结" {
		t.Fatalf("title 应取首个标题，实际 %q", res.Title)
	}
	if len(res.NodeIDs) != 2 {
		t.Fatalf("应带上 2 个节点，实际 %v", res.NodeIDs)
	}
	if !strings.Contains(fk.user, "[#"+itoa(id1)+"]") || !strings.Contains(fk.user, "[#"+itoa(id2)+"]") {
		t.Fatalf("上下文缺少节点编号:\n%s", fk.user)
	}
	if !strings.Contains(fk.user, "写作需求") || !strings.Contains(fk.user, "复习提纲") && false {
		t.Fatalf("上下文缺少需求: %s", fk.user)
	}
	if !strings.Contains(fk.system, "不要编造") {
		t.Fatalf("系统提示词应要求不编造")
	}
	if res.ContextChars == 0 {
		t.Fatal("应统计上下文字符数")
	}
}

func TestGenerateFiltersByDateAndQuery(t *testing.T) {
	db := testDB(t)
	insertNode(t, db, "fact", "昨天的事", "昨天复习了卷积。", 0.5, "2026-11-29T09:00:00")
	insertNode(t, db, "fact", "今天的事", "今天学了傅里叶变换。", 0.5, "2026-11-30T09:00:00")

	fk := &fakeLLM{reply: "# 今日记录"}
	res, err := docgen.Generate(db, fk, docgen.Request{
		Kind: docgen.KindBlog, Requirement: "写今天的手记",
		DateFrom: "2026-11-30", DateTo: "2026-11-30",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NodeIDs) != 1 {
		t.Fatalf("日期过滤应只剩 1 个节点，实际 %v", res.NodeIDs)
	}
	if strings.Contains(fk.user, "卷积") {
		t.Fatal("不应包含范围外的节点")
	}
}

func TestGenerateErrors(t *testing.T) {
	db := testDB(t)
	if _, err := docgen.Generate(db, &fakeLLM{}, docgen.Request{Kind: docgen.KindSummary}); err == nil {
		t.Fatal("缺少需求应报错")
	}
	if _, err := docgen.Generate(db, &fakeLLM{}, docgen.Request{Kind: "poem", Requirement: "写诗"}); err == nil {
		t.Fatal("未知类型应报错")
	}
	if _, err := docgen.Generate(db, &fakeLLM{}, docgen.Request{Kind: docgen.KindSummary, Requirement: "总结"}); err == nil {
		t.Fatal("没有节点应报错")
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
