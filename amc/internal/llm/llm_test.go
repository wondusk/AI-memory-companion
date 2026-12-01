package llm

import (
	"bytes"
	"testing"
)

func TestParseJSONPlain(t *testing.T) {
	v, err := ParseJSON(`{"a":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := v.(map[string]any); !ok || m["a"] != float64(1) {
		t.Fatalf("解析结果错误: %#v", v)
	}
}

func TestParseJSONFence(t *testing.T) {
	text := "好的，结果如下：\n```json\n{\"cards\": []}\n```\n以上。"
	v, err := ParseJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(map[string]any); !ok {
		t.Fatalf("代码块解析失败: %#v", v)
	}
}

func TestParseJSONNested(t *testing.T) {
	text := `prefix {"summary":"a","parts":[{"type":"fact","content":"b"}]} suffix`
	v, err := ParseJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if m["summary"] != "a" {
		t.Fatalf("嵌套解析错误: %#v", m)
	}
}
func TestReadResponseRejectsOversize(t *testing.T) {
	big := make([]byte, maxResponseBytes+1)
	if _, err := readResponse(bytes.NewReader(big)); err == nil {
		t.Fatal("超大响应应当报错")
	}
	if _, err := readResponse(bytes.NewReader([]byte("{}"))); err != nil {
		t.Fatalf("正常响应不应报错: %v", err)
	}
}
