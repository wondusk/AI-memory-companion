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
