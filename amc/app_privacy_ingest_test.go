package main

import (
	"strings"
	"testing"
)

// TestIngestTextDropsSensitiveLines 手动输入与屏幕采集同口径：
// 密码/密钥/卡号整行丢弃，不得以明文进入 segment.text_masked 后再上云。
func TestIngestTextDropsSensitiveLines(t *testing.T) {
	a := newTestApp(t)
	text := "客户张三电话 138 1234 5678\npassword: hunter2\n备注内容保留"
	resp, err := a.IngestText(text, "", []string{"张三"})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	var stored string
	if err := a.db.QueryRow("SELECT text_masked FROM segment WHERE source='manual' ORDER BY id DESC LIMIT 1").
		Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "hunter2") {
		t.Fatalf("明文口令不应入库/上云：%q", stored)
	}
	if !strings.Contains(stored, "备注内容保留") {
		t.Fatalf("普通内容不应被误删：%q", stored)
	}
	if strings.Contains(stored, "138 1234 5678") {
		t.Fatalf("手机号应被脱敏：%q", stored)
	}
	if resp.Masked != stored {
		t.Fatalf("返回的脱敏文本应与入库一致")
	}
}
