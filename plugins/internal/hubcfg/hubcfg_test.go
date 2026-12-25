package hubcfg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanPlugins(t *testing.T) {
	got := CleanPlugins([]Plugin{
		{ID: "ok-dir", Dir: "plugins/a"},
		{ID: "ok-cmd", Command: "a.exe", TimeoutSec: 99999},
		{ID: "bad-no-source"},
		{ID: "ok-dir", Dir: "plugins/dup"}, // 重复 id 丢弃
		{ID: "  ", Command: "x"},           // 空 id 丢弃
	})
	if len(got) != 2 {
		t.Fatalf("应保留 2 条，实际 %d: %+v", len(got), got)
	}
	if got[0].TimeoutSec != DefaultPluginTimeout {
		t.Fatalf("缺省超时 = %d, want %d", got[0].TimeoutSec, DefaultPluginTimeout)
	}
	if got[1].TimeoutSec != 600 {
		t.Fatalf("超大超时应截到 600，实际 %d", got[1].TimeoutSec)
	}
}

func TestCleanPluginsFiltersEnv(t *testing.T) {
	got := CleanPlugins([]Plugin{{
		ID: "p", Command: "x",
		Env: map[string]string{"GOOD": "1", "BAD=KEY": "2", "": "3"},
	}})
	if len(got) != 1 {
		t.Fatalf("条目应保留: %+v", got)
	}
	if _, ok := got[0].Env["GOOD"]; !ok {
		t.Fatalf("合法环境变量被误删: %+v", got[0].Env)
	}
	if len(got[0].Env) != 1 {
		t.Fatalf("非法环境变量键应被过滤，实际 %+v", got[0].Env)
	}
}

func TestHasIDAndEnabled(t *testing.T) {
	list := []Plugin{{ID: "on"}, {ID: "off", Disabled: true}}
	if !HasID(list, "off") {
		t.Fatal("HasID 不应受停用影响")
	}
	if HasEnabled(list, "off") {
		t.Fatal("停用条目不算 enabled")
	}
	if !HasEnabled(list, "on") {
		t.Fatal("启用条目应算 enabled")
	}
	if HasEnabled(list, "missing") {
		t.Fatal("不存在的 id 不应算 enabled")
	}
}

func TestMigrateLegacyToken(t *testing.T) {
	p := &Plugin{Token: "secret"}
	MigrateLegacyToken(p)
	if p.Token != "" || p.Config["token"] != "secret" {
		t.Fatalf("令牌未正确迁移: %+v", p)
	}
	// 已有 config.token 时不覆盖。
	p2 := &Plugin{Token: "old", Config: map[string]string{"token": "new"}}
	MigrateLegacyToken(p2)
	if p2.Config["token"] != "new" || p2.Token != "" {
		t.Fatalf("已有令牌不应被覆盖: %+v", p2)
	}
}

func TestValidID(t *testing.T) {
	for _, ok := range []string{"modelscope", "hub_1", "a-b-C"} {
		if !ValidID(ok) {
			t.Fatalf("%q 应合法", ok)
		}
	}
	for _, bad := range []string{"", "a/b", "a b", "中文", "a.b"} {
		if ValidID(bad) {
			t.Fatalf("%q 不应合法", bad)
		}
	}
}

func TestReadManifestLite(t *testing.T) {
	dir := t.TempDir()
	body := `{"name":"魔塔","kind":"repo-source","entry":"ms.exe","timeout_sec":12}`
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m := ReadManifestLite(dir)
	if m.Name != "魔塔" || m.Kind != "repo-source" || m.Entry != "ms.exe" || m.TimeoutSec != 12 {
		t.Fatalf("清单字段解析错误: %+v", m)
	}
	// 缺失目录返回零值而不是 panic。
	if got := ReadManifestLite(filepath.Join(t.TempDir(), "missing")); got.Name != "" {
		t.Fatalf("缺失清单应返回零值: %+v", got)
	}
}
