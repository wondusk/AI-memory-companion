//go:build !windows

package updater

// VerifySignature 在非 Windows 平台不可用（应用本身只在 Windows 发布）。
func VerifySignature(path string) (bool, error) { return false, nil }