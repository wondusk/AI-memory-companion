package main

import (
	"context"
	"testing"
)

func TestCancelChatScanCancelsContext(t *testing.T) {
	a := NewApp()
	if a.CancelChatScan() {
		t.Fatal("没有扫描时不应返回 true")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.chatScanCancel = cancel
	if !a.CancelChatScan() {
		t.Fatal("运行中的扫描应接受取消")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("取消绑定没有关闭扫描 Context")
	}
}

// TestChatWritePersistentDedup 验证：同批重复与跨次重复都只入库一次（持久去重基于 segment.chat_meta 指纹）。
func TestChatWritePersistentDedup(t *testing.T) {
	a := newTestApp(t)

	msgs := []string{
		"明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan",
		"明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan", // 批内重复
		"融资 8000 万，本周五上线新版本",
	}

	first, err := a.ChatWriteCandidates(msgs)
	if err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if first.Written != 2 {
		t.Fatalf("首次应写入 2 条（批内去重），实际 %d（skipped=%d）", first.Written, first.Skipped)
	}
	if first.Skipped != 1 {
		t.Fatalf("首次应跳过 1 条批内重复，实际 skipped=%d", first.Skipped)
	}

	// 再读一次同样内容：全部应因库中已存在而被跳过。
	second, err := a.ChatWriteCandidates(msgs)
	if err != nil {
		t.Fatalf("二次写入失败: %v", err)
	}
	if second.Written != 0 {
		t.Fatalf("二次不应新增，实际 written=%d", second.Written)
	}
	if second.Skipped < 2 {
		t.Fatalf("二次应跳过全部重复，实际 skipped=%d", second.Skipped)
	}

	// 库中 source=chat 且 chat_meta 非空的片段数应为 2。
	var n int
	if err := a.db.QueryRow("SELECT COUNT(*) FROM segment WHERE source='chat' AND chat_meta<>''").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("chat 片段去重后应为 2，实际 %d", n)
	}

	// 新的一条内容应仍能写入。
	third, err := a.ChatWriteCandidates([]string{"下周一截止，务必提交论文终稿"})
	if err != nil {
		t.Fatalf("新内容写入失败: %v", err)
	}
	if third.Written != 1 {
		t.Fatalf("新内容应写入 1 条，实际 %d", third.Written)
	}
}

// TestChatWriteItemsPersistsOrigin 验证带来源会话的写入会把 chat_origin 落库（脱敏后）。
func TestChatWriteItemsPersistsOrigin(t *testing.T) {
	a := newTestApp(t)

	out, err := a.ChatWriteItems([]ChatWriteItem{
		{Text: "明天上午十点评审上线方案", Origin: "测试群"},
	})
	if err != nil {
		t.Fatalf("带来源写入失败: %v", err)
	}
	if out.Written != 1 {
		t.Fatalf("应写入 1 条，实际 %d", out.Written)
	}
	var origin string
	if err := a.db.QueryRow("SELECT chat_origin FROM segment WHERE id=?", out.SegmentIDs[0]).Scan(&origin); err != nil {
		t.Fatal(err)
	}
	if origin != "测试群" {
		t.Fatalf("来源应保留（无敏感词时不脱敏），实际 %q", origin)
	}

	// 不带来源的写入保持空字符串。
	out2, err := a.ChatWriteItems([]ChatWriteItem{{Text: "周五之前给出最终的数据口径"}})
	if err != nil {
		t.Fatalf("无来源写入失败: %v", err)
	}
	if out2.Written != 1 {
		t.Fatalf("应写入 1 条，实际 %d", out2.Written)
	}
	var empty string
	if err := a.db.QueryRow("SELECT chat_origin FROM segment WHERE id=?", out2.SegmentIDs[0]).Scan(&empty); err != nil {
		t.Fatal(err)
	}
	if empty != "" {
		t.Fatalf("无来源应为空，实际 %q", empty)
	}
}
