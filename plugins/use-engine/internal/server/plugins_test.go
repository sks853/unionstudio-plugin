package server

import "testing"

// hasCap 判断「插件声明过这个动作没有」。大小写和首尾空白不该改变结论：
// 插件侧按小写去空白比对，平台这边必须一致，否则同一个动作会被一边放行、一边拒绝。
func TestHasCapNormalizesName(t *testing.T) {
	caps := []string{"search", " Bulk ", "Files"}
	cases := []struct {
		op   string
		want bool
	}{
		{"bulk", true},
		{"BULK", true},
		{" bulk", true},
		{"files", true},
		{"search", true},
		{"resolve", false},
		{"", false},
	}
	for _, c := range cases {
		if got := hasCap(caps, c.op); got != c.want {
			t.Errorf("hasCap(%q) = %v, want %v", c.op, got, c.want)
		}
	}
	if hasCap(nil, "bulk") {
		t.Error("没有能力清单时不该放行任何动作")
	}
}
