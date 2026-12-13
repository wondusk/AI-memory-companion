package main

import (
	"strings"
	"testing"

	"amc/internal/qqdb"
	"amc/internal/wechatdb"
)

// 会话名与发言人昵称是真实身份，而 Mask 只认占位符表里的姓名和手机号/证件号这类
// 形状——过去的实现只脱敏正文，昵称原样发给了模型。
func TestSpeakerLabelsKeepsMultiCharNamesForMasking(t *testing.T) {
	labels, maskNames := speakerLabels([]string{"张三", "李四", "张三", "", "对方"})

	if labels["张三"] != "张三" || labels["李四"] != "李四" {
		t.Errorf("多字昵称应原样保留、交给 Mask 脱敏，实际 %v", labels)
	}
	if len(maskNames) != 2 {
		t.Errorf("应收集到 2 个待脱敏昵称，实际 %v", maskNames)
	}
	if _, ok := labels["对方"]; ok {
		t.Errorf("占位的「对方」不该进映射：%v", labels)
	}
}

// 单字昵称不能交给 Mask：它对 knownNames 是整篇 ReplaceAll，
// 「妈妈」会被换成「[人物1]妈」，把转录搅坏。
func TestSpeakerLabelsAnonymizesSingleCharNames(t *testing.T) {
	labels, maskNames := speakerLabels([]string{"妈", "我"})

	if labels["妈"] != "发言人1" || labels["我"] != "发言人2" {
		t.Errorf("单字昵称应换成「发言人N」，实际 %v", labels)
	}
	if len(maskNames) != 0 {
		t.Errorf("单字昵称不该进整篇替换名单：%v", maskNames)
	}
}

func TestChatTitleLabel(t *testing.T) {
	if got, names := chatTitleLabel("项目群"); got != "项目群" || len(names) != 1 {
		t.Errorf("多字会话名应保留并交给 Mask，实际 %q %v", got, names)
	}
	if got, names := chatTitleLabel("家"); got != "某会话" || len(names) != 0 {
		t.Errorf("单字会话名应换成「某会话」，实际 %q %v", got, names)
	}
	if got, names := chatTitleLabel("  "); got != "" || names != nil {
		t.Errorf("空会话名应保持空，实际 %q %v", got, names)
	}
}

// 端到端：转录 + 昵称脱敏后，昵称与会话名都不得出现在发往云端的文本里。
func TestWeChatTranscriptHidesNicknames(t *testing.T) {
	a := newTestApp(t)
	msgs := []wechatdb.Message{
		{Time: "10:00", Sender: "张三", Type: 1, Content: "明天几点开会？"},
		{Time: "10:01", Sender: "妈", Type: 1, Content: "记得吃饭"},
		{Time: "10:02", Sender: "", Type: 1, Content: "好的"},
	}
	senders := make([]string, 0, len(msgs))
	for _, m := range msgs {
		senders = append(senders, m.Sender)
	}
	labels, maskNames := speakerLabels(senders)
	title, titleNames := chatTitleLabel("张三的项目群")
	transcript := a.redactForCloudWith(
		buildTranscript(msgs, title, labels, 6000),
		append(maskNames, titleNames...))

	for _, leaked := range []string{"张三", "的项目群"} {
		if strings.Contains(transcript, leaked) {
			t.Errorf("昵称/会话名不得发往云端：%q", transcript)
		}
	}
	if !strings.Contains(transcript, "[人物1]") {
		t.Errorf("多字昵称应被脱敏成占位符：%q", transcript)
	}
	if !strings.Contains(transcript, "发言人1") {
		t.Errorf("单字昵称应换成「发言人N」：%q", transcript)
	}
	if !strings.Contains(transcript, "记得吃饭") {
		t.Errorf("正文应保留：%q", transcript)
	}
}

func TestQQTranscriptHidesNicknames(t *testing.T) {
	a := newTestApp(t)
	msgs := []qqdb.Message{
		{Time: "10:00", Sender: "李四", Content: "报告发你了"},
		{Time: "10:01", Sender: "爸", Content: "收到"},
	}
	senders := make([]string, 0, len(msgs))
	for _, m := range msgs {
		senders = append(senders, m.Sender)
	}
	labels, maskNames := speakerLabels(senders)
	transcript := a.redactForCloudWith(buildQQTranscript(msgs, labels, 6000), maskNames)

	if strings.Contains(transcript, "李四") || strings.Contains(transcript, "爸") {
		t.Errorf("昵称不得发往云端：%q", transcript)
	}
	if !strings.Contains(transcript, "[人物1]") || !strings.Contains(transcript, "发言人1") {
		t.Errorf("多字昵称应脱敏、单字昵称应换成标签：%q", transcript)
	}
}

// 通知预览里的整行口令不能进系统通知（notifyWith 的 ScrubPII 拦不住整行口令）。
func TestChatAutoBodyDropsSensitivePreview(t *testing.T) {
	report := ChatAutoReport{Sessions: []ChatAutoSessionReport{{
		Platform: "wechat", Session: "张三", NewItems: 1,
		Top: []string{"password: hunter2", "明天三点开会"},
	}}}
	body := chatAutoBody(report)

	if strings.Contains(body, "hunter2") {
		t.Errorf("口令行不该进通知正文：%q", body)
	}
	if !strings.Contains(body, "明天三点开会") {
		t.Errorf("普通预览应保留：%q", body)
	}
}
