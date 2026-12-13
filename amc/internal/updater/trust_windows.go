//go:build windows

package updater

// Authenticode（WinVerifyTrust）校验：确认下载到的安装包带有受系统信任的签名。
//
// 为什么需要它：更新器目前的信任根是「GitHub API 返回的 sha256」。仓库账号（或
// Release 权限）被攻陷时，攻击者可以同时替换二进制与 digest，校验发现不了。
// 签名验证把信任根换成「受信任 CA 签发的证书」，与 GitHub 不在同一个系统里。
//
// 当前实现的边界（不要高估它）：
//   - 没有做发布者 pinning（winTrustFileInfo.pgKnownSubject 留空），所以任何系统
//     根库 CA 签发的完好签名都会通过，而不只是我们自己的发布证书；
//   - wtdRevokeNone 不查吊销，已被吊销的证书仍然通过；
//   - AMC_REQUIRE_SIGNATURE 默认关闭，签名失败只记 Warn（见 updater.go）。
//
// 要真正做到「只信任我们的发布证书」，需要先有发布证书，再填 pgKnownSubject 并
// 打开吊销检查。在此之前，这道闸只能挡住「完全没签名」的替换包。

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modwintrust              = windows.NewLazySystemDLL("wintrust.dll")
	procWinVerifyTrust       = modwintrust.NewProc("WinVerifyTrust")
	winTrustActionGenericV2  = windows.GUID{
		Data1: 0x00AAC56B,
		Data2: 0xCD44,
		Data3: 0x11d0,
		Data4: [8]byte{0x8C, 0xC2, 0x00, 0xC0, 0x4F, 0xC2, 0x95, 0xEE},
	}
)

// Wintrust 常量（Windows SDK wintrust.h）。
const (
	wtdUINone        = 2
	wtdRevokeNone    = 0
	wtdChoiceFile    = 1
	wtdStateActionVerify = 1
	wtdStateActionClose  = 2
)

type winTrustFileInfo struct {
	cbStruct       uint32
	pcwszFilePath  *uint16
	hFile          windows.Handle
	pgKnownSubject *windows.GUID
}

type winTrustData struct {
	cbStruct            uint32
	pPolicyCallbackData uintptr
	pSIPClientData      uintptr
	dwUIChoice          uint32
	fdwRevocationChecks uint32
	dwUnionChoice       uint32
	pFile               uintptr
	dwStateAction       uint32
	hWVTStateData       windows.Handle
	pwszURLReference    *uint16
	dwProvFlags         uint32
	dwUIContext         uint32
	pSignatureSettings  uintptr
}

// VerifySignature 校验文件的 Authenticode 签名链是否可信。
// 返回 (true, nil) 表示签名有效；(false, nil) 表示未签名或签名不可信。
func VerifySignature(path string) (bool, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	fileInfo := winTrustFileInfo{
		cbStruct:      uint32(unsafe.Sizeof(winTrustFileInfo{})),
		pcwszFilePath: pathPtr,
	}
	data := winTrustData{
		cbStruct:            uint32(unsafe.Sizeof(winTrustData{})),
		dwUIChoice:          wtdUINone,
		fdwRevocationChecks: wtdRevokeNone, // 离线/无网也能验签
		dwUnionChoice:       wtdChoiceFile,
		pFile:               uintptr(unsafe.Pointer(&fileInfo)),
		dwStateAction:       wtdStateActionVerify,
	}
	ret, _, _ := procWinVerifyTrust.Call(
		0,
		uintptr(unsafe.Pointer(&winTrustActionGenericV2)),
		uintptr(unsafe.Pointer(&data)),
	)
	// 关闭校验状态，避免句柄泄漏。
	data.dwStateAction = wtdStateActionClose
	_, _, _ = procWinVerifyTrust.Call(
		0,
		uintptr(unsafe.Pointer(&winTrustActionGenericV2)),
		uintptr(unsafe.Pointer(&data)),
	)
	if int32(uint32(ret)) == 0 {
		return true, nil
	}
	code := uint32(ret)
	if code == 0x800B0100 { // TRUST_E_NOSIGNATURE
		return false, nil
	}
	return false, fmt.Errorf("签名校验失败（0x%08X）", code)
}