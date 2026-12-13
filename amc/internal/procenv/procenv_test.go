package procenv

import (
	"strings"
	"testing"
)

func has(env []string, name string) bool {
	for _, kv := range env {
		if strings.HasPrefix(kv, name+"=") {
			return true
		}
	}
	return false
}

// TestFromDropsSecrets 锁住白名单：密钥类变量一个都不能透传给子进程。
//
// 回归背景：旧实现是只列 5 个名字的黑名单，AMC_DB_KEY（SQLCipher 库密钥）、
// AWS_*、GITHUB_TOKEN 以及任意自定义 *_TOKEN / *_KEY 都会原样透传。
func TestFromDropsSecrets(t *testing.T) {
	in := []string{
		"ANTHROPIC_AUTH_TOKEN=sk-ant-xxx",
		"ANTHROPIC_API_KEY=sk-ant-xxx",
		"DEEPSEEK_API_KEY=sk-xxx",
		"OPENAI_API_KEY=sk-xxx",
		"AMC_BACKUP_PASSPHRASE=hunter2",
		"AMC_DB_KEY=dbkey",
		"AWS_SECRET_ACCESS_KEY=aws",
		"AWS_ACCESS_KEY_ID=aws",
		"GITHUB_TOKEN=ghp_xxx",
		"MY_CUSTOM_TOKEN=tok",
		"MY_CUSTOM_KEY=k",
		"DB_PASSWORD=pw",
		// 以下是子进程正常运转需要的，必须保留
		"PATH=C:\\Windows",
		"SystemRoot=C:\\Windows",
		"TEMP=C:\\Temp",
		"LOCALAPPDATA=C:\\Users\\x\\AppData\\Local",
		"NUMBER_OF_PROCESSORS=16",
		"LOCAL_OCR_PADDLE_DIR=C:\\engines\\paddle",
	}
	out := From(in)

	// 不变量：透传出来的每一项都必须在白名单里。
	for _, kv := range out {
		name := kv[:strings.IndexByte(kv, '=')]
		if !isAllowed(name) {
			t.Errorf("变量 %q 不在白名单却被透传", name)
		}
	}
	for _, must := range []string{
		"PATH", "SystemRoot", "TEMP", "LOCALAPPDATA",
		"NUMBER_OF_PROCESSORS", "LOCAL_OCR_PADDLE_DIR",
	} {
		if !has(out, must) {
			t.Errorf("子进程需要的变量 %q 被误删", must)
		}
	}
	for _, secret := range []string{
		"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY",
		"OPENAI_API_KEY", "AMC_BACKUP_PASSPHRASE", "AMC_DB_KEY",
		"AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY_ID", "GITHUB_TOKEN",
		"MY_CUSTOM_TOKEN", "MY_CUSTOM_KEY", "DB_PASSWORD",
	} {
		if has(out, secret) {
			t.Errorf("密钥变量 %q 被透传给子进程", secret)
		}
	}
}

// TestFromIsCaseInsensitive 确认大小写不敏感：Windows 上 path 与 PATH 等价，
// 小写的密钥名同样必须被拦（否则换个大小写就能绕过）。
func TestFromIsCaseInsensitive(t *testing.T) {
	out := From([]string{"path=C:\\Windows", "anthropic_api_key=sk-x"})
	if !has(out, "path") {
		t.Error("小写 path 应被视为 PATH 保留")
	}
	if has(out, "anthropic_api_key") {
		t.Error("小写 anthropic_api_key 应被拦截")
	}
}

// TestFromKeepsValueWithEquals 确认值里的 '=' 不会被误当成分隔符截断。
func TestFromKeepsValueWithEquals(t *testing.T) {
	out := From([]string{"TEMP=C:\\a=b"})
	if len(out) != 1 || out[0] != "TEMP=C:\\a=b" {
		t.Fatalf("值中的 '=' 被破坏: %#v", out)
	}
}
