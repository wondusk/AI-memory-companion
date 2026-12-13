// Package netguard 提供 http.Client 的重定向策略。
//
// 背景：Go 的 http.Client 默认会**自动跟随**最多 10 跳重定向，并且把请求头
// （含 Authorization）与请求体一并发往新地址。任何「先校验最终 URL」的代码都
// 拦不住这种情况——校验发生在发起之前，重定向发生在发起之后。所以凡是会跟随
// 跳转的客户端，都必须显式给出 CheckRedirect，否则默认策略就是「听对方的」。
//
// 两种策略对应两类请求：
//   - NoSchemeDowngrade：下载文件（模型、OCR 引擎包）。允许换主机（GitHub
//     Release 本来就会跳到对象存储），但禁止 https → http 降级——明文链路上
//     内容可以被替换，即使最后有 SHA256 兜底，攻击者也已经拿到「让用户下载
//     任意内容」的能力。
//   - NoRedirect：把用户内容发给某个服务的请求（本地 OCR、嵌入服务）。
//     这类请求体是屏幕截图、记忆正文，而本地服务没有任何理由重定向；
//     一旦跳转就意味着「我们信任的那个服务」想把内容送到别处，直接失败。
package netguard

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ErrRedirectNotAllowed 是 NoRedirect 策略的固定错误，便于调用方识别。
var ErrRedirectNotAllowed = errors.New("该服务不允许重定向")

// NoSchemeDowngrade 返回「限制跳数 + 禁止协议降级」的 CheckRedirect。
func NoSchemeDowngrade(maxHops int) func(*http.Request, []*http.Request) error {
	if maxHops <= 0 {
		maxHops = 5
	}
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxHops {
			return fmt.Errorf("重定向过多（超过 %d 跳）", maxHops)
		}
		if len(via) == 0 {
			return nil
		}
		if isDowngrade(via[0].URL.Scheme, req.URL.Scheme) {
			return fmt.Errorf("拒绝协议降级重定向：%s → %s", via[0].URL.Scheme, req.URL.Scheme)
		}
		return nil
	}
}

// NoRedirect 返回「一律不跟随重定向」的 CheckRedirect。
func NoRedirect() func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		return fmt.Errorf("%w：%s → %s", ErrRedirectNotAllowed, via[0].URL.Host, req.URL.Host)
	}
}

// isDowngrade 判断协议是否从 https 降到了非 https。
// http → https 的升级是允许的（很多站点会这么跳）。
func isDowngrade(from, to string) bool {
	return strings.EqualFold(from, "https") && !strings.EqualFold(to, "https")
}
