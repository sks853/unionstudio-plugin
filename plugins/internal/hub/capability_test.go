package hub

import "testing"

func TestHasCapabilityNormalizesName(t *testing.T) {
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
		if got := HasCapability(caps, c.op); got != c.want {
			t.Errorf("HasCapability(%q) = %v, want %v", c.op, got, c.want)
		}
	}
	if HasCapability(nil, "bulk") {
		t.Error("没有能力清单时不该放行任何自定义动作")
	}
}
