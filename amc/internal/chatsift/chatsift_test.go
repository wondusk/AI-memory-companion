package chatsift

import "testing"

func TestLowValueIsZero(t *testing.T) {
	r := DefaultRules()
	for _, text := range []string{"收到", "好的", "晚安", "今日打卡", "嗯", "+1", "谢谢"} {
		if got := r.Score(text, "", ""); got != 0 {
			t.Fatalf("%q 应判 0，实际 %.2f", text, got)
		}
	}
}

func TestHighValueScoresHigher(t *testing.T) {
	r := DefaultRules()
	rich := "明天下午 3 点开会，务必带上 Q3 报告，链接 https://example.com/plan 版本已发布"
	poor := "我们在聊一些日常的事情随便说说"
	rs := r.Score(rich, "", "")
	ps := r.Score(poor, "", "")
	if rs <= ps {
		t.Fatalf("高价值消息分数应更高：rich=%.2f poor=%.2f", rs, ps)
	}
	if rs < 0.5 {
		t.Fatalf("高价值消息分数偏低：%.2f", rs)
	}
	if rs > 1 || ps < 0 {
		t.Fatalf("分数越界：rich=%.2f poor=%.2f", rs, ps)
	}
}

func TestPriorityWordBoost(t *testing.T) {
	r := DefaultRules()
	withWord := "这个融资计划要尽快确认一下细节内容"
	without := "这个计划要尽快确认一下细节内容"
	if r.Score(withWord, "", "") <= r.Score(without, "", "") {
		t.Fatal("命中高优先级词应加分")
	}
}

func TestCandidatesFilterDedupSort(t *testing.T) {
	r := DefaultRules()
	captures := []string{
		"收到\n明天下午三点开产品评审会 记得带 Q3 报告\n好的",
		"明天下午三点开产品评审会 记得带 Q3 报告\n这是另一条普通闲聊内容随便说说",
	}
	got := CandidatesFromCaptures(captures, 0.3, r)
	if len(got) == 0 {
		t.Fatal("应至少保留一条高价值消息")
	}
	for i := 1; i < len(got); i++ {
		if got[i].Importance > got[i-1].Importance {
			t.Fatal("结果未按重要度降序")
		}
	}
	// 重复出现的评审会消息应只保留一次（注意：展示文本已归一化，中文间空格被折叠）
	seenText := map[string]int{}
	for _, c := range got {
		seenText[c.Text]++
	}
	if seenText["明天下午三点开产品评审会记得带 Q3 报告"] != 1 {
		t.Fatalf("重复消息应去重，实际出现 %d 次：%v", seenText["明天下午三点开产品评审会记得带 Q3 报告"], seenText)
	}
	// 闲聊被过滤
	for _, c := range got {
		if c.Text == "收到" || c.Text == "好的" {
			t.Fatalf("闲聊不应入选：%q", c.Text)
		}
	}
}

func TestParseCapturesDropsNoise(t *testing.T) {
	pages := []string{
		"14:32\n星期三\n张三加入了群聊\n2026-12-01\n明天下午三点开产品评审会 记得带 Q3 报告\n李四撤回了一条消息\n---\n这是另一条有效内容 讲的是版本发布计划\n14:33\n明天下午三点开产品评审会 记得带 Q3 报告",
	}
	got := ParseCaptures(pages)
	// 注意：中文与「报告」之间的空格经归一化会折叠，故期望文本无该空格。
	want := map[string]bool{
		"明天下午三点开产品评审会记得带 Q3 报告": true,
		"这是另一条有效内容讲的是版本发布计划":    true,
	}
	if len(got) != len(want) {
		t.Fatalf("期望 %d 条，实际 %d 条：%#v", len(want), len(got), got)
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("不应保留噪声行：%q", g)
		}
	}
}

func TestNormalizeCJKSpace(t *testing.T) {
	// Windows 系统 OCR 逐字插空格；归一化后应与无空格版本等价、指纹一致。
	spaced := "今天 下午 三点 开会 记得 带 报告"
	tight := "今天下午三点开会记得带报告"
	if Fingerprint(spaced, "", "") != Fingerprint(tight, "", "") {
		t.Fatal("逐字空格与无空格应产生相同指纹")
	}
	// 英文单词间空格在展示文本里应保留（Fingerprint 本就会剥离全部空白，故用归一化后的展示文本判断）。
	if normalizeSpace("hello world") != "hello world" {
		t.Fatal("英文单词间空格不应被吞掉")
	}
}

func TestFoldDupPunct(t *testing.T) {
	if got := normalizeSpace("第三条： ： 据库升级 ， ， 资 5000 万"); got != "第三条：据库升级，资 5000 万" {
		t.Fatalf("重复/多余标点未折叠：%q", got)
	}
}

func TestFoldFragmentsDropsSubstrings(t *testing.T) {
	lines := []string{
		"第三条：据库升级到v9，资5000万，本1.2已上线 https://example.com/r9",
		"据库升级到v9，资5000万",           // 上一行的子串 → 丢
		"线 https://example.com/r9", // 上一行的子串 → 丢
		"第四条：周一 9:00 实验室例会，得带实验报告", // 独立保留
	}
	got := foldFragments(lines)
	if len(got) != 2 {
		t.Fatalf("应折叠为 2 条，实际 %d：%#v", len(got), got)
	}
	if got[0] != lines[0] || got[1] != lines[3] {
		t.Fatalf("保留行不正确：%#v", got)
	}
}

func TestFingerprintNormalizesFullWidth(t *testing.T) {
	// OCR 把 URL 的冒号识别成全角时，指纹应与半角一致，避免重复入库。
	a := Fingerprint("版本已上线 https://example.com/q4", "", "")
	b := Fingerprint("版本已上线 https：//example.com/q4", "", "")
	if a != b {
		t.Fatal("全角冒号应归一化后产生相同指纹")
	}
}

func TestFingerprintStable(t *testing.T) {
	a := Fingerprint("你好   世界", "群A", "张三")
	b := Fingerprint(" 你好 世界 ", "群A", "张三")
	if a != b {
		t.Fatalf("指纹应稳定：%s != %s", a, b)
	}
	c := Fingerprint("你好世界", "群B", "张三")
	if a == c {
		t.Fatalf("不同群应产生不同指纹")
	}
}
