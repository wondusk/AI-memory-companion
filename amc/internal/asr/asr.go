// Package asr 提供离线语音转写。
// 默认构建只包含占位实现；使用 -tags vosk 并准备 libvosk.dll 与模型即可启用。
package asr

import "errors"

// ErrUnavailable 表示当前构建未启用 ASR。
var ErrUnavailable = errors.New("ASR 未启用：请使用 -tags vosk 构建，并准备 third_party/vosk/libvosk.dll 与 models/vosk-model-small-cn-0.22")