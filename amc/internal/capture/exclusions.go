package capture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"amc/internal/config"
)

// ExclusionsPath 返回用户自定义排除规则的文件路径。
func ExclusionsPath() string {
	return filepath.Join(config.RootDir(), "data", "screen_exclusions.json")
}

// DefaultExclusions 返回内置默认规则（只读，用于界面展示）。
func DefaultExclusions() ExclusionRules {
	return ExclusionRules{
		TitleKeywords: append([]string{}, defaultTitleKeywords...),
		Processes:     append([]string{}, defaultProcesses...),
	}
}

// CustomExclusions 只读取用户自定义规则（不含默认规则）。
func CustomExclusions(path string) ExclusionRules {
	if strings.TrimSpace(path) == "" {
		path = ExclusionsPath()
	}
	var rules ExclusionRules
	data, err := os.ReadFile(path)
	if err != nil {
		return rules
	}
	_ = json.Unmarshal(data, &rules)
	rules.TitleKeywords = dedupe(rules.TitleKeywords)
	rules.Processes = dedupe(rules.Processes)
	sort.Strings(rules.TitleKeywords)
	sort.Strings(rules.Processes)
	return rules
}

// SaveCustomExclusions 写回用户自定义规则。
func SaveCustomExclusions(path string, rules ExclusionRules) error {
	if strings.TrimSpace(path) == "" {
		path = ExclusionsPath()
	}
	rules.TitleKeywords = dedupe(rules.TitleKeywords)
	rules.Processes = dedupe(rules.Processes)
	sort.Strings(rules.TitleKeywords)
	sort.Strings(rules.Processes)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// AddExclusion 添加一条排除规则；kind 为 title（窗口标题）或 process（进程名）。
func AddExclusion(path, kind, value string) (ExclusionRules, error) {
	value = strings.TrimSpace(value)
	rules := CustomExclusions(path)
	if value != "" {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "title", "标题":
			rules.TitleKeywords = append(rules.TitleKeywords, value)
		case "process", "进程":
			rules.Processes = append(rules.Processes, value)
		}
	}
	return rules, SaveCustomExclusions(path, rules)
}

// RemoveExclusion 删除一条排除规则。
func RemoveExclusion(path, kind, value string) (ExclusionRules, error) {
	value = strings.TrimSpace(value)
	rules := CustomExclusions(path)
	filter := func(items []string) []string {
		out := items[:0]
		for _, item := range items {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				continue
			}
			out = append(out, item)
		}
		return out
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "title", "标题":
		rules.TitleKeywords = filter(rules.TitleKeywords)
	case "process", "进程":
		rules.Processes = filter(rules.Processes)
	default:
		rules.TitleKeywords = filter(rules.TitleKeywords)
		rules.Processes = filter(rules.Processes)
	}
	return rules, SaveCustomExclusions(path, rules)
}
