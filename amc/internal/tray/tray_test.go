package tray

import "testing"

func TestStatusAndTooltipText(t *testing.T) {
	cases := []struct {
		state   State
		screen  string
		audio   string
		status  string
		tooltip string
	}{
		{State{}, "屏幕采集：已关闭", "录音：已关闭", "上次采集 —", "AI 记忆增强伙伴 · 待机"},
		{State{ScreenOn: true, LastCapture: "12:03:45"}, "屏幕采集：已开启", "录音：已关闭", "上次采集 12:03:45", "AI 记忆增强伙伴 · 屏幕采集中"},
		{State{ScreenOn: true, AudioOn: true}, "屏幕采集：已开启", "录音：已开启", "上次采集 —", "AI 记忆增强伙伴 · 屏幕采集中 · 录音中"},
	}
	for _, c := range cases {
		if got := screenTitle(c.state.ScreenOn); got != c.screen {
			t.Fatalf("screenTitle(%v) = %q, want %q", c.state.ScreenOn, got, c.screen)
		}
		if got := audioTitle(c.state.AudioOn); got != c.audio {
			t.Fatalf("audioTitle(%v) = %q, want %q", c.state.AudioOn, got, c.audio)
		}
		if got := statusTitle(c.state.LastCapture); got != c.status {
			t.Fatalf("statusTitle(%q) = %q, want %q", c.state.LastCapture, got, c.status)
		}
		if got := tooltipFor(c.state); got != c.tooltip {
			t.Fatalf("tooltipFor(%+v) = %q, want %q", c.state, got, c.tooltip)
		}
	}
}
