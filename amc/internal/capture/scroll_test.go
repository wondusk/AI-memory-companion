package capture

import (
	"testing"
	"unsafe"
)

// TestSendInputSize 锁定 INPUT 结构大小，防止再次引入多余填充导致 SendInput 失败。
func TestSendInputSize(t *testing.T) {
	var it inputItem
	if size := unsafe.Sizeof(it); size != 40 {
		t.Fatalf("inputItem 大小应为 40（x64 INPUT），实际 %d；多/少字节会让 SendInput 失败", size)
	}
	if off := unsafe.Offsetof(it.MI); off != 8 {
		t.Fatalf("MI 偏移应为 8，实际 %d", off)
	}
}
