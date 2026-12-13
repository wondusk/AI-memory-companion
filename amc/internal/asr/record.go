//go:build vosk

package asr

import (
	"fmt"
	"sync"

	"github.com/gen2brain/malgo"

	"amc/internal/safego"
)

// Recording 是一个正在运行的录音会话。
type Recording interface {
	Stop()
}

type sourceDevice struct {
	device *malgo.Device
	rec    *VoskRecognizer
	slicer *streamSlicer
	kind   string
}

// Recorder 支持麦克风与系统回环（WASAPI loopback）实时转写。
type Recorder struct {
	mu      sync.Mutex
	ctx     *malgo.AllocatedContext
	model   *VoskModel
	devices []sourceDevice
	onText  func(kind, text string)
	closed  bool
}

// StartRecordingSource 按 source（microphone/system/both）打开设备。
func StartRecordingSource(source, modelPath string, onText func(kind, text string)) (Recording, error) {
	if source == "" {
		source = "microphone"
	}
	var types []malgo.DeviceType
	var kinds []string
	switch source {
	case "system":
		types, kinds = []malgo.DeviceType{malgo.Loopback}, []string{"system"}
	case "both":
		types = []malgo.DeviceType{malgo.Capture, malgo.Loopback}
		kinds = []string{"microphone", "system"}
	default:
		types, kinds = []malgo.DeviceType{malgo.Capture}, []string{"microphone"}
	}

	SetLogLevel(-1)
	model, err := NewModel(modelPath)
	if err != nil {
		return nil, err
	}
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, func(string) {})
	if err != nil {
		model.Free()
		return nil, err
	}

	r := &Recorder{ctx: ctx, model: model, onText: onText}
	cleanup := func() {
		for _, d := range r.devices {
			d.device.Uninit()
			d.rec.Free()
		}
		ctx.Uninit()
		model.Free()
	}

	for i, deviceType := range types {
		kind := kinds[i]
		rec, err := model.NewRecognizer(float32(sampleRate))
		if err != nil {
			cleanup()
			return nil, err
		}
		cfg := malgo.DefaultDeviceConfig(deviceType)
		cfg.Capture.Format = malgo.FormatS16
		cfg.Capture.Channels = 1
		cfg.SampleRate = sampleRate
		cfg.Alsa.NoMMap = 1

		slicer := newStreamSlicer(sampleRate)
		var leftover []byte // 未凑满一帧的残留，跨回调保留
		emit := func(pcm []byte) {
			if text := transcribeChunkBytes(rec, pcm); text != "" && r.onText != nil {
				safego.Go("asr-text", func() { r.onText(kind, text) })
			}
		}
		callbacks := malgo.DeviceCallbacks{
			Data: func(_, input []byte, _ uint32) {
				if len(input) == 0 {
					return
				}
				r.mu.Lock()
				if r.closed {
					r.mu.Unlock()
					return
				}
				// 按 20ms 帧对齐后再交给断句器，避免半帧被当成整帧。
				buf := input
				if len(leftover) > 0 {
					buf = append(append([]byte{}, leftover...), input...)
				}
				frame := slicer.size()
				usable := len(buf) / frame * frame
				if usable > 0 {
					for _, seg := range slicer.push(buf[:usable]) {
						emit(seg)
					}
				}
				leftover = append(leftover[:0], buf[usable:]...)
				r.mu.Unlock()
			},
		}
		device, err := malgo.InitDevice(ctx.Context, cfg, callbacks)
		if err != nil {
			rec.Free()
			if kind == "system" && source == "both" {
				// 系统回环不可用时保留麦克风。
				continue
			}
			cleanup()
			return nil, fmt.Errorf("打开%s设备失败：%w", kind, err)
		}
		if err := device.Start(); err != nil {
			device.Uninit()
			rec.Free()
			if kind == "system" && source == "both" {
				continue
			}
			cleanup()
			return nil, err
		}
		r.devices = append(r.devices, sourceDevice{device: device, rec: rec, slicer: slicer, kind: kind})
	}
	if len(r.devices) == 0 {
		ctx.Uninit()
		model.Free()
		return nil, fmt.Errorf("没有可用的录音设备")
	}
	return r, nil
}

// Stop 停止所有设备并输出最后一段文本。
func (r *Recorder) Stop() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	type pending struct{ kind, text string }
	var texts []pending
	for _, d := range r.devices {
		if d.slicer != nil {
			if tail := d.slicer.flush(); len(tail) > 0 {
				if text := transcribeChunkBytes(d.rec, tail); text != "" {
					texts = append(texts, pending{kind: d.kind, text: text})
				}
			}
		}
		if text := resultText(d.rec.FinalResult()); text != "" {
			texts = append(texts, pending{kind: d.kind, text: text})
		}
	}
	devices, ctx, model, onText := r.devices, r.ctx, r.model, r.onText
	r.devices, r.ctx, r.model = nil, nil, nil
	r.mu.Unlock()

	for _, item := range texts {
		if onText != nil {
			onText(item.kind, item.text)
		}
	}
	for _, d := range devices {
		d.device.Uninit()
		d.rec.Free()
	}
	if ctx != nil {
		ctx.Uninit()
	}
	if model != nil {
		model.Free()
	}
}

// ListDevices 列出录音设备（麦克风与回环）。
func ListDevices() ([]string, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, func(string) {})
	if err != nil {
		return nil, err
	}
	defer ctx.Uninit()

	infos, err := ctx.Devices(malgo.Capture)
	if err != nil {
		return nil, err
	}
	var names []string
	for i := range infos {
		names = append(names, infos[i].Name())
	}
	return names, nil
}