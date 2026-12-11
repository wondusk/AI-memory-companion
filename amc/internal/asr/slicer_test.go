//go:build vosk

package asr

import (
	"encoding/binary"
	"testing"
)

// toneFrames 生成 ms 毫秒的方波（speech）或静音（silence），按 20ms 一帧切好。
func toneFrames(ms int, speech bool) [][]byte {
	const rate = 16000
	frameSamples := rate * 20 / 1000
	n := ms / 20
	out := make([][]byte, 0, n)
	sample := 0
	for i := 0; i < n; i++ {
		buf := make([]byte, frameSamples*2)
		for j := 0; j < frameSamples; j++ {
			var v int16
			if speech {
				if (sample/40)%2 == 0 {
					v = 8000
				} else {
					v = -8000
				}
			}
			binary.LittleEndian.PutUint16(buf[j*2:], uint16(v))
			sample++
		}
		out = append(out, buf)
	}
	return out
}

func feed(s *streamSlicer, frames [][]byte) [][]byte {
	var segs [][]byte
	for _, f := range frames {
		if seg := s.step(f); seg != nil {
			segs = append(segs, seg)
		}
	}
	return segs
}

func TestSlicerCutsOnLongSilence(t *testing.T) {
	s := newStreamSlicer(16000)
	frames := append(toneFrames(1200, true), toneFrames(2400, false)...)
	segs := feed(s, frames)
	if len(segs) != 1 {
		t.Fatalf("1.2s 语音后静音 2.4s 应收 1 句，实际 %d", len(segs))
	}
}

func TestSlicerKeepsBreath(t *testing.T) {
	s := newStreamSlicer(16000)
	// 0.9 秒换气小于 1.8s hangover，不应切分。
	frames := append(toneFrames(1200, true), toneFrames(900, false)...)
	frames = append(frames, toneFrames(1200, true)...)
	frames = append(frames, toneFrames(2400, false)...)
	segs := feed(s, frames)
	if len(segs) != 1 {
		t.Fatalf("换气不应切断，期望 1 句，实际 %d", len(segs))
	}
	if len(segs[0]) < 3*16000*2 {
		t.Fatalf("合并后应超过 3 秒，实际 %d 字节", len(segs[0]))
	}
}

func TestSlicerForcesMaxSegment(t *testing.T) {
	s := newStreamSlicer(16000)
	segs := feed(s, toneFrames(40000, true))
	if len(segs) == 0 {
		t.Fatal("连续 40 秒音频应至少切出一段")
	}
	for _, seg := range segs {
		ms := len(seg) / 2 * 1000 / 16000
		if ms > 33000 {
			t.Fatalf("单段应不超过约 30 秒，实际 %dms", ms)
		}
	}
}

func TestSlicerFlushTail(t *testing.T) {
	s := newStreamSlicer(16000)
	// 只有语音、没有静音结尾。
	for _, f := range toneFrames(1000, true) {
		s.step(f)
	}
	if tail := s.flush(); len(tail) == 0 {
		t.Fatal("停止时应冲刷出残留语音")
	}
	if tail := s.flush(); tail != nil {
		t.Fatal("重复 flush 应返回空")
	}
}

func TestSlicerPreRoll(t *testing.T) {
	s := newStreamSlicer(16000)
	// 先静音 1.5 秒建立预卷，再说话；片段长度应大于纯语音时长。
	silence := toneFrames(1500, false)
	for _, f := range silence {
		s.step(f)
	}
	var seg []byte
	for _, f := range toneFrames(1000, true) {
		if got := s.step(f); got != nil {
			seg = got
		}
	}
	if seg == nil {
		seg = s.flush()
	}
	ms := len(seg) / 2 * 1000 / 16000
	if ms < 2000 {
		t.Fatalf("预卷后应约 2.5s，实际 %dms", ms)
	}
}
