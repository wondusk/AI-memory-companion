//go:build !windows

package updater

import "errors"

// VerifySignature 在非 Windows 平台不可用（应用本身只在 Windows 发布）。
func VerifySignature(path string) (bool, error) { return false, nil }

// SignerSubject 在非 Windows 平台不可用；返回错误让调用方按「失败即拒绝」处理。
func SignerSubject(path string) (string, error) {
	return "", errors.New("非 Windows 平台无法读取签名主体")
}
