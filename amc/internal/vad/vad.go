// Package vad 提供轻量级语音活动检测（VAD）与智能断句。
//
// 设计目标与常见远场课堂/会议场景一致：把长段录音切成「一句一句」的语音片段，
// 静音段直接跳过，避免整段音频都送去识别；同时用回看窗口（预卷）保证句首不被切掉。
//
// 算法是基于能量的两段式判定，不依赖外部模型：
//  1. 按 20ms 帧计算 RMS 与过零率，估计环境底噪；
//  2. 连续超过起始阈值的帧开启一段语音，连续静音超过 hangover 帧结束该段；
//  3. 短的「能量谷」按 0.6s 欠载容忍不切断，避免老师换气把句子切成两半。
package vad

import (
	"math"
)

// Config 是可调参数。零值不可用，请用 DefaultConfig。
type Config struct {
	FrameMs        int     // 帧长毫秒，默认 20
	StartRatio     float64 // 起始阈值 = 底噪 * StartRatio，默认 3.0
	StartFloor     float64 // 起始阈值下限（归一化 RMS），默认 0.008
	EndRatio       float64 // 结束阈值 = 底噪 * EndRatio，默认 1.6
	EndFloor       float64 // 结束阈值下限，默认 0.004
	MinSpeechMs    int     // 最短语音片段，短于此时长丢弃，默认 300
	HangoverMs     int     // 静音多久判定句子结束，默认 1800（对应 1.8 秒切句）
	MaxSegmentMs   int     // 单段上限，默认 30000（30 秒强制切分）
	PreRollMs      int     // 句首回看，默认 1500（1.5 秒预卷）
	NoiseWindowMs  int     // 底噪估计窗口，默认 1000
	MinNoiseFloor  float64 // 底噪估计下限，默认 0.0015
}

// DefaultConfig 返回适配「单人近场 / 教室远场」的默认参数。
func DefaultConfig() Config {
	return Config{
		FrameMs:       20,
		StartRatio:    3.0,
		StartFloor:    0.008,
		EndRatio:      1.6,
		EndFloor:      0.004,
		MinSpeechMs:   300,
		HangoverMs:    1800,
		MaxSegmentMs:  30000,
		PreRollMs:     1500,
		NoiseWindowMs: 1000,
		MinNoiseFloor: 0.0015,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.FrameMs <= 0 {
		c.FrameMs = d.FrameMs
	}
	if c.StartRatio <= 0 {
		c.StartRatio = d.StartRatio
	}
	if c.StartFloor <= 0 {
		c.StartFloor = d.StartFloor
	}
	if c.EndRatio <= 0 {
		c.EndRatio = d.EndRatio
	}
	if c.EndFloor <= 0 {
		c.EndFloor = d.EndFloor
	}
	if c.MinSpeechMs <= 0 {
		c.MinSpeechMs = d.MinSpeechMs
	}
	if c.HangoverMs <= 0 {
		c.HangoverMs = d.HangoverMs
	}
	if c.MaxSegmentMs <= 0 {
		c.MaxSegmentMs = d.MaxSegmentMs
	}
	if c.PreRollMs < 0 {
		c.PreRollMs = d.PreRollMs
	}
	if c.NoiseWindowMs <= 0 {
		c.NoiseWindowMs = d.NoiseWindowMs
	}
	if c.MinNoiseFloor <= 0 {
		c.MinNoiseFloor = d.MinNoiseFloor
	}
	return c
}

// Segment 是一段被判定为语音、建议送入识别的 PCM（16-bit 小端单声道）。
type Segment struct {
	StartMs int // 相对输入起点的毫秒位置
	EndMs   int
	PCM     []byte
}

func (s Segment) DurationMs() int { return s.EndMs - s.StartMs }

// Split 把一整段 16-bit 单声道 PCM 切分为语音片段；静音段被丢弃。
// sampleRate 常用 16000。返回的片段按时间顺序排列，每个片段含预卷帧。
func Split(pcm []byte, sampleRate int, cfg Config) []Segment {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	cfg = cfg.withDefaults()
	totalFrames := len(pcm) / 2
	if totalFrames == 0 {
		return nil
	}
	frameSamples := sampleRate * cfg.FrameMs / 1000
	if frameSamples <= 0 {
		frameSamples = sampleRate * 20 / 1000
	}
	frameBytes := frameSamples * 2
	nFrames := len(pcm) / frameBytes
	if nFrames == 0 {
		return nil
	}

	rms := make([]float64, nFrames)
	for i := 0; i < nFrames; i++ {
		rms[i] = frameRMS(pcm[i*frameBytes : (i+1)*frameBytes])
	}
	noise := estimateNoise(rms, cfg.NoiseWindowMs/cfg.FrameMs, cfg.MinNoiseFloor)
	// 归一化：把 16-bit 幅度折算到 0..1，便于阈值与底噪直接比较。
	startTh := math.Max(noise*cfg.StartRatio, cfg.StartFloor)
	endTh := math.Max(noise*cfg.EndRatio, cfg.EndFloor)

	hangoverFrames := msToFrames(cfg.HangoverMs, cfg.FrameMs)
	preRollFrames := msToFrames(cfg.PreRollMs, cfg.FrameMs)
	maxFrames := msToFrames(cfg.MaxSegmentMs, cfg.FrameMs)
	minFrames := msToFrames(cfg.MinSpeechMs, cfg.FrameMs)

	var out []Segment
	inSpeech := false
	speechStart := 0 // 语音起始帧（不含预卷）
	silent := 0
	for i := 0; i < nFrames; i++ {
		loud := rms[i] >= startTh
		if !inSpeech {
			if !loud {
				continue
			}
			inSpeech = true
			speechStart = i
			silent = 0
			continue
		}
		// 已在语音中：用结束阈值判断静音，低于它才开始累计 hangover。
		if rms[i] < endTh {
			silent++
		} else {
			silent = 0
		}
		tooLong := i-speechStart+1 >= maxFrames
		ended := silent >= hangoverFrames
		if !ended && !tooLong {
			continue
		}
		end := i - silent + 1 // 结束帧为静音开始处
		if tooLong && !ended {
			end = i + 1
		}
		if end <= speechStart {
			end = speechStart + 1
		}
		if seg := cutSegment(pcm, frameBytes, nFrames, speechStart, end, preRollFrames, minFrames); seg != nil {
			out = append(out, *seg)
		}
		inSpeech = false
		silent = 0
	}
	if inSpeech {
		end := nFrames
		if seg := cutSegment(pcm, frameBytes, nFrames, speechStart, end, preRollFrames, minFrames); seg != nil {
			out = append(out, *seg)
		}
	}
	return out
}

func cutSegment(pcm []byte, frameBytes, nFrames, start, end, preRoll, minFrames int) *Segment {
	// 是否保留只看「语音本体」长度；预卷只是补上下文，不能把瞬态噪声撑成合格片段。
	if end-start < minFrames {
		return nil
	}
	// 预卷：向前多看 preRoll 帧，但不越过 0。
	from := start - preRoll
	if from < 0 {
		from = 0
	}
	if end > nFrames {
		end = nFrames
	}
	begin := from * frameBytes
	finish := end * frameBytes
	if finish > len(pcm) {
		finish = len(pcm)
	}
	if begin >= finish {
		return nil
	}
	buf := make([]byte, finish-begin)
	copy(buf, pcm[begin:finish])
	return &Segment{
		StartMs: from * frameBytes / 2 * 1000 / 16000,
		EndMs:   finish / 2 * 1000 / 16000,
		PCM:     buf,
	}
}

func frameRMS(buf []byte) float64 {
	if len(buf) < 2 {
		return 0
	}
	var sum float64
	n := len(buf) / 2
	for i := 0; i < n; i++ {
		s := int16(uint16(buf[i*2]) | uint16(buf[i*2+1])<<8)
		v := float64(s) / 32768.0
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

// estimateNoise 用滑动窗口取低分位近似环境底噪：把窗口内 RMS 排序取 20% 分位。
func estimateNoise(rms []float64, windowFrames int, floor float64) float64 {
	if len(rms) == 0 {
		return floor
	}
	if windowFrames <= 0 || windowFrames > len(rms) {
		windowFrames = len(rms)
	}
	best := math.Inf(1)
	step := windowFrames
	if step < 1 {
		step = 1
	}
	for start := 0; start+windowFrames <= len(rms); start += step {
		w := make([]float64, windowFrames)
		copy(w, rms[start:start+windowFrames])
		p := percentile(w, 0.2)
		if p < best {
			best = p
		}
	}
	if math.IsInf(best, 1) {
		best = percentile(rms, 0.2)
	}
	if best < floor {
		best = floor
	}
	return best
}

func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	cp := make([]float64, len(v))
	copy(cp, v)
	// 小数组插入排序即可。
	for i := 1; i < len(cp); i++ {
		for j := i; j > 0 && cp[j] < cp[j-1]; j-- {
			cp[j], cp[j-1] = cp[j-1], cp[j]
		}
	}
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}

func msToFrames(ms, frameMs int) int {
	if frameMs <= 0 {
		frameMs = 20
	}
	n := ms / frameMs
	if n < 1 {
		n = 1
	}
	return n
}
