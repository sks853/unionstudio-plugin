package hubcfg

import "testing"

func TestMergeConfigKeepsSecretOnBlankOrMask(t *testing.T) {
	existing := map[string]string{"token": "real", "endpoint": "a"}
	got := MergeConfig(existing, map[string]string{
		"TOKEN":    "***last4", // 打码回传：跳过，保留原值
		"endpoint": "",         // 留空：跳过
		"new_key":  "x",        // 新增（键被小写化）
		"  ":       "ignored",  // 空键忽略
	})
	if got["token"] != "real" {
		t.Fatalf("打码/空值不应覆盖原令牌: %+v", got)
	}
	if got["endpoint"] != "a" {
		t.Fatalf("空值不应清空已有项: %+v", got)
	}
	if got["new_key"] != "x" {
		t.Fatalf("新键应写入: %+v", got)
	}
	// 不修改入参。
	if _, ok := existing["new_key"]; ok {
		t.Fatal("MergeConfig 不应修改原 map")
	}
}

func TestMergeConfigOverwritesWithRealValue(t *testing.T) {
	got := MergeConfig(map[string]string{"token": "old"}, map[string]string{"token": "new"})
	if got["token"] != "new" {
		t.Fatalf("真实新值应覆盖: %+v", got)
	}
}

func TestSetDisabled(t *testing.T) {
	ps := []Plugin{{ID: "a"}, {ID: "b"}}
	if !SetDisabled(&ps, "b", true) {
		t.Fatal("存在的 id 应返回 true")
	}
	if !ps[1].Disabled || ps[0].Disabled {
		t.Fatalf("只应改目标条目: %+v", ps)
	}
	if SetDisabled(&ps, "missing", true) {
		t.Fatal("不存在的 id 应返回 false")
	}
}

func TestRemovePlugin(t *testing.T) {
	ps := []Plugin{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	removed, ok := RemovePlugin(&ps, "b")
	if !ok || removed.ID != "b" {
		t.Fatalf("应返回被删条目: %+v %v", removed, ok)
	}
	if len(ps) != 2 || ps[0].ID != "a" || ps[1].ID != "c" {
		t.Fatalf("删除后顺序/内容不对: %+v", ps)
	}
	if _, ok := RemovePlugin(&ps, "b"); ok {
		t.Fatal("重复删除应返回 false")
	}
}
