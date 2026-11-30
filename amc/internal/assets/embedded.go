//go:build embedded

package assets

import _ "embed"

//go:embed vosk-model.zip
var voskZip []byte

func init() {
	embeddedVosk = voskZip
}