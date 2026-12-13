package cli

import (
	"strings"
	"testing"
)

// 这两条守卫原先只存在于 package main（GUI 绑定），CLI 入口完全没有检查：
// `amc import ~/.ssh/id_rsa` 会照常读文件、抽内容、发往云端。
// 这里锁住「CLI 入口必须在 connect() / ParseFile() 之前就拒绝敏感路径」，
// 免得以后有人把守卫挪走或删掉。
//
// 只断言敏感路径被拒：放行侧若走 connect() 会碰到用户真实数据目录，
// 不适合放进单元测试（放行侧由 pathguard 包的用例覆盖）。
func TestImportRejectsSensitivePath(t *testing.T) {
	cases := []struct {
		name string
		run  func([]string) error
		args []string
	}{
		{"import", cmdImport, []string{`C:\Users\me\.ssh\id_rsa`}},
		{"import-legacy", cmdImport, []string{`--legacy`, `C:\Users\me\.aws\credentials`}},
		{"import-chat", cmdImportChat, []string{`C:\Users\me\.gnupg\secring.gpg`}},
		{"import-system-dir", cmdImport, []string{`C:\Windows\System32\drivers\etc\hosts`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.run(c.args)
			if err == nil {
				t.Fatalf("%v 应当被拒绝，却返回 nil", c.args)
			}
			if !strings.Contains(err.Error(), "拒绝导入") {
				t.Fatalf("%v 应当被路径守卫拒绝，实际错误：%v", c.args, err)
			}
		})
	}
}
