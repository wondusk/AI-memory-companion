package auditproof_test

// 回归门禁：后台 goroutine 必须经 safego 启动；带网络请求的 http.Client 必须
// 显式给出 CheckRedirect。
//
// 这两类问题都不会让编译或现有测试失败——它们只在「某个后台任务崩了」或
// 「某个服务回了个 302」时才暴露，而那正是用户最需要应用活着的时候。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// goStmt 匹配以 go 开头的语句：go func(...) 或 go pkg.Fn(...)。
// 注释行以 // 开头，不会被 ^\s*go 命中。
var goStmt = regexp.MustCompile(`(?m)^\s*go\s+(func\b|[A-Za-z_][\w.]*\()`)

// TestNoBareGoroutines 任何非测试文件里都不允许出现裸 go 语句。
func TestNoBareGoroutines(t *testing.T) {
	// 测试的工作目录是包目录 internal/auditproof，../.. 才是模块根 amc/。
	// 必须先转成绝对路径：filepath.Walk 对根目录返回的 info.Name() 是
	// 「..」，会被下面的「跳过点号开头目录」误判成隐藏目录而整棵跳过——
	// 门禁看起来在跑，其实一个文件都没扫。
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "safego" || info.Name() == "node_modules" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range goStmt.FindAllStringIndex(string(data), -1) {
			line := 1 + strings.Count(string(data[:m[0]]), "\n")
			bad = append(bad, path+":"+itoa(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Errorf("发现 %d 处裸 goroutine（应改用 safego.Go / safego.Run）：\n%s",
			len(bad), strings.Join(bad, "\n"))
	}
}

// clientLit 匹配 http.Client 复合字面量的开头。
var clientLit = regexp.MustCompile(`http\.Client\{`)

// TestHTTPClientsHaveRedirectPolicy 每个非测试文件里的 http.Client 字面量都
// 必须带 CheckRedirect。
//
// 没有 CheckRedirect 的客户端默认跟随最多 10 跳，并把请求头与请求体一并发往
// 新地址——「先校验 URL」拦不住这种情况。
//
// 与另外两个门禁一致地跳过 _test.go：测试代码经常故意用默认客户端演示重定向
// 行为（netguard_test.go 就是这么测 NoRedirect 的），门禁管的是产品代码。
func TestHTTPClientsHaveRedirectPolicy(t *testing.T) {
	// 测试的工作目录是包目录 internal/auditproof，../.. 才是模块根 amc/。
	// 必须先转成绝对路径：filepath.Walk 对根目录返回的 info.Name() 是
	// 「..」，会被下面的「跳过点号开头目录」误判成隐藏目录而整棵跳过——
	// 门禁看起来在跑，其实一个文件都没扫。
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "node_modules" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		for _, m := range clientLit.FindAllStringIndex(src, -1) {
			end := matchBrace(src, m[1]-1)
			if end < 0 {
				continue
			}
			body := src[m[1]-1 : end+1]
			if strings.Contains(body, "CheckRedirect") {
				continue
			}
			line := 1 + strings.Count(src[:m[0]], "\n")
			bad = append(bad, path+":"+itoa(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Errorf("发现 %d 个没有 CheckRedirect 的 http.Client：\n%s",
			len(bad), strings.Join(bad, "\n"))
	}
}

// TestNoDefaultHTTPHelpers 禁止 http.Get/Post/Head 等使用默认客户端的写法：
// 它们用的是 http.DefaultClient，同样没有重定向策略。
func TestNoDefaultHTTPHelpers(t *testing.T) {
	// 测试的工作目录是包目录 internal/auditproof，../.. 才是模块根 amc/。
	// 必须先转成绝对路径：filepath.Walk 对根目录返回的 info.Name() 是
	// 「..」，会被下面的「跳过点号开头目录」误判成隐藏目录而整棵跳过——
	// 门禁看起来在跑，其实一个文件都没扫。
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`http\.(Get|Post|PostForm|Head|DefaultClient)\(`)
	var bad []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "node_modules" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		for _, m := range re.FindAllStringIndex(src, -1) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			bad = append(bad, path+":"+itoa(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Errorf("发现 %d 处使用默认 HTTP 客户端的调用：\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// matchBrace 返回与 src[start]=='{' 配对的 '}' 下标；找不到返回 -1。
func matchBrace(src string, start int) int {
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

// execCmd 匹配 exec.Command( 调用点。
var execCmd = regexp.MustCompile(`exec\.Command\(`)

// TestChildProcessesUseSanitizedEnv 任何非测试文件里的 exec.Command 都必须在
// 紧随其后（同一语句块内）设置 `Env = procenv.From(...)`。
//
// 背景：procenv 用白名单裁剪子进程环境，避免 API Key 被 OCR 引擎、llama-server、
// PowerShell 之类的第三方进程读到（N-24）。这条规则过去只靠 SECURITY-NOTES.md 里
// 的一句「全部 exec.Command 都设了 cmd.Env」——而实际漏了 taskkill 与 icacls 两个
// 调用点。文档承诺与代码不一致时，审计者只能逐个文件去数。
func TestChildProcessesUseSanitizedEnv(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "node_modules" || strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		for _, m := range execCmd.FindAllStringIndex(src, -1) {
			// 取调用点之后的一小段：Env 赋值就在下一两行。
			end := m[1] + 300
			if end > len(src) {
				end = len(src)
			}
			if strings.Contains(src[m[1]:end], "procenv.From(") {
				continue
			}
			line := 1 + strings.Count(src[:m[0]], "\n")
			bad = append(bad, path+":"+itoa(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Errorf("发现 %d 处未净化环境的 exec.Command（应设 Env = procenv.From(os.Environ())）：\n%s",
			len(bad), strings.Join(bad, "\n"))
	}
}
