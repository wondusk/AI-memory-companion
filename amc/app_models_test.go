package main

import (
	"testing"
)

func TestModelCenterReportsSpeechExtracting(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	app := NewApp()
	app.modelState = "extracting"

	var speech *ModelAsset
	for _, item := range app.ModelCenter() {
		if item.Kind == "speech" {
			item := item
			speech = &item
		}
	}
	if speech == nil {
		t.Fatal("speech asset missing")
	}
	if speech.State != "extracting" {
		t.Fatalf("expected extracting state, got %q", speech.State)
	}
	if speech.Ready {
		t.Fatal("speech should not be ready while extracting")
	}
}

func TestReadyState(t *testing.T) {
	if readyState(true) != "ready" || readyState(false) != "missing" {
		t.Fatal("unexpected readyState output")
	}
}
