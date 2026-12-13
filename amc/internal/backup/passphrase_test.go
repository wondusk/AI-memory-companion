package backup_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amc/internal/backup"
)

// TestValidatePassphrase 口令长度口径：空/太短/太长都拒绝，够长且首尾空白被忽略。
func TestValidatePassphrase(t *testing.T) {
	bad := []string{"", "   ", "1234567", strings.Repeat("x", 257)}
	for _, p := range bad {
		if err := backup.ValidatePassphrase(p); err == nil {
			t.Fatalf("口令 %q 不应通过校验", p)
		}
	}
	for _, p := range []string{"12345678", "  正确口令-足够长  "} {
		if err := backup.ValidatePassphrase(p); err != nil {
			t.Fatalf("口令 %q 应通过校验，却得到：%v", p, err)
		}
	}
}

// TestPassphraseRoundTrip 保存后能原样读回，删除后回到未配置状态。
func TestPassphraseRoundTrip(t *testing.T) {
	root := t.TempDir()
	if _, ok, err := backup.LoadPassphrase(root); ok || err != nil {
		t.Fatalf("未配置时应返回 (false, nil)，得到 ok=%v err=%v", ok, err)
	}
	const want = "备份口令-测试-1234"
	if err := backup.SetPassphrase(root, want); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	got, ok, err := backup.LoadPassphrase(root)
	if err != nil || !ok || got != want {
		t.Fatalf("回读不一致：got=%q ok=%v err=%v", got, ok, err)
	}
	if err := backup.ClearPassphrase(root); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	if _, ok, err := backup.LoadPassphrase(root); ok || err != nil {
		t.Fatalf("删除后应回到未配置，得到 ok=%v err=%v", ok, err)
	}
}

// TestSetPassphraseRejectsWeak 口令不合规时不得留下任何文件。
func TestSetPassphraseRejectsWeak(t *testing.T) {
	root := t.TempDir()
	if err := backup.SetPassphrase(root, "short"); err == nil {
		t.Fatal("弱口令必须被拒绝")
	}
	if _, err := os.Stat(backup.PassphrasePath(root)); !os.IsNotExist(err) {
		t.Fatalf("被拒绝的口令不应落盘：%v", err)
	}
}

// TestPassphraseFileIsSealed 口令文件里不能出现明文（DPAPI 保护）。
func TestPassphraseFileIsSealed(t *testing.T) {
	root := t.TempDir()
	const pass = "明文不应出现在文件里-1234"
	if err := backup.SetPassphrase(root, pass); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	data, err := os.ReadFile(backup.PassphrasePath(root))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), pass) {
		t.Fatal("口令文件里出现了明文口令")
	}
}

// TestAutoBackupEncryptedWhenConfigured 配置口令后自动备份必须输出加密包，且能解回。
func TestAutoBackupEncryptedWhenConfigured(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	const pass = "自动备份口令-1234"
	if err := backup.SetPassphrase(root, pass); err != nil {
		t.Fatalf("保存口令失败：%v", err)
	}
	res, err := backup.AutoBackup(db, root, dbPath)
	if err != nil {
		t.Fatalf("自动备份失败：%v", err)
	}
	if !res.Encrypted || !strings.HasSuffix(res.Path, backup.EncryptedExt) {
		t.Fatalf("配置口令后应生成加密备份：%+v", res)
	}
	// 中间明文 zip 必须已经删掉。
	if _, err := os.Stat(strings.TrimSuffix(res.Path, backup.EncryptedExt) + ".zip"); !os.IsNotExist(err) {
		t.Fatal("加密完成后中间明文 zip 仍然存在")
	}
	dest := filepath.Join(t.TempDir(), "restored.db")
	if err := backup.ExtractBackup(res.Path, dest, pass); err != nil {
		t.Fatalf("用同一口令恢复失败：%v", err)
	}
	if err := backup.ExtractBackup(res.Path, dest, "错误口令-1234"); err == nil {
		t.Fatal("错误口令不应能解开")
	}
}

// TestAutoBackupPlaintextWhenUnconfigured 未配置口令时保持明文 zip（历史行为不变）。
func TestAutoBackupPlaintextWhenUnconfigured(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	res, err := backup.AutoBackup(db, root, dbPath)
	if err != nil {
		t.Fatalf("自动备份失败：%v", err)
	}
	if res.Encrypted || !strings.HasSuffix(res.Path, ".zip") {
		t.Fatalf("未配置口令时应生成明文 zip：%+v", res)
	}
}

// TestAutoBackupStopsWhenPassphraseUndecryptable 口令文件存在却解不开时，
// 必须报错且**不产生任何备份**——静默降级成明文等于把用户以为已加密的记忆库摊在磁盘上。
func TestAutoBackupStopsWhenPassphraseUndecryptable(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 伪造一个不是 DPAPI 密文的文件：secret.Load 会解不开并返回错误。
	if err := os.WriteFile(backup.PassphrasePath(root), []byte("not-a-dpapi-blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.AutoBackup(db, root, dbPath); err == nil {
		t.Fatal("口令解不开时必须中止自动备份")
	}
	entries, _ := os.ReadDir(filepath.Join(root, "data", "backups"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "amc-auto-backup-") {
			t.Fatalf("口令解不开时不应留下任何自动备份：%s", e.Name())
		}
	}
}

// TestBackupZipNeverCarriesSecrets 备份包里绝不能出现口令文件或 API Key 密文。
func TestBackupZipNeverCarriesSecrets(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := backup.SetPassphrase(root, "备份口令-测试-1234"); err != nil {
		t.Fatalf("保存口令失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "secret.bin"), []byte("fake-dpapi"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := backup.CreateAuto(db, root, dbPath)
	if err != nil {
		t.Fatalf("备份失败：%v", err)
	}
	zr, err := zip.OpenReader(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		if strings.Contains(lower, "backup_key") || strings.Contains(lower, "secret.bin") {
			t.Fatalf("备份包不应包含 %s", f.Name)
		}
	}
}
