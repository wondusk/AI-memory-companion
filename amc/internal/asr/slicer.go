//go:build vosk

package asr

import (
	"math"

	"amc/internal/vad"
)

// streamSlicer 替代 Vosk 自带的 endpoint 切句（默认约 0.6 秒就切，
// 老师换气会把一句话切成两半）。判定规则：
//   - 能量超过起始阈值即进入语音；
//   - 处于语音中，能量低于结束阈值并持续静音 ≥ HangoverMs 才收句（默认 1.8 秒）；
//   - 单句超过 MaxSegmentMs 强制收句（默认 30 秒）；
//   - 每句前置 PreRollMs 的预卷（默认 1.5 秒），避免丢句首。
type streamSlicer struct {
	frameBytes int
	startTh    float64
	endTh      float64
	hangover   int
	preRoll    int
	maxFrames  int

	pre      []byte // 语音开始前滚动的预卷缓冲
	cur      []byte // 当前语音片段
	inSpeech bool
	frames   int
	silent   int
}

func newStreamSlicer(sampleRate int) *streamSlicer {
	cfg := vad.DefaultConfig()
	frameSamples := sampleRate * cfg.FrameMs / 1000
	if frameSamples <= 0 {
		frameSamples = sampleRate * 20 / 1000
	}
	msToFrames := func(ms int) int {
		n := ms / cfg.FrameMs
		if n < 1 {
			n = 1
		}
		return n
	}
	return &streamSlicer{
		frameBytes: frameSamples * 2,
		startTh:    cfg.StartFloor,
		endTh:      cfg.EndFloor,
		hangover:   msToFrames(cfg.HangoverMs),
		preRoll:    msToFrames(cfg.PreRollMs),
		maxFrames:  msToFrames(cfg.MaxSegmentMs),
	}
}

// size 返回一帧字节数，供调用方按帧对齐切分输入。
func (s *streamSlicer) size() int { return s.frameBytes }

// push 送入任意长度 PCM，返回本次可以送去识别的完整语音片段。
func (s *streamSlicer) push(pcm []byte) [][]byte {
	var out [][]byte
	for len(pcm) >= s.frameBytes {
		if seg := s.step(pcm[:s.frameBytes]); seg != nil {
			out = append(out, seg)
		}
		pcm = pcm[s.frameBytes:]
	}
	return out
}

func (s *streamSlicer) step(frame []byte) []byte {
	level := frameLevel(frame)
	loud := level >= s.startTh
	quiet := level < s.endTh
	s.frames++

	if !s.inSpeech {
		// 滚动维护预卷，最多保留 preRoll 帧。
		s.pre = append(s.pre, frame...)
		maxPre := s.preRoll * s.frameBytes
		if len(s.pre) > maxPre {
			s.pre = s.pre[len(s.pre)-maxPre:]
		}
		if !loud {
			return nil
		}
		s.inSpeech = true
		s.cur = append(s.cur[:0], s.pre...)
		s.silent = 0
		return nil
	}

	s.cur = append(s.cur, frame...)
	if quiet {
		s.silent++
	} else {
		s.silent = 0
	}
	if s.silent >= s.hangover || s.frames >= s.maxFrames {
		seg := s.cur
		s.cur = nil
		s.inSpeech = false
		s.frames = 0
		s.silent = 0
		s.pre = s.pre[:0]
		return seg
	}
	return nil
}

// flush 在停止录音时取出残留语音。
func (s *streamSlicer) flush() []byte {
	if !s.inSpeech || len(s.cur) == 0 {
		return nil
	}
	seg := s.cur
	s.cur = nil
	s.inSpeech = false
	return seg
}

// frameLevel 计算一帧 16-bit PCM 的归一化 RMS。
func frameLevel(buf []byte) float64 {
	n := len(buf) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		s := int16(uint16(buf[i*2]) | uint16(buf[i*2+1])<<8)
		v := float64(s) / 32768.0
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}
