package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveSettingsRoundTrip(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	app := &App{}
	in := Settings{Theme: "dark", NightlyTime: "21:30", PetX: 12, PetY: 34, TodoNotify: true}
	out, err := app.SaveSettings(in)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if out.Theme != "dark" || out.NightlyTime != "21:30" || out.PetX != 12 || out.PetY != 34 {
		t.Fatalf("设置没有正确落盘: %+v", out)
	}
	got := app.GetSettings()
	if got.Theme != out.Theme || got.NightlyTime != out.NightlyTime || got.PetX != out.PetX || got.PetY != out.PetY {
		t.Fatalf("重读设置不一致: %+v != %+v", got, out)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("AMC_HOME"), "data", "settings.json")); err != nil {
		t.Fatalf("settings.json 不存在: %v", err)
	}
}

func TestSaveSettingsRejectsUnknownTheme(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	app := &App{}
	out, err := app.SaveSettings(Settings{Theme: "neon"})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if out.Theme != "system" {
		t.Fatalf("未知主题应回落 system，得到 %q", out.Theme)
	}
}

func TestSaveSettingsValidatesHotkey(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	app := &App{}
	out, err := app.SaveSettings(Settings{Hotkey: "shift+ctrl+f12"})
	if err != nil {
		t.Fatalf("合法热键保存失败: %v", err)
	}
	if out.Hotkey != "Ctrl+Shift+F12" {
		t.Fatalf("热键应规范化，实际 %q", out.Hotkey)
	}
	if _, err := app.SaveSettings(Settings{Hotkey: "Ctrl+A+B"}); err == nil {
		t.Fatal("多个普通按键应拒绝保存")
	}
	if got := app.GetSettings().Hotkey; got != "Ctrl+Shift+F12" {
		t.Fatalf("非法保存不能覆盖原热键，实际 %q", got)
	}
}

func TestSettingsNormalizeInvalidTimes(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	app := &App{}
	out, err := app.SaveSettings(Settings{
		NightlyTime: "25:80", ReminderMorning: "早上九点", ReminderEvening: "",
		FeedBriefTime: "7:05", ChatAutoTime: "23:59:99",
	})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if out.NightlyTime != "22:00" || out.ReminderMorning != "09:00" || out.ReminderEvening != "20:00" {
		t.Fatalf("非法提醒时间应回落到安全默认值: %+v", out)
	}
	if out.FeedBriefTime != "07:05" || out.ChatAutoTime != "09:00" {
		t.Fatalf("定时时间应规范化，实际 Feed=%q Chat=%q", out.FeedBriefTime, out.ChatAutoTime)
	}
	got := app.GetSettings()
	if got.FeedBriefTime != "07:05" || got.NightlyTime != "22:00" {
		t.Fatalf("规范化后的时间应一致落盘: %+v", got)
	}
}

func TestLoadSettingsNormalizesCorruptFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	dir := filepath.Join(home, "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"nightly_time":"bad","feed_brief_time":"24:00","chat_auto_time":"6:07","hotkey":"bad"}`)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	got := (&App{}).GetSettings()
	if got.NightlyTime != "22:00" || got.FeedBriefTime != "08:30" || got.ChatAutoTime != "06:07" || got.Hotkey != "Ctrl+Alt+E" {
		t.Fatalf("损坏设置未按字段恢复: %+v", got)
	}
}
