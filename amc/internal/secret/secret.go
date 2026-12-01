// Package secret 用 Windows DPAPI 加密保存 API Key。
//
// 密文只能被当前 Windows 用户解密（CryptProtectData 默认用户作用域），
// 即使 data/secret.bin 被拷走，换机器或换用户也解不开。
package secret

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cryptProtectUIForbidden = 0x1
)

var (
	modcrypt32             = windows.NewLazySystemDLL("crypt32.dll")
	procCryptProtectData   = modcrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modcrypt32.NewProc("CryptUnprotectData")
	modkernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procLocalFree          = modkernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(data []byte) dataBlob {
	if len(data) == 0 {
		return dataBlob{}
	}
	return dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
}

func (b dataBlob) bytes() []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	copy(out, unsafe.Slice(b.pbData, b.cbData))
	return out
}

func (b dataBlob) free() {
	if b.pbData != nil {
		_, _, _ = procLocalFree.Call(uintptr(unsafe.Pointer(b.pbData)))
	}
}

// Protect 用当前用户的 DPAPI 密钥加密。
func Protect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("secret: 内容为空")
	}
	in := newBlob(plain)
	var out dataBlob
	r, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, errors.New("secret: 加密失败：" + err.Error())
	}
	defer out.free()
	return out.bytes(), nil
}

// Unprotect 解密 DPAPI 密文。
func Unprotect(cipher []byte) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, errors.New("secret: 密文为空")
	}
	in := newBlob(cipher)
	var out dataBlob
	r, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, errors.New("secret: 解密失败（可能换了 Windows 用户或机器）：" + err.Error())
	}
	defer out.free()
	return out.bytes(), nil
}

// Save 加密并写入文件（仅当前用户可读）。
func Save(path, token string) error {
	cipher, err := Protect([]byte(token))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, cipher, 0o600)
}

// Load 读取并解密；文件不存在时返回 ("", false, nil)。
func Load(path string) (string, bool, error) {
	cipher, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	plain, err := Unprotect(cipher)
	if err != nil {
		return "", false, err
	}
	return string(plain), true, nil
}

// Exists 判断加密文件是否存在。
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Remove 删除加密文件。
func Remove(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
