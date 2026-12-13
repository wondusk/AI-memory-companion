package auditproof_test

// 回归门禁：index.html 的 CSP 不许给 script-src 放 'unsafe-inline'。
//
// 为什么这条值得钉住：app 里有唯一一处 v-html（MarkdownView，渲染模型输出），
// DOMPurify 是唯一一道过滤。一旦它被绕过，注入的内联脚本就能直接执行；
// 而 'unsafe-inline' 恰好把这条路留着。去掉之后即使过滤被绕过，脚本也跑不起来。
//
// 去掉它不会误伤正常功能，已核实三件事：
//   - 构建产物里没有内联 <script>（Vite 只产出 <script type="module" src=...>）；
//   - Wails 注入的运行时脚本是 <script src="/wails/runtime.js"> 与
//     <script src="/wails/ipc.js">（见 wails v2 pkg/assetserver/common.go 的
//     createScriptNode），同源，命中 'self'；
//   - 打包结果里没有 new Function / eval（不需要 'unsafe-eval'）。
// style-src 仍然保留 'unsafe-inline'：KaTeX 渲染出的公式带 style 属性。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCSPForbidsInlineScript(t *testing.T) {
	path := filepath.Join("..", "..", "frontend", "index.html")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)

	csp := regexp.MustCompile(`Content-Security-Policy"\s*\n?\s*content="([^"]+)"`).FindStringSubmatch(html)
	if csp == nil {
		t.Fatalf("index.html 里找不到 Content-Security-Policy")
	}
	directives := map[string]string{}
	for _, part := range strings.Split(csp[1], ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, " ", 2)
		directives[strings.ToLower(kv[0])] = strings.TrimSpace(strings.Join(kv[1:], " "))
	}

	scriptSrc, ok := directives["script-src"]
	if !ok {
		t.Fatalf("CSP 缺少 script-src：%s", csp[1])
	}
	if strings.Contains(scriptSrc, "'unsafe-inline'") {
		t.Errorf("script-src 仍带 'unsafe-inline'：%s\n"+
			"内联脚本能被注入的 HTML 直接执行（MarkdownView 是 v-html 渲染模型输出）", scriptSrc)
	}
	if strings.Contains(scriptSrc, "'unsafe-eval'") {
		t.Errorf("script-src 带了 'unsafe-eval'：%s", scriptSrc)
	}

	// 去掉 'unsafe-inline' 之后，页面自身不能有内联脚本，否则首屏直接白屏。
	// 匹配 <script ...> 后面紧跟非空白内容，且标签里没有 src=。
	for _, m := range regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`).FindAllStringSubmatch(html, -1) {
		attrs, body := m[1], strings.TrimSpace(m[2])
		if strings.Contains(attrs, "src=") || body == "" {
			continue
		}
		t.Errorf("index.html 存在内联脚本，去掉 'unsafe-inline' 后会被 CSP 拦下：%s", body[:min(len(body), 60)])
	}

	// 内联事件处理器（onclick=...）同样属于被 script-src 'unsafe-inline' 放行的注入面。
	if m := regexp.MustCompile(`(?i)\son(click|load|error|submit|change|input|keydown|keyup|focus|blur|mouseover)\s*=`).FindString(html); m != "" {
		t.Errorf("index.html 存在内联事件处理器：%s", strings.TrimSpace(m))
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
