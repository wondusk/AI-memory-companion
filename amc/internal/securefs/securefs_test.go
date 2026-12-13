package securefs

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// skipUnlessICacls 没有 icacls 的环境直接跳过（门禁仍然在产品代码里生效）。
func skipUnlessICacls(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("icacls 仅 Windows")
	}
	if _, err := exec.LookPath("icacls"); err != nil {
		t.Skip("找不到 icacls")
	}
}

// aclOf 读取路径的 ACL 文本（小写），失败直接判测试失败。
func aclOf(t *testing.T, p string) string {
	t.Helper()
	out, err := exec.Command("icacls", p).CombinedOutput()
	if err != nil {
		t.Fatalf("读取 %s 的 ACL 失败：%v\n%s", p, err, out)
	}
	return strings.ToLower(string(out))
}

// TestLockDownDirKeepsChildrenUsable 是这个包最关键的一条回归：
//
// 收紧之后，**当前用户必须仍然能读写已存在的文件与子目录**。
//
// 过去的实现只做了一趟 `icacls dir /inheritance:r /grant:r 用户:(OI)(CI)F … /T`，
// 而 icacls 对「文件」授予 (OI)(CI) 时会把整条 ACE 丢掉 —— 子文件因此拿到
// **空 DACL**，连应用自己都再也打不开 memory.db（实测 Access is denied）。
// 只断言「没有 Everyone」是发现不了这个问题的：空 DACL 里当然没有 Everyone。
func TestLockDownDirKeepsChildrenUsable(t *testing.T) {
	skipUnlessICacls(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	deep := filepath.Join(sub, "deep")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := []string{
		filepath.Join(dir, "memory.db"),
		filepath.Join(sub, "k.db"),
		filepath.Join(deep, "j.db"),
	}
	for _, p := range existing {
		if err := os.WriteFile(p, []byte("plaintext"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	LockDownDir(dir)

	// 1) 既有文件/子目录仍然可写（空 DACL 时这里必然失败）。
	for _, p := range existing {
		if err := os.WriteFile(p, []byte("after-lockdown"), 0o600); err != nil {
			t.Errorf("收紧后无法写入 %s：%v", p, err)
		}
	}
	// 2) 每一层都能新建文件，并且新建后还能重新打开写入。
	//    子目录若没有可继承 ACE，新建的文件同样会拿到空 DACL。
	for _, p := range []string{
		filepath.Join(dir, "n1.db"),
		filepath.Join(sub, "n2.db"),
		filepath.Join(deep, "n3.db"),
	} {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Errorf("收紧后无法新建 %s：%v", p, err)
			continue
		}
		f.Close()
		if err := os.WriteFile(p, []byte("again"), 0o600); err != nil {
			t.Errorf("新建后无法重开写入 %s：%v", p, err)
		}
	}
}

// TestLockDownDirDropsWidePrincipals 收紧后不得残留 Everyone / Users 这类宽泛主体。
// 这条是「加固确实生效」的正面证据（与上一条互为补充）。
func TestLockDownDirDropsWidePrincipals(t *testing.T) {
	skipUnlessICacls(t)
	dir := t.TempDir()
	child := filepath.Join(dir, "memory.db")
	if err := os.WriteFile(child, []byte("plaintext"), 0o600); err != nil {
		t.Fatal(err)
	}
	LockDownDir(dir)

	for _, p := range []string{dir, child} {
		text := aclOf(t, p)
		t.Logf("%s 的 ACL：\n%s", filepath.Base(p), text)
		for _, wide := range []string{"everyone", "builtin\\users", "authenticated users", "users:("} {
			if strings.Contains(text, wide) {
				t.Errorf("%s 仍保留宽泛主体 %q：\n%s", p, wide, text)
			}
		}
	}
}

// TestLockDownDirKeepsSystemAndAdministrators 收紧后 SYSTEM 与 Administrators
// 必须仍在，否则以 SYSTEM 运行的备份/Defender/计划任务会读不到自己的文件。
func TestLockDownDirKeepsSystemAndAdministrators(t *testing.T) {
	skipUnlessICacls(t)
	dir := t.TempDir()
	LockDownDir(dir)
	text := aclOf(t, dir)
	if !strings.Contains(text, "s-1-5-18") && !strings.Contains(text, "system") {
		t.Errorf("收紧后 SYSTEM 不在 ACL 里：\n%s", text)
	}
	if !strings.Contains(text, "s-1-5-32-544") && !strings.Contains(text, "administrators") {
		t.Errorf("收紧后 Administrators 不在 ACL 里：\n%s", text)
	}
}

// TestLockDownDirChildrenInheritFromSubdirs 子目录必须带可继承授权，
// 否则往里新建的文件会拿到空 DACL（应用自己随后就打不开）。
func TestLockDownDirChildrenInheritFromSubdirs(t *testing.T) {
	skipUnlessICacls(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	LockDownDir(dir)

	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, p := range dirs {
		text := aclOf(t, p)
		if !strings.Contains(text, "(oi)(ci)") {
			t.Errorf("目录 %s 没有可继承授权（(OI)(CI)），今后在其中新建的文件会拿到空 DACL：\n%s", p, text)
		}
	}
}

// TestLockDownDirEmptyAndNonWindows 空路径与非 Windows 平台必须安全地什么都不做。
func TestLockDownDirEmptyAndNonWindows(t *testing.T) {
	LockDownDir("")
	LockDownDir("   ")
	LockDownDir(`Z:\definitely\not\here`) // 不存在的路径：icacls 报错只记日志，不能 panic
}

func TestIsUnder(t *testing.T) {
	cases := []struct {
		root, path string
		want       bool
	}{
		{`C:\app`, `C:\app`, true},
		{`C:\app`, `C:\app\data`, true},
		{`C:\app`, `C:\app\data\memory.db`, true},
		{`C:\app`, `C:\apple`, false},
		{`C:\app`, `C:\`, false},
		{`C:\app`, `D:\other\data`, false},
		{`C:\app\`, `C:\app\data`, true},
		{`C:\APP`, `c:\app\data`, true}, // Windows 路径不区分大小写
		{"", `C:\app`, false},
		{`C:\app`, "", false},
	}
	for _, c := range cases {
		if got := IsUnder(c.root, c.path); got != c.want {
			t.Errorf("IsUnder(%q, %q) = %v, want %v", c.root, c.path, got, c.want)
		}
	}
}
