package pathguard

import (
	"path/filepath"
	"testing"
)

// 两条守卫的差别只有一处：IsSensitiveImportPath 额外拦系统目录（AppData / Windows /
// Program Files），因为文档导入会把内容读进记忆库并发往云端；而 OCR 引擎目录、
// 模型文件、聊天记录导出本来就常驻这些目录，用更严的那条会直接误伤正常功能。
func TestSensitiveImportPathRejects(t *testing.T) {
	bad := []string{
		`C:\Users\me\.ssh\id_rsa`,
		`C:\Users\me\.aws\credentials`,
		`C:\Users\me\.gnupg\secring.gpg`,
		`C:\Users\me\project\.git\config`,
		`C:\Users\me\AppData\Roaming\app\config.json`,
		`C:\Windows\System32\drivers\etc\hosts`,
		`C:\Program Files\App\secret.txt`,
		`D:\notes\.env`,
		`D:\notes\id_ed25519`,
		`D:\notes\.credentials`,
		`D:\notes\env.bak.bin`,
	}
	for _, p := range bad {
		if !IsSensitiveImportPath(p) {
			t.Errorf("IsSensitiveImportPath(%q) = false，应当拦截", p)
		}
	}
}

func TestSecretPathRejects(t *testing.T) {
	bad := []string{
		`C:\Users\me\.ssh\id_rsa`,
		`C:\Users\me\.aws\credentials`,
		`C:\Users\me\.gnupg\secring.gpg`,
		`C:\Users\me\project\.git\config`,
		`D:\notes\.env`,
		`D:\notes\id_rsa`,
		`D:\notes\secret.bin`,
	}
	for _, p := range bad {
		if !IsSecretPath(p) {
			t.Errorf("IsSecretPath(%q) = false，应当拦截", p)
		}
	}
}

// 正常路径必须放行，否则这个守卫会把功能本身干掉。
// AppData / Program Files 下的普通文件只被 IsSensitiveImportPath 拦，IsSecretPath 必须放行。
func TestNormalPathsAllowed(t *testing.T) {
	ok := []string{
		`D:\资料\线性代数笔记.pdf`,
		`D:\notes\README.md`,
		`C:\Users\me\Documents\聊天记录.txt`,
		`D:\backup\data.db`,
		`D:\models\vosk-model-small-cn`,
	}
	for _, p := range ok {
		if IsSensitiveImportPath(p) {
			t.Errorf("IsSensitiveImportPath(%q) = true，误伤正常路径", p)
		}
		if IsSecretPath(p) {
			t.Errorf("IsSecretPath(%q) = true，误伤正常路径", p)
		}
	}
}

func TestSecretPathAllowsSystemDirs(t *testing.T) {
	ok := []string{
		`C:\Users\me\AppData\Roaming\WeChat\export.txt`,
		`C:\Program Files\WeChat\model`,
		`C:\Windows\Temp\chat.html`,
	}
	for _, p := range ok {
		if IsSecretPath(p) {
			t.Errorf("IsSecretPath(%q) = true；系统目录不该被这条守卫拦（会误伤 OCR/模型/聊天导出）", p)
		}
	}
}

// 大小写不敏感：Windows 路径不区分大小写，.ENV 和 .Env 指的是同一个文件。
func TestCaseInsensitive(t *testing.T) {
	for _, p := range []string{`D:\notes\.ENV`, `D:\notes\ID_RSA`, `C:\users\me\.SSH\config`} {
		if !IsSensitiveImportPath(p) || !IsSecretPath(p) {
			t.Errorf("%q 应当被两条守卫都拦截（Windows 路径不区分大小写）", p)
		}
	}
}

// 相对路径要先转成绝对路径再判断，否则用户 cd 到敏感目录里用相对路径就能绕过。
func TestRelativePathResolved(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// t.TempDir 一定不含敏感片段，所以这里只能验证「不因相对路径而误报」；
	// 真正的绕过场景见下面的绝对路径断言。
	if IsSecretPath("notes.md") {
		t.Errorf("相对路径 notes.md 不该被拦")
	}
	if !IsSecretPath(filepath.Join(dir, ".env")) {
		t.Errorf("绝对路径 .env 应当被拦")
	}
}
