package privacy_test

import (
	"reflect"
	"sort"
	"testing"

	"amc/internal/privacy"
)

func TestPlaceholdersExtractsUnique(t *testing.T) {
	got := privacy.Placeholders("联系 [人物1] 或 [人物1]，电话 [手机2]，无占位符文本")
	sort.Strings(got)
	want := []string{"[人物1]", "[手机2]"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("期望 %v，实际 %v", want, got)
	}
	if len(privacy.Placeholders("没有占位符")) != 0 {
		t.Fatalf("无占位符时应返回空")
	}
}
