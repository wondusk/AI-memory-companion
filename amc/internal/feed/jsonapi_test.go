package feed

import (
	"encoding/json"
	"testing"
	"time"
)

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("测试 JSON 非法: %v", err)
	}
	return v
}

func TestMapJSONSinglePoetry(t *testing.T) {
	root := mustJSON(t, `{"status":"success","data":{"id":"abc","content":"床前明月光",
		"origin":{"title":"静夜思","author":"李白","dynasty":"唐"}}}`)
	items, err := mapJSON(jsonSpecs["poetry"], root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应得到 1 条，实际 %d", len(items))
	}
	if items[0].Title != "静夜思" || items[0].Body != "床前明月光" || items[0].Author != "李白" {
		t.Fatalf("字段映射错误: %+v", items[0])
	}
}

func TestMapJSONTitleList(t *testing.T) {
	root := mustJSON(t, `{"data":{"date":"2026-12-02","news":["要闻一","要闻二"],"tip":"微语","lunar_date":"十月廿三"}}`)
	items, err := mapJSON(jsonSpecs["daily60s"], root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("应展开 2 条，实际 %d", len(items))
	}
	if items[0].Title != "要闻一" || items[0].URL != "https://60s.viki.moe/" {
		t.Fatalf("展开结果错误: %+v", items[0])
	}
	if items[0].PublishedAt.Format("2006-01-02") != "2026-12-02" {
		t.Fatalf("日期未取到: %v", items[0].PublishedAt)
	}
}

func TestMapJSONItemsWithYear(t *testing.T) {
	root := mustJSON(t, `{"data":{"items":[
		{"title":"某事件","year":"1908","description":"描述","link":"https://example.com/e"},
		{"title":"另一事件","year":"1999","description":"描述二"}]}}`)
	items, err := mapJSON(jsonSpecs["history"], root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(items))
	}
	if items[0].URL != "https://example.com/e" {
		t.Fatalf("链接未映射: %+v", items[0])
	}
	if items[0].PublishedAt.Year() != time.Now().Year() {
		t.Fatalf("纯年份应落到今天，实际 %v", items[0].PublishedAt)
	}
}

func TestMapJSONMissingItems(t *testing.T) {
	root := mustJSON(t, `{"images":null}`)
	if _, err := mapJSON(jsonSpecs["bingwallpaper"], root, time.Now()); err == nil {
		t.Fatal("缺少条目数组时应报错")
	}
}

func TestJsonPathArrayIndex(t *testing.T) {
	root := mustJSON(t, `{"a":{"b":[{"c":"命中"}]}}`)
	if got := jsonPath(root, "a.b.0.c"); got != "命中" {
		t.Fatalf("数组下标取值错误: %v", got)
	}
	if got := jsonPath(root, "a.b.9.c"); got != nil {
		t.Fatalf("越界应返回 nil: %v", got)
	}
}

func TestFillRoute(t *testing.T) {
	got, missing := FillRoute("/bilibili/user/video/:uid", map[string]string{"uid": "2267573"})
	if got != "/bilibili/user/video/2267573" || len(missing) != 0 {
		t.Fatalf("填充失败: %q %v", got, missing)
	}
	got, missing = FillRoute("/bilibili/user/video/:uid", nil)
	if got != "/bilibili/user/video/:uid" || len(missing) != 1 || missing[0] != "uid" {
		t.Fatalf("缺参处理错误: %q %v", got, missing)
	}
	if _, missing := FillRoute("/zhihu/hot", nil); len(missing) != 0 {
		t.Fatalf("无占位符不应报缺参: %v", missing)
	}
}
