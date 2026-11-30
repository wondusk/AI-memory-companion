//go:build !vosk

// Package asr 提供离线语音转写。默认构建不含 Vosk cgo；
// 使用 -tags vosk 并准备 libvosk.dll 与模型即可启用。
package asr

// Available 返回是否启用 ASR。
func Available() bool { return false }

// Recording 是录音会话占位接口。
type Recording interface{ Stop() }

// StartRecordingSource 在未启用 cgo 时直接返回错误。
func StartRecordingSource(source, modelPath string, onText func(kind, text string)) (Recording, error) {
	return nil, ErrUnavailable
}

// ListDevices 在未启用 cgo 时直接返回错误。
func ListDevices() ([]string, error) {
	return nil, ErrUnavailable
}

// TranscribeWAV 在未启用 cgo 时直接返回错误。
func TranscribeWAV(path, modelPath string) (string, error) {
	return "", ErrUnavailable
}
// PreloadRuntime 在无 ASR 构建下不做任何事。
func PreloadRuntime() error { return ErrUnavailable }