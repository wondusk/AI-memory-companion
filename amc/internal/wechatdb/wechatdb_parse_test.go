package wechatdb

import "testing"

// TestNormalizeVoiceLength 验证语音消息带时长（voicelength 毫秒 → 秒）。
func TestNormalizeVoiceLength(t *testing.T) {
	xml := `<msg><voicemsg voicelength="12500" /></msg>`
	if got := normalizeContent(xml, 34); got != "[语音 13秒]" {
		t.Fatalf("语音应带时长，实际 %q", got)
	}
	if got := normalizeContent("", 34); got != "[语音]" {
		t.Fatalf("无时长应回退占位，实际 %q", got)
	}
}

// TestParseAppMessageFileSize 验证文件消息会附上大小。
func TestParseAppMessageFileSize(t *testing.T) {
	raw := `<msg><appmsg appid=""><type>6</type><title>季度报告.docx</title><des></des><totalsize>2411724</totalsize></appmsg></msg>`
	content, _, _ := parseAppMessage(raw)
	want := "[文件] 季度报告.docx（2.3 MB）"
	if content != want {
		t.Fatalf("文件消息应带大小，实际 %q，期望 %q", content, want)
	}
}

// TestHumanBytes 覆盖大小格式化。
func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{
		512:      "512 B",
		2411724:  "2.3 MB",
		1 << 30:  "1.0 GB",
	}
	for in, want := range cases {
		if got := humanBytes(in); got != want {
			t.Fatalf("humanBytes(%d)=%q, 期望 %q", in, got, want)
		}
	}
}
