//go:build windows

package updater

// Authenticode（WinVerifyTrust）校验：确认下载到的安装包带有受系统信任的签名。
//
// 为什么需要它：更新器目前的信任根是「GitHub API 返回的 sha256」。仓库账号（或
// Release 权限）被攻陷时，攻击者可以同时替换二进制与 digest，校验发现不了。
// 签名验证把信任根换成「受信任 CA 签发的证书」，与 GitHub 不在同一个系统里。
//
// 当前实现的边界（不要高估它）：
//   - WinVerifyTrust 本身不做发布者 pinning（winTrustFileInfo.pgKnownSubject 留空），
//     所以任何系统根库 CA 签发的完好签名都会通过，而不只是我们自己的发布证书；
//     另提供了 `SignerSubject`，由 updater 在 AMC_UPDATE_PUBLISHER 非空时做主体比对；
//   - wtdRevokeNone 不查吊销，已被吊销的证书仍然通过；
//   - 是否强制要求签名由 updater 的策略决定：显式开关、当前 exe 已签名（防降级）、
//     或配置了发布者 pinning 时强制；历史未签名安装保持「只告警」，不会被锁死。

import (
	"errors"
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

// CryptoAPI 常量（Windows SDK wincrypt.h）。
const (
	certQueryObjectFile                 = 1
	certQueryContentFlagPKCSSignedEmbed = 0x10
	certQueryFormatFlagBinary           = 0x02
	cmsgSignerCertInfoParam             = 19
	certFindSubjectCert                 = 0x000B0000 // CERT_COMPARE_SUBJECT_CERT << CERT_COMPARE_SHIFT
	certNameSimpleDisplayType           = 4
)

var (
	modcrypt32                     = windows.NewLazySystemDLL("crypt32.dll")
	procCryptQueryObject           = modcrypt32.NewProc("CryptQueryObject")
	procCryptMsgGetParam           = modcrypt32.NewProc("CryptMsgGetParam")
	procCryptMsgClose              = modcrypt32.NewProc("CryptMsgClose")
	procCertFindCertificateInStore = modcrypt32.NewProc("CertFindCertificateInStore")
	procCertGetNameStringW         = modcrypt32.NewProc("CertGetNameStringW")
	procCertFreeCertificateContext = modcrypt32.NewProc("CertFreeCertificateContext")
	procCertCloseStore             = modcrypt32.NewProc("CertCloseStore")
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

// SignerSubject 返回文件 Authenticode 签名者的主体显示名（取不到时返回错误）。
//
// 走 CryptQueryObject → CMSG_SIGNER_CERT_INFO_PARAM → CertFindCertificateInStore
// → CertGetNameStringW：CMSG_SIGNER_CERT_INFO_PARAM 直接给出签名者证书的 CERT_INFO，
// 可以原样交给 CertFindCertificateInStore(CERT_FIND_SUBJECT_CERT)，
// 不需要在这里手写 CERT_INFO 结构体。
//
// 任何一步失败都返回错误：调用方（发布者 pinning）据此**拒绝**更新——
// 失败即拒绝，不会因为「读不到主体」而放行。
func SignerSubject(path string) (string, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var encoding, contentType, format uint32
	var hStore, hMsg windows.Handle
	ok, _, callErr := procCryptQueryObject.Call(
		uintptr(certQueryObjectFile),
		uintptr(unsafe.Pointer(pathPtr)),
		uintptr(certQueryContentFlagPKCSSignedEmbed),
		uintptr(certQueryFormatFlagBinary),
		0,
		uintptr(unsafe.Pointer(&encoding)),
		uintptr(unsafe.Pointer(&contentType)),
		uintptr(unsafe.Pointer(&format)),
		uintptr(unsafe.Pointer(&hStore)),
		uintptr(unsafe.Pointer(&hMsg)),
		0,
	)
	if ok == 0 {
		return "", fmt.Errorf("CryptQueryObject 失败（文件可能未签名）：%v", callErr)
	}
	defer procCryptMsgClose.Call(uintptr(hMsg))
	defer procCertCloseStore.Call(uintptr(hStore), 0)

	var cb uint32
	if ok, _, _ := procCryptMsgGetParam.Call(uintptr(hMsg), uintptr(cmsgSignerCertInfoParam),
		0, 0, uintptr(unsafe.Pointer(&cb))); ok == 0 || cb == 0 {
		return "", errors.New("取不到签名者证书信息")
	}
	buf := make([]byte, cb)
	if ok, _, _ := procCryptMsgGetParam.Call(uintptr(hMsg), uintptr(cmsgSignerCertInfoParam),
		0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&cb))); ok == 0 {
		return "", errors.New("读取签名者证书信息失败")
	}
	cert, _, _ := procCertFindCertificateInStore.Call(uintptr(hStore), uintptr(encoding), 0,
		uintptr(certFindSubjectCert), uintptr(unsafe.Pointer(&buf[0])), 0)
	if cert == 0 {
		return "", errors.New("在签名里找不到发布者证书")
	}
	defer procCertFreeCertificateContext.Call(cert)

	n, _, _ := procCertGetNameStringW.Call(cert, uintptr(certNameSimpleDisplayType), 0, 0, 0, 0)
	if n <= 1 {
		return "", errors.New("读取签名主体失败")
	}
	out := make([]uint16, n)
	if got, _, _ := procCertGetNameStringW.Call(cert, uintptr(certNameSimpleDisplayType), 0, 0,
		uintptr(unsafe.Pointer(&out[0])), uintptr(n)); got == 0 {
		return "", errors.New("读取签名主体失败")
	}
	return windows.UTF16ToString(out), nil
}
