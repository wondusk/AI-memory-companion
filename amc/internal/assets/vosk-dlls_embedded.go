//go:build embedded

package assets

import _ "embed"

//go:embed vosk-dlls/libvosk.dll
var dllLibvosk []byte

//go:embed vosk-dlls/libstdc++-6.dll
var dllLibstdcpp []byte

//go:embed vosk-dlls/libwinpthread-1.dll
var dllLibwinpthread []byte

//go:embed vosk-dlls/libgcc_s_seh-1.dll
var dllLibgcc []byte

func init() {
	embeddedVoskDLLs = map[string][]byte{
		"libvosk.dll":         dllLibvosk,
		"libstdc++-6.dll":     dllLibstdcpp,
		"libwinpthread-1.dll": dllLibwinpthread,
		"libgcc_s_seh-1.dll":  dllLibgcc,
	}
}
