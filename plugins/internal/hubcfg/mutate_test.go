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

func TestUpsertPluginPreservesUserState(t *testing.T) {
	ps := []Plugin{{
		ID: "ms", Name: "旧名", Kind: "repo-source", Dir: "plugins/ms",
		Config:   map[string]string{"token": "keep"},
		Disabled: true,
	}}
	replaced := UpsertPlugin(&ps, Plugin{
		ID: "ms", Name: "新名", Kind: "repo-source", Dir: "plugins/ms2",
		Entry: "ms.exe", TimeoutSec: 20,
	})
	if !replaced || len(ps) != 1 {
		t.Fatalf("应原地升级而非追加: replaced=%v len=%d", replaced, len(ps))
	}
	p := ps[0]
	if p.Name != "新名" || p.Dir != "plugins/ms2" || p.Entry != "ms.exe" || p.TimeoutSec != 20 {
		t.Fatalf("包元数据应更新: %+v", p)
	}
	if p.Config["token"] != "keep" || !p.Disabled {
		t.Fatalf("用户令牌与停用状态应保留: %+v", p)
	}

	// 不存在则追加。
	if UpsertPlugin(&ps, Plugin{ID: "new", Command: "x"}) {
		t.Fatal("新条目应返回 false")
	}
	if len(ps) != 2 || ps[1].Config == nil {
		t.Fatalf("应追加并初始化配置 map: %+v", ps)
	}
}
