//go:build vosk

package asr

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"amc/internal/vad"
)

const (
	sampleRate  = 16000
	blockFrames = 2000 // 0.125 秒
)

// Available 返回是否启用 ASR。
func Available() bool { return true }

// TranscribeWAV 把 16 kHz 单声道 16-bit WAV 转成文本。
// 先用 VAD 切出语音片段，静音段不送识别；片段过短或整段无语音时返回空串。
func TranscribeWAV(path, modelPath string) (string, error) {
	segs, err := TranscribeWAVSegments(path, modelPath, vadSegments)
	if err != nil {
		return "", err
	}
	texts := make([]string, 0, len(segs))
	for _, s := range segs {
		texts = append(texts, s.Text)
	}
	return joinText(texts), nil
}

// SegmentText 是一段语音的识别结果及其在音频中的时间范围。
type SegmentText struct {
	StartMs int
	EndMs   int
	Text    string
}

// segmenter 是切分函数，便于测试替换。
type segmenter func(pcm []byte) [][]byte

// vadSegments 是默认切分：用 vad.Split 的参数化默认配置。
func vadSegments(pcm []byte) [][]byte {
	segs := vad.Split(pcm, sampleRate, vad.DefaultConfig())
	out := make([][]byte, 0, len(segs))
	for _, s := range segs {
		out = append(out, s.PCM)
	}
	return out
}

// TranscribeWAVSegments 一边切分一边识别，返回逐段文本（带时间范围）。
// split 为 nil 时不做切分，整段识别。
func TranscribeWAVSegments(path, modelPath string, split segmenter) ([]SegmentText, error) {
	pcm, err := readWAV(path, sampleRate)
	if err != nil {
		return nil, err
	}
	SetLogLevel(-1)
	model, err := NewModel(modelPath)
	if err != nil {
		return nil, fmt.Errorf("加载 Vosk 模型失败：%w", err)
	}
	defer model.Free()

	var chunks [][]byte
	if split != nil {
		chunks = split(pcm)
		if len(chunks) == 0 {
			return nil, nil
		}
	} else {
		chunks = [][]byte{pcm}
	}

	var out []SegmentText
	for _, chunk := range chunks {
		text, err := transcribeChunk(model, chunk)
		if err != nil {
			return nil, err
		}
		if text != "" {
			out = append(out, SegmentText{Text: text})
		}
	}
	return out, nil
}

func transcribeChunk(model *VoskModel, pcm []byte) (string, error) {
	rec, err := model.NewRecognizer(float32(sampleRate))
	if err != nil {
		return "", fmt.Errorf("创建识别器失败：%w", err)
	}
	defer rec.Free()
	return transcribeChunkBytes(rec, pcm), nil
}

// transcribeChunkBytes 用已建好的识别器识别一段 PCM（供实时切片复用，避免重复建模型）。
func transcribeChunkBytes(rec *VoskRecognizer, pcm []byte) string {
	if rec == nil || len(pcm) == 0 {
		return ""
	}
	var pieces []string
	step := blockFrames * 2
	for i := 0; i < len(pcm); i += step {
		end := i + step
		if end > len(pcm) {
			end = len(pcm)
		}
		if rec.AcceptWaveform(pcm[i:end]) == 1 {
			pieces = append(pieces, resultText(rec.Result()))
		}
	}
	pieces = append(pieces, resultText(rec.FinalResult()))
	return joinText(pieces)
}

func resultText(raw string) string {
	var payload struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return ""
	}
	return payload.Text
}

func joinText(pieces []string) string {
	var out []string
	for _, p := range pieces {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "")
}

// readWAV 读取 PCM WAV，校验采样率并降混为单声道 16-bit。
func readWAV(path string, wantRate int) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("不是有效的 WAV 文件")
	}
	pos := 12
	for pos+8 <= len(data) {
		id := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		body := data[pos+8:]
		if size < 0 || size > len(body) {
			size = len(body)
		}
		body = body[:size]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, fmt.Errorf("WAV fmt 段损坏")
			}
			channels := int(binary.LittleEndian.Uint16(body[2:4]))
			rate := int(binary.LittleEndian.Uint32(body[4:8]))
			bits := int(binary.LittleEndian.Uint16(body[14:16]))
			audioFormat := int(binary.LittleEndian.Uint16(body[0:2]))
			if audioFormat != 1 || bits != 16 {
				return nil, fmt.Errorf("仅支持 16-bit PCM WAV")
			}
			if rate != wantRate {
				return nil, fmt.Errorf("采样率需为 %d Hz，当前 %d Hz", wantRate, rate)
			}
			if channels < 1 {
				return nil, fmt.Errorf("无效声道数")
			}
			// 找到 data 段
			pos2 := pos + 8 + size
			if size%2 == 1 {
				pos2++
			}
			for pos2+8 <= len(data) {
				id2 := string(data[pos2 : pos2+4])
				size2 := int(binary.LittleEndian.Uint32(data[pos2+4 : pos2+8]))
				if id2 == "data" {
					pcm := data[pos2+8:]
					if size2 > 0 && size2 < len(pcm) {
						pcm = pcm[:size2]
					}
					return toMono(pcm, channels), nil
				}
				pos2 += 8 + size2
				if size2%2 == 1 {
					pos2++
				}
			}
			return nil, fmt.Errorf("WAV 缺少 data 段")
		}
		pos += 8 + size
		if size%2 == 1 {
			pos++
		}
	}
	return nil, fmt.Errorf("WAV 缺少 fmt 段")
}

func toMono(pcm []byte, channels int) []byte {
	if channels == 1 {
		return pcm
	}
	frames := len(pcm) / (2 * channels)
	out := make([]byte, frames*2)
	for i := 0; i < frames; i++ {
		src := i * 2 * channels
		out[i*2] = pcm[src]
		out[i*2+1] = pcm[src+1]
	}
	return out
}