package agent

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/store"
)

type fakeLLM struct {
	srv    *httptest.Server
	client *llm.Client
	mu     sync.Mutex
	calls  int
}

func newFakeLLM(t *testing.T, respond func(system, user string) string) *fakeLLM {
	t.Helper()
	t.Setenv("AMC_NATIVE_TOOLS", "0")
	f := &fakeLLM{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			System   string `json:"system"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := ""
		if len(req.Messages) > 0 {
			user = req.Messages[0].Content
		}
		f.mu.Lock()
		f.calls++
		f.mu.Unlock()
		text := respond(req.System, user)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	}))
	t.Cleanup(f.srv.Close)
	f.client = llm.New(config.LLMConfig{
		APIKey: "test", BaseURL: f.srv.URL, Model: "test",
		MaxTokens: 4096, Timeout: 5 * time.Second,
	})
	return f
}

func (f *fakeLLM) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func resetBriefCache() {
	briefCache.mu.Lock()
	briefCache.briefs = nil
	briefCache.contents = nil
	briefCache.at = time.Time{}
	briefCache.mu.Unlock()
}

func insertNode(t *testing.T, db *sql.DB, summary, content string) int64 {
	t.Helper()
	return insertNodeWithTitle(t, db, "洛必达法则", summary, content)
}

func insertNodeWithTitle(t *testing.T, db *sql.DB, title, summary, content string) int64 {
	t.Helper()
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at)
		VALUES ('concept',?,?,?,0.6,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00')`, title, content, summary)
	if err != nil {
		t.Fatalf("插入节点失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestDigestDaySingleBatch(t *testing.T) {
	segments := []SegmentPayload{
		{SegmentID: 1, TS: "2026-11-30T09:00:00", Text: "早上学了极限"},
		{SegmentID: 2, TS: "2026-11-30T10:00:00", Text: "下午做了洛必达练习"},
	}
	fake := newFakeLLM(t, func(system, user string) string {
		return `{"summary":"学习了洛必达","topics":["高数","极限","高数"],
			"parts":[
				{"type":"concept","title":"洛必达法则","summary":"","content":"0/0 型极限可分别求导","importance":1.5,"source_segment_ids":[2,1,999]},
				{"type":"bogus","title":"坏类型","content":"x","source_segment_ids":[1]},
				{"type":"fact","title":"","content":"缺标题","source_segment_ids":[1]}
			]}`
	})
	digest, err := DigestDay(fake.client, segments, "2026-11-30")
	if err != nil {
		t.Fatalf("DigestDay 失败: %v", err)
	}
	if digest.BatchCount != 1 {
		t.Fatalf("批次数应为 1，实际 %d", digest.BatchCount)
	}
	if len(digest.Parts) != 1 {
		t.Fatalf("应只保留 1 个有效 part，实际 %d", len(digest.Parts))
	}
	part := digest.Parts[0]
	if part.Summary != "0/0 型极限可分别求导" {
		t.Fatalf("空 summary 应回退到 content，实际 %q", part.Summary)
	}
	if part.Importance != 1 {
		t.Fatalf("importance 应被钳制到 1，实际 %v", part.Importance)
	}
	if !reflect.DeepEqual(part.SegmentIDs, []int64{1, 2}) {
		t.Fatalf("来源片段应过滤 999 并排序，实际 %v", part.SegmentIDs)
	}
	if !reflect.DeepEqual(digest.Topics, []string{"高数", "极限"}) {
		t.Fatalf("topics 应去重，实际 %v", digest.Topics)
	}
}

func TestDigestDayMergesBatches(t *testing.T) {
	segments := []SegmentPayload{
		{SegmentID: 1, Text: strings.Repeat("甲", 15000)},
		{SegmentID: 2, Text: strings.Repeat("乙", 15000)},
	}
	fake := newFakeLLM(t, func(system, user string) string {
		if strings.Contains(system, "合并步骤") {
			return `{"summary":"合并摘要","topics":["合并"],
				"parts":[{"type":"fact","title":"合并条目","content":"合并内容","importance":0.7,"source_segment_ids":[1,2]}]}`
		}
		return `{"summary":"批次摘要","topics":["批次"],
			"parts":[{"type":"fact","title":"批次条目","content":"批次内容","importance":0.4,"source_segment_ids":[1,2]}]}`
	})
	digest, err := DigestDay(fake.client, segments, "2026-11-30")
	if err != nil {
		t.Fatalf("DigestDay 失败: %v", err)
	}
	if digest.BatchCount != 2 {
		t.Fatalf("两个超预算片段应分成 2 批，实际 %d", digest.BatchCount)
	}
	if fake.callCount() != 3 {
		t.Fatalf("应为 2 次分批 + 1 次合并，实际调用 %d 次", fake.callCount())
	}
	if digest.Summary != "合并摘要" || len(digest.Parts) != 1 || digest.Parts[0].Title != "合并条目" {
		t.Fatalf("应使用合并结果，实际 %+v", digest)
	}
	if !reflect.DeepEqual(digest.Parts[0].SegmentIDs, []int64{1, 2}) {
		t.Fatalf("合并后的来源片段错误: %v", digest.Parts[0].SegmentIDs)
	}
}

func TestPlanUpdatesLoadsRequestedDetail(t *testing.T) {
	db := testDB(t)
	nodeID := insertNode(t, db, "旧摘要", "旧内容")
	resetBriefCache()

	parts := []graph.MemoryPart{{
		Index: 0, Type: "concept", Title: "洛必达", Summary: "新摘要",
		Content: "新内容", Importance: 0.8, SegmentIDs: []int64{1},
	}}
	fake := newFakeLLM(t, func(system, user string) string {
		if strings.Contains(system, "最终决策轮") {
			return fmt.Sprintf(`{"decisions":[{"part_index":0,"action":"merge",
				"target_node_id":%d,"relation":"related",
				"content":"合并后内容","summary":"合并后摘要","importance":0.9}]}`, nodeID)
		}
		return fmt.Sprintf(`{"decisions":[{"part_index":0,"action":"create","importance":0.7}],
			"detail_requests":[{"node_id":%d,"for_part_index":0,"reason":"确认条件"}]}`, nodeID)
	})

	result, err := PlanUpdates(db, fake.client, parts, map[string]any{"date": "2026-11-30"}, 1)
	if err != nil {
		t.Fatalf("PlanUpdates 失败: %v", err)
	}
	if result.DetailRounds != 1 {
		t.Fatalf("应进行 1 轮详情读取，实际 %d", result.DetailRounds)
	}
	if !reflect.DeepEqual(result.RequestedNodeIDs, []int64{nodeID}) {
		t.Fatalf("请求的节点 ID 错误: %v", result.RequestedNodeIDs)
	}
	if len(result.Updates) != 1 {
		t.Fatalf("应有 1 条最终决策，实际 %d", len(result.Updates))
	}
	update := result.Updates[0]
	if update.Action != "merge" || update.TargetNodeID != nodeID || update.Content != "合并后内容" {
		t.Fatalf("最终决策应来自第二轮 merge，实际 %+v", update)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("不应有警告，实际 %v", result.Warnings)
	}
}

func TestPlanUpdatesRejectsUnknownTarget(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	parts := []graph.MemoryPart{{
		Index: 0, Type: "fact", Title: "标题", Content: "内容", Importance: 0.5,
	}}
	fake := newFakeLLM(t, func(system, user string) string {
		return `{"decisions":[{"part_index":0,"action":"create","target_node_id":999,"importance":0.5}]}`
	})
	result, err := PlanUpdates(db, fake.client, parts, nil, 0)
	if err != nil {
		t.Fatalf("PlanUpdates 失败: %v", err)
	}
	if result.Updates[0].TargetNodeID != 0 {
		t.Fatalf("索引外的 target 应被清空，实际 %d", result.Updates[0].TargetNodeID)
	}
	if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "不在索引中") {
		t.Fatalf("应记录索引外 target 警告，实际 %v", result.Warnings)
	}
}

func TestPlanUpdatesRequiresDecisions(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	fake := newFakeLLM(t, func(system, user string) string {
		return `{"decisions":[]}`
	})
	parts := []graph.MemoryPart{{Index: 0, Type: "fact", Title: "标题", Content: "内容"}}
	if _, err := PlanUpdates(db, fake.client, parts, nil, 0); err == nil {
		t.Fatal("没有 decisions 时应返回错误")
	}
}

func TestBuildPartCandidatesRecallsByContent(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	target := insertNodeWithTitle(t, db, "洛必达法则", "0/0 型极限可分别求导",
		"当极限是 0/0 型时，可对分子分母分别求导；还需确认导数极限存在。")
	insertNodeWithTitle(t, db, "番茄炒蛋", "家常菜做法", "鸡蛋打散，热锅下油，先炒蛋再下番茄。")

	parts := []graph.MemoryPart{{
		Index: 0, Type: "concept", Title: "洛必达法则", Summary: "导数极限存在",
		Content: "补充条件", Importance: 0.7,
	}}
	candidates, err := BuildPartCandidates(db, parts)
	if err != nil {
		t.Fatalf("BuildPartCandidates 失败: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("只应召回相关节点，实际 %d 个: %+v", len(candidates), candidates)
	}
	if candidates[0].NodeID != target || candidates[0].PartIndex != 0 {
		t.Fatalf("候选节点或 part_index 错误: %+v", candidates[0])
	}
	if !strings.Contains(candidates[0].Content, "导数极限存在") {
		t.Fatalf("候选应带正文摘录，实际 %q", candidates[0].Content)
	}
}

func TestBuildPartCandidatesCapsAndTruncates(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	for i := 0; i < MaxPartCandidates+3; i++ {
		insertNodeWithTitle(t, db, "洛必达法则", "洛必达法则笔记", strings.Repeat("洛必达法则求导", 100))
	}
	parts := []graph.MemoryPart{{Index: 0, Type: "concept", Title: "洛必达法则", Summary: "求导"}}
	candidates, err := BuildPartCandidates(db, parts)
	if err != nil {
		t.Fatalf("BuildPartCandidates 失败: %v", err)
	}
	if len(candidates) != MaxPartCandidates {
		t.Fatalf("每个 part 最多 %d 个候选，实际 %d", MaxPartCandidates, len(candidates))
	}
	if !strings.HasSuffix(candidates[0].Content, "…") {
		t.Fatalf("超长正文应被截断，实际 %q", candidates[0].Content)
	}
}

func TestPlanUpdatesSendsPartCandidates(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	nodeID := insertNodeWithTitle(t, db, "洛必达法则", "旧摘要", "旧内容：0/0 型可分别求导")
	parts := []graph.MemoryPart{{
		Index: 0, Type: "concept", Title: "洛必达法则", Summary: "新摘要", Content: "新内容",
	}}
	var seen string
	fake := newFakeLLM(t, func(system, user string) string {
		seen = user
		return fmt.Sprintf(`{"decisions":[{"part_index":0,"action":"merge",
			"target_node_id":%d,"content":"合并内容","summary":"合并摘要"}]}`, nodeID)
	})
	result, err := PlanUpdates(db, fake.client, parts, nil, 0)
	if err != nil {
		t.Fatalf("PlanUpdates 失败: %v", err)
	}
	if !strings.Contains(seen, "part_candidates") {
		t.Fatal("管理 agent 的输入应包含 part_candidates")
	}
	if !strings.Contains(seen, "旧内容：0/0 型可分别求导") {
		t.Fatal("part_candidates 应带已有节点正文摘录")
	}
	if result.Updates[0].TargetNodeID != nodeID {
		t.Fatalf("候选节点应可作为 merge 目标，实际 %d", result.Updates[0].TargetNodeID)
	}
}

func TestReadDocumentSinglePass(t *testing.T) {
	sections := []DocumentSection{
		{Index: 0, Label: "p.1", Text: "文档正文", SegmentIDs: []int64{10}},
	}
	fake := newFakeLLM(t, func(system, user string) string {
		return `{"title":"","overview":"","topics":["线代"],
			"parts":[{"type":"concept","title":"矩阵","content":"完整内容","importance":0.4,"source_segment_ids":[10,11]}]}`
	})
	digest, err := ReadDocument(fake.client, sections, "讲义")
	if err != nil {
		t.Fatalf("ReadDocument 失败: %v", err)
	}
	if digest.Hierarchical {
		t.Fatal("小文档不应走分段阅读")
	}
	if digest.SectionCount != 1 {
		t.Fatalf("段数应为 1，实际 %d", digest.SectionCount)
	}
	if digest.Title != "讲义" {
		t.Fatalf("空标题应回退到传入标题，实际 %q", digest.Title)
	}
	if digest.Overview != "完整内容" {
		t.Fatalf("空 overview 应回退到首个 part 摘要，实际 %q", digest.Overview)
	}
	if !reflect.DeepEqual(digest.Parts[0].SegmentIDs, []int64{10}) {
		t.Fatalf("来源片段应过滤 11，实际 %v", digest.Parts[0].SegmentIDs)
	}
}

func TestReadDocumentHierarchical(t *testing.T) {
	sections := []DocumentSection{
		{Index: 0, Label: "p.1", Text: strings.Repeat("甲", 9000), SegmentIDs: []int64{10}},
		{Index: 1, Label: "p.2", Text: strings.Repeat("乙", 9000), SegmentIDs: []int64{11}},
		{Index: 2, Label: "p.3", Text: strings.Repeat("丙", 9000), SegmentIDs: []int64{12}},
	}
	fake := newFakeLLM(t, func(system, user string) string {
		switch {
		case strings.Contains(system, "分段阅读"):
			return `{"section_title":"段","section_summary":"段摘要","topics":["段"],
				"parts":[{"type":"fact","title":"段要点","content":"段内容","importance":0.5,"source_segment_ids":[10,11,12]}]}`
		case strings.Contains(system, "综合步骤"):
			return `{"title":"综合标题","overview":"总览","topics":["综合"],
				"parts":[{"type":"fact","title":"综合要点","content":"综合内容","importance":0.6,"source_segment_ids":[10,11,12]}]}`
		default:
			return `{"title":"不应走到单次阅读","overview":"x","parts":[]}`
		}
	})
	digest, err := ReadDocument(fake.client, sections, "讲义")
	if err != nil {
		t.Fatalf("ReadDocument 失败: %v", err)
	}
	if !digest.Hierarchical {
		t.Fatal("超预算文档应走分段 + 综合")
	}
	if digest.SectionCount != 3 {
		t.Fatalf("段数应为 3，实际 %d", digest.SectionCount)
	}
	if digest.Overview != "总览" || len(digest.Parts) != 1 || digest.Parts[0].Title != "综合要点" {
		t.Fatalf("应使用综合结果，实际 %+v", digest)
	}
	if !reflect.DeepEqual(digest.Parts[0].SegmentIDs, []int64{10, 11, 12}) {
		t.Fatalf("综合阶段应允许全部来源片段，实际 %v", digest.Parts[0].SegmentIDs)
	}
}

func TestBuildNodeIndexFallsBackToContent(t *testing.T) {
	db := testDB(t)
	insertNode(t, db, "", strings.Repeat("矩阵", 120))
	resetBriefCache()
	index, err := BuildNodeIndex(db, nil, 10, "")
	if err != nil {
		t.Fatalf("BuildNodeIndex 失败: %v", err)
	}
	if len(index) != 1 {
		t.Fatalf("应返回 1 个节点，实际 %d", len(index))
	}
	if strings.TrimSpace(index[0].Summary) == "" {
		t.Fatal("空 summary 应回退到 content 摘要")
	}
	none, err := BuildNodeIndex(db, nil, 0, "")
	if err != nil || none != nil {
		t.Fatalf("limit=0 应返回空索引，实际 %v, %v", none, err)
	}
}
