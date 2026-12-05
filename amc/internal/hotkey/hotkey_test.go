package hotkey

import "testing"

func TestParseNormalizesShortcuts(t *testing.T) {
	tests := []struct {
		input      string
		modifiers  uint32
		vk         uint32
		normalized string
	}{
		{"ctrl+alt+e", ModControl | ModAlt, 0x45, "Ctrl+Alt+E"},
		{"shift + control + F12", ModShift | ModControl, 0x7b, "Ctrl+Shift+F12"},
		{"Alt+0", ModAlt, '0', "Alt+0"},
		{"shift+printscreen", ModShift, 0x2c, "Shift+Printscreen"},
	}
	for _, tt := range tests {
		modifiers, vk, normalized, err := Parse(tt.input)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.input, err)
			continue
		}
		if modifiers != tt.modifiers || vk != tt.vk || normalized != tt.normalized {
			t.Errorf("Parse(%q) = %x/%x/%q，期望 %x/%x/%q", tt.input, modifiers, vk, normalized, tt.modifiers, tt.vk, tt.normalized)
		}
	}
}

func TestParseRejectsUnsafeOrUnknownShortcuts(t *testing.T) {
	for _, input := range []string{"", "e", "Ctrl+Alt", "Ctrl+A+B", "Ctrl+Unknown", "Ctrl++E"} {
		if _, _, _, err := Parse(input); err == nil {
			t.Errorf("Parse(%q) 应返回错误", input)
		}
	}
}

func TestStartStopAlternateHotkey(t *testing.T) {
	modifiers, vk, _, err := Parse("Ctrl+Shift+F12")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Start(9173, modifiers, vk, func() {})
	if err != nil {
		t.Skipf("备用热键被其他程序占用，跳过实机注册: %v", err)
	}
	h.Stop()
}
