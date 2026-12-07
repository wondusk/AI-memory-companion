package vad

import (
	"encoding/binary"
	"testing"
)

const testRate = 16000

// buildPCM 用「语音段/静音段」描述拼出 16-bit PCM。
// speech=true 时写入 440Hz 正弦（幅度 amplitude），否则写静音。
func buildPCM(specs []struct {
	ms        int
	speech    bool
	amplitude int16
}) []byte {
	var out []byte
	sample := 0
	for _, s := range specs {
		n := testRate * s.ms / 1000
		buf := make([]byte, n*2)
		for i := 0; i < n; i++ {
			var v int16
			if s.speech {
				// 方波更稳定，不依赖相位。
				if (sample/40)%2 == 0 {
					v = s.amplitude
				} else {
					v = -s.amplitude
				}
			}
			binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
			sample++
		}
		out = append(out, buf...)
	}
	return out
}

type spec = struct {
	ms        int
	speech    bool
	amplitude int16
}

func TestSplitSkipsSilence(t *testing.T) {
	pcm := buildPCM([]spec{
		{ms: 1000, speech: false},
		{ms: 1500, speech: true, amplitude: 8000},
		{ms: 3000, speech: false},
		{ms: 1200, speech: true, amplitude: 9000},
		{ms: 2000, speech: false},
	})
	segs := Split(pcm, testRate, DefaultConfig())
	if len(segs) != 2 {
		t.Fatalf("应切出 2 段语音，实际 %d", len(segs))
	}
	for _, s := range segs {
		if len(s.PCM) == 0 {
			t.Fatal("片段不应为空")
		}
	}
}

// 老师换气：1 秒短暂停顿小于 1.8s hangover，不应切断。
func TestSplitKeepsShortPause(t *testing.T) {
	pcm := buildPCM([]spec{
		{ms: 1200, speech: true, amplitude: 8000},
		{ms: 900, speech: false}, // 换气
		{ms: 1200, speech: true, amplitude: 8000},
		{ms: 2500, speech: false},
	})
	segs := Split(pcm, testRate, DefaultConfig())
	if len(segs) != 1 {
		t.Fatalf("换气不应切断句子，期望 1 段，实际 %d", len(segs))
	}
	if d := segs[0].DurationMs(); d < 3000 {
		t.Fatalf("合并后时长应约 3.3s，实际 %dms", d)
	}
}

// 长停顿（>1.8s）应切成两句。
func TestSplitCutsLongPause(t *testing.T) {
	pcm := buildPCM([]spec{
		{ms: 1200, speech: true, amplitude: 8000},
		{ms: 2600, speech: false},
		{ms: 1200, speech: true, amplitude: 8000},
		{ms: 2500, speech: false},
	})
	segs := Split(pcm, testRate, DefaultConfig())
	if len(segs) != 2 {
		t.Fatalf("长停顿应切成 2 句，实际 %d", len(segs))
	}
}

// 连续讲话超过 30 秒必须强制切分，避免单段无限增长。
func TestSplitMaxSegment(t *testing.T) {
	pcm := buildPCM([]spec{
		{ms: 70000, speech: true, amplitude: 8000},
		{ms: 2500, speech: false},
	})
	segs := Split(pcm, testRate, DefaultConfig())
	if len(segs) < 3 {
		t.Fatalf("70s 连续语音应至少切 3 段（30s 上限），实际 %d", len(segs))
	}
	for _, s := range segs {
		if s.DurationMs() > 32000 {
			t.Fatalf("单段不应超过约 30s，实际 %dms", s.DurationMs())
		}
	}
}

// 极短瞬态噪声应被丢弃。
func TestSplitDropsShortNoise(t *testing.T) {
	pcm := buildPCM([]spec{
		{ms: 1000, speech: false},
		{ms: 100, speech: true, amplitude: 12000}, // 咳嗽
		{ms: 2000, speech: false},
	})
	segs := Split(pcm, testRate, DefaultConfig())
	if len(segs) != 0 {
		t.Fatalf("100ms 瞬态应被丢弃，实际 %d 段", len(segs))
	}
}

// 片段应带预卷，使句首不低于能量起点太多。
func TestSplitPreRoll(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PreRollMs = 1500
	pcm := buildPCM([]spec{
		{ms: 2000, speech: false},
		{ms: 1500, speech: true, amplitude: 8000},
		{ms: 2500, speech: false},
	})
	segs := Split(pcm, testRate, cfg)
	if len(segs) != 1 {
		t.Fatalf("期望 1 段，实际 %d", len(segs))
	}
	// 语音本体 1500ms，加上 1500ms 预卷，总长应在 2.6s 以上。
	if d := segs[0].DurationMs(); d < 2600 {
		t.Fatalf("预卷后时长应约 3s，实际 %dms", d)
	}
}

func TestSplitEmpty(t *testing.T) {
	if segs := Split(nil, testRate, DefaultConfig()); len(segs) != 0 {
		t.Fatalf("空输入应返回空，实际 %d", len(segs))
	}
	if segs := Split([]byte{0, 0}, testRate, DefaultConfig()); len(segs) != 0 {
		t.Fatalf("过短输入应返回空，实际 %d", len(segs))
	}
}
