package main

import (
	"testing"
	"time"

	"amc/internal/memory"
)

// insertNode 插一个测试节点，返回 id。
func insertNode(t *testing.T, a *App, nodeType, title, content string) int64 {
	t.Helper()
	now := time.Now().Format("2006-01-02T15:04:05")
	res, err := a.db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days)
		VALUES (?, ?, ?, '', 0.6, 'active', '[]', ?, ?, 0, 1)`,
		nodeType, title, content, now, now)
	if err != nil {
		t.Fatalf("插入节点失败: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("取节点 id 失败: %v", err)
	}
	return id
}

func historyActions(t *testing.T, a *App, nodeID int64) []string {
	t.Helper()
	rows, err := a.db.Query("SELECT action FROM node_history WHERE node_id=? ORDER BY id", nodeID)
	if err != nil {
		t.Fatalf("读 node_history 失败: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatalf("扫描 node_history 失败: %v", err)
		}
		out = append(out, action)
	}
	return out
}

// 聊天里应用的 delete 以前不写 node_history：改错了没有任何回退依据
// （夜间整合那条路径一直有）。这里锁住「先留快照再归档」。
func TestApplyProposalDeleteWritesHistory(t *testing.T) {
	a := newTestApp(t)
	id := insertNode(t, a, "fact", "洛必达法则", "0/0 型极限")

	ok, err := a.ApplyProposal(memory.Proposal{Action: "delete", NodeID: id})
	if err != nil || !ok {
		t.Fatalf("删除提议应当成功，实际 ok=%v err=%v", ok, err)
	}
	var status string
	if err := a.db.QueryRow("SELECT status FROM node WHERE id=?", id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "archived" {
		t.Fatalf("节点应被归档，实际 %q", status)
	}
	if got := historyActions(t, a, id); len(got) != 1 || got[0] != "proposal_delete" {
		t.Fatalf("应留下 proposal_delete 快照，实际 %v", got)
	}
}

// day 节点不可删除：ArchiveNode 返回 (false, nil)，旧实现直接当成功报上去，
// 前端于是提示"已删除该记忆"而库里什么都没变。
func TestApplyProposalDeleteDayNodeFailsLoudly(t *testing.T) {
	a := newTestApp(t)
	id := insertNode(t, a, "day", "2026-12-13", "当天的时间锚点")

	ok, err := a.ApplyProposal(memory.Proposal{Action: "delete", NodeID: id})
	if err == nil {
		t.Fatal("day 节点的删除提议必须报错，不能静默返回 false")
	}
	if ok {
		t.Fatal("day 节点的删除提议不能报成功")
	}
	var status string
	if err := a.db.QueryRow("SELECT status FROM node WHERE id=?", id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Fatalf("day 节点应保持 active，实际 %q", status)
	}
}

// update 同样要留快照，并且「什么都没改」不能报成功。
func TestApplyProposalUpdateWritesHistoryAndDetectsNoOp(t *testing.T) {
	a := newTestApp(t)
	id := insertNode(t, a, "fact", "旧标题", "旧内容")

	ok, err := a.ApplyProposal(memory.Proposal{
		Action: "update", NodeID: id, Title: "新标题", Content: "新内容",
	})
	if err != nil || !ok {
		t.Fatalf("修改提议应当成功，实际 ok=%v err=%v", ok, err)
	}
	if got := historyActions(t, a, id); len(got) != 1 || got[0] != "proposal_update" {
		t.Fatalf("应留下 proposal_update 快照，实际 %v", got)
	}
	var title string
	if err := a.db.QueryRow("SELECT title FROM node WHERE id=?", id).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "新标题" {
		t.Fatalf("标题应被改写，实际 %q", title)
	}

	// 模型给出的内容与库里完全一致：什么都没写，不能报成功。
	ok, err = a.ApplyProposal(memory.Proposal{Action: "update", NodeID: id, Title: "新标题"})
	if err == nil || ok {
		t.Fatalf("无实际改动的提议应当报错且不报成功，实际 ok=%v err=%v", ok, err)
	}
}

// 模型可能给出一条「没有任何字段」的 update：不能当成功，也不该留快照。
func TestApplyProposalUpdateWithoutFieldsRejected(t *testing.T) {
	a := newTestApp(t)
	id := insertNode(t, a, "fact", "标题", "内容")

	ok, err := a.ApplyProposal(memory.Proposal{Action: "update", NodeID: id})
	if err == nil || ok {
		t.Fatalf("空提议应当报错且不报成功，实际 ok=%v err=%v", ok, err)
	}
	if got := historyActions(t, a, id); len(got) != 0 {
		t.Fatalf("空提议不该留快照，实际 %v", got)
	}
}
