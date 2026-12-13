package privacy

import (
	"strings"
	"testing"
)

// 动态验证 M-4 增强：护照号、IPv4 现已被脱敏。
func TestSecDyn_RedactCatchesPassportIPv4(t *testing.T) {
	in := "IP 192.168.1.10，护照 E12345678，手机 13800138000"
	out, _ := Mask(in, nil, nil)
	t.Logf("输入: %s", in)
	t.Logf("Mask: %s", out)
	for _, s := range []string{"192.168.1.10", "E12345678", "13800138000"} {
		if strings.Contains(out, s) {
			t.Errorf("未脱敏：%s", s)
		}
	}
}
