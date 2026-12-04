package qqdb

import "testing"

// encodeProtoField 手工构造一小段 protobuf：field 号 + length-delimited 载荷。
func encodeProtoField(field int, payload []byte) []byte {
	var out []byte
	key := uint64(field)<<3 | 2
	for key >= 0x80 {
		out = append(out, byte(key)|0x80)
		key >>= 7
	}
	out = append(out, byte(key))
	l := uint64(len(payload))
	for l >= 0x80 {
		out = append(out, byte(l)|0x80)
		l >>= 7
	}
	out = append(out, byte(l))
	return append(out, payload...)
}

// TestGuessMediaFileName 验证文件消息能提取文件名。
func TestGuessMediaFileName(t *testing.T) {
	inner := encodeProtoField(43002, []byte("季度报告.docx"))
	outer := append(encodeProtoField(45402, []byte{}), encodeProtoField(43000, inner)...)
	if got := guessMedia(parseProto(outer)); got != "文件: 季度报告.docx" {
		t.Fatalf("文件名应被提取，实际 %q", got)
	}
	if got := guessMedia(parseProto(encodeProtoField(45402, []byte{}))); got != "[文件]" {
		t.Fatalf("无文件名应回退占位，实际 %q", got)
	}
	if got := guessMedia(parseProto(encodeProtoField(45416, []byte{}))); got != "[图片]" {
		t.Fatalf("图片占位不符，实际 %q", got)
	}
}
