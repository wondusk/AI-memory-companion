package pathguard

import (
	"path/filepath"
	"testing"
)

// 两条守卫的差别只有一处：IsSensitiveImportPath 额外拦系统目录（Windows /
// Program Files）与密钥目录（.ssh/.aws/.gnupg/.git），因为文档导入会把内容读进
// 记忆库并发往云端。AppData 是每用户可写的普通数据区（用户文档与 Temp 都在里面），
// 不再一刀切拦截，否则 CI 的 Temp 工作目录和大量用户的正常导入会被误伤。
func TestSensitiveImportPathRejects(t *testing.T) {
	bad := []string{
		`C:\Users\me\.ssh\id_rsa`,
		`C:\Users\me\.aws\credentials`,
		`C:\Users\me\.gnupg\secring.gpg`,
		`C:\Users\me\project\.git\config`,
		`C:\Windows\System32\drivers\etc\hosts`,
		`C:\Program Files\App\secret.txt`,
		`D:\notes\.env`,
		`D:\notes\id_ed25519`,
		`D:\notes\.credentials`,
		`D:\notes\env.bak.bin`,
		`C:\Users\me\AppData\Roaming\app\.env`,
	}
	for _, p := range bad {
		if !IsSensitiveImportPath(p) {
			t.Errorf("IsSensitiveImportPath(%q) = false，应当拦截", p)
		}
	}
}

// AppData（含 Temp）下的普通文档应放行——这是真实用户与 CI 的常见路径。
func TestSensitiveImportPathAllowsAppDataDocs(t *testing.T) {
	ok := []string{
		`C:\Users\me\AppData\Roaming\app\config.json`,
		`C:\Users\RUNNER~1\AppData\Local\Temp\amc-verify-abc\notes.txt`,
		`C:\Users\me\AppData\Local\Temp\notes.md`,
	}
	for _, p := range ok {
		if IsSensitiveImportPath(p) {
			t.Errorf("IsSensitiveImportPath(%q) = true，误伤 AppData 下普通文档（会破坏正常导入与 CI）", p)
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
