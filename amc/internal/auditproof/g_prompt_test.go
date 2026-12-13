package auditproof_test

// 回归门禁：云端 prompt 的占位符口径不许再各写各的。
//
// 背景：Mask 会把「文本自带的、没有真实值支撑的」占位符形状改写成 [L人物1]，
// 用来和本次真正分配的 [人物1] 区分开；而 12 个包里的 15 处 prompt 过去只写
// 「保留 [人物1]、[手机1] 等占位符」。模型看到 [L人物1] 很可能「顺手纠正」回
// [人物1]，同一段文本里两个实体共用一个占位符，回灌到库里就是永久性的身份混淆。
// 口径现在只写在 privacy.PlaceholderRule 一处，这里防止有人新增 prompt 时又忘了拼上。
//
// 触发条件故意偏宽（只要文件里提到占位符就要求拼规则），宁可多提醒一次；
// 误报时的正确做法是把 prompt 里的占位符说明换成 privacy.PlaceholderRule，
// 而不是放宽这个门禁。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"amc/internal/privacy"
)

var placeholderTriggers = []*regexp.Regexp{
	regexp.MustCompile(`脱敏占位符|保留占位符|占位符原样`),
	regexp.MustCompile(`\[(人物|手机|邮箱|身份证|未知)\d+\]`),
}

func TestCloudPromptsCarryPlaceholderRule(t *testing.T) {
	root := ".." // internal/
	var offenders []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			// privacy 是这条规则的定义处本身，不参与检查。
			if filepath.Base(p) == "privacy" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := string(src)
		matched := false
		for _, re := range placeholderTriggers {
			if re.MatchString(text) {
				matched = true
				break
			}
		}
		if !matched {
			return nil
		}
		if !strings.Contains(text, "privacy.PlaceholderRule") {
			offenders = append(offenders, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 internal/ 失败: %v", err)
	}
	for _, p := range offenders {
		t.Errorf("%s 提到占位符却没拼 privacy.PlaceholderRule："+
			"模型可能被要求「纠正」[L人物1] 之类的字面量，造成占位符别名冲突", p)
	}
}

// 规则本身必须同时讲清两种形态，否则拼上去也等于没拼。
func TestPlaceholderRuleCoversBothForms(t *testing.T) {
	rule := privacy.PlaceholderRule
	for _, want := range []string{"[人物1]", "[L人物1]", "原样保留"} {
		if !strings.Contains(rule, want) {
			t.Errorf("privacy.PlaceholderRule 缺少 %q：\n%s", want, rule)
		}
	}
}
