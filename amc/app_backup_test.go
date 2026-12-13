package main

import (
	"os"
	"strings"
	"testing"
)

// TestAutoBackupUsesStoredPassphrase 门禁：自动备份必须走 backup.AutoBackup
// （按是否配置备份口令选择加密/明文），不能直接调 backup.CreateAuto——
// 后者会绕过用户配置的口令，让「自动备份也加密」形同虚设。
func TestAutoBackupUsesStoredPassphrase(t *testing.T) {
	data, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	if !strings.Contains(src, "backup.AutoBackup(") {
		t.Fatal("app.go 未调用 backup.AutoBackup(：自动备份会绕过备份口令配置")
	}
	if strings.Contains(src, "backup.CreateAuto(") {
		t.Fatal("app.go 直接调用了 backup.CreateAuto：自动备份会绕过备份口令配置")
	}
	for _, m := range []string{
		"func (a *App) SetBackupPassphrase(",
		"func (a *App) BackupPassphraseStatus(",
		"func (a *App) ClearBackupPassphrase(",
	} {
		if !strings.Contains(src, m) {
			t.Fatalf("缺少 IPC 方法 %s：界面无法配置自动备份口令", m)
		}
	}
}
