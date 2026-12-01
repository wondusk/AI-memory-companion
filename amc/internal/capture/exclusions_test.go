package capture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddRemoveExclusionPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screen_exclusions.json")

	rules, err := AddExclusion(path, "process", "chrome")
	if err != nil {
		t.Fatalf("AddExclusion: %v", err)
	}
	if len(rules.Processes) != 1 || rules.Processes[0] != "chrome" {
		t.Fatalf("进程规则未写入: %+v", rules)
	}
	if _, err := AddExclusion(path, "title", "银行"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddExclusion(path, "process", "chrome"); err != nil { // 去重
		t.Fatal(err)
	}

	got := CustomExclusions(path)
	if len(got.Processes) != 1 || len(got.TitleKeywords) != 1 {
		t.Fatalf("自定义规则异常: %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("配置文件应存在: %v", err)
	}

	got, err = RemoveExclusion(path, "process", "chrome")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Processes) != 0 || len(got.TitleKeywords) != 1 {
		t.Fatalf("删除后规则异常: %+v", got)
	}
	// 加载后的整体规则必须包含默认值
	merged := LoadExclusions(path, nil, nil)
	if len(merged.TitleKeywords) <= len(got.TitleKeywords) {
		t.Fatalf("合并后应包含默认标题规则: %+v", merged)
	}
}

func TestDefaultExclusionsNonEmpty(t *testing.T) {
	d := DefaultExclusions()
	if len(d.TitleKeywords) == 0 || len(d.Processes) == 0 {
		t.Fatalf("默认规则不应为空: %+v", d)
	}
}
