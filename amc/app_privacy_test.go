package main

import (
	"strings"
	"testing"

	"amc/internal/phmap"
)

// redactForCloud 过去用 privacy.Mask(text, knownPersons, nil)：
// existing 传 nil 意味着「库里已有的占位符」不被承认，于是记忆正文、上一轮回答里
// 自带的 [人物1] 会被改写成 [L人物1]，而这次新出现的真人又可能恰好分到 [人物1]——
// 同一段 prompt 里两个实体共用一个编号。这里锁住「必须带库里的占位符表」。
//
// 注意 Mask 没有中文 NER：只有占位符表里登记过的姓名才会被替换，未知姓名原样保留
// （这是 privacy.Mask 里写明的已知局限，不是这里要修的东西）。所以用例里的人物
// 都先写进 placeholder_map。
func TestRedactForCloudKeepsExistingPlaceholders(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')",
	); err != nil {
		t.Fatalf("写入占位符表失败: %v", err)
	}

	got := a.redactForCloud("上次 [人物1] 说要带报告；联系人张三 13812345678")

	if !strings.Contains(got, "[人物1]") {
		t.Errorf("库里已有的 [人物1] 必须原样保留，实际 %q", got)
	}
	if strings.Contains(got, "[L人物1]") {
		t.Errorf("已有占位符不该被当成字面量改写成 [L人物1]：%q", got)
	}
	if strings.Contains(got, "张三") || strings.Contains(got, "13812345678") {
		t.Errorf("真实姓名/手机号不得离开本机：%q", got)
	}

	// 新映射要落库，否则同一个号码在不同入口拿到不同编号，模型无法与库里的记忆对上。
	// 同时它必须以 DPAPI 密文落库：placeholder_map 是全库唯一故意保存真实姓名/手机号的
	// 地方，库文件被拷走或被备份带出去时不能直接读出明文。
	var stored string
	if err := a.db.QueryRow(
		"SELECT real_value FROM placeholder_map WHERE placeholder='[手机1]'").Scan(&stored); err != nil {
		t.Fatalf("新占位符应写入 placeholder_map: %v", err)
	}
	if strings.Contains(stored, "13812345678") {
		t.Errorf("真实手机号不得以明文落库：%q", stored)
	}
	if !phmap.Sealed(stored) {
		t.Errorf("real_value 应为 phmap 密文格式，实际 %q", stored)
	}
	mapping, _, err := phmap.Load(a.db)
	if err != nil {
		t.Fatalf("解密占位符表失败: %v", err)
	}
	if mapping["[手机1]"] != "13812345678" {
		t.Errorf("[手机1] 解密后应映射到该手机号，实际 %q", mapping["[手机1]"])
	}
}

// 两道防线之一：整行丢弃密码/密钥/卡号。Mask 只能替换不能丢行，
// 否则 “password: hunter2” 会带着口令原样上云。
func TestRedactForCloudDropsSensitiveLines(t *testing.T) {
	a := newTestApp(t)
	got := a.redactForCloud("今天开会讨论了预算\npassword: hunter2\n明天继续")

	if strings.Contains(got, "hunter2") {
		t.Errorf("口令行必须整行丢弃，实际 %q", got)
	}
	if !strings.Contains(got, "今天开会讨论了预算") || !strings.Contains(got, "明天继续") {
		t.Errorf("普通行必须保留，实际 %q", got)
	}
}

// 落库带来的稳定性：同一个号码第二次出现时必须复用同一个编号。
func TestRedactForCloudIsStableAcrossCalls(t *testing.T) {
	a := newTestApp(t)
	first := a.redactForCloud("电话 13812345678")
	second := a.redactForCloud("再打 13812345678")

	if !strings.Contains(first, "[手机1]") {
		t.Fatalf("首次脱敏应分配 [手机1]，实际 %q", first)
	}
	if !strings.Contains(second, "[手机1]") {
		t.Errorf("第二次脱敏应复用 [手机1]，实际 %q", second)
	}
	if strings.Contains(second, "[手机2]") {
		t.Errorf("同一个号码不该拿到第二个编号：%q", second)
	}
}

// 没有真实值支撑的占位符字面量仍然要被隔离成 [L人物1]——这是 escapeLiteralPlaceholders
// 的本职，不能因为现在传了 existing 就失效。
func TestRedactForCloudEscapesUnbackedPlaceholders(t *testing.T) {
	a := newTestApp(t)
	got := a.redactForCloud("把 [人物1] 的电话补上")

	if !strings.Contains(got, "[L人物1]") {
		t.Errorf("库里没有 [人物1] 时，文本自带的占位符应被隔离成 [L人物1]，实际 %q", got)
	}
}
