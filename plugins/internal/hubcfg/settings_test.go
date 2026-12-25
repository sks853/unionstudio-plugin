package hubcfg

import (
	"os"
	"path/filepath"
	"testing"
)

func writeManifest(t *testing.T, cfgDir, id, body string) {
	t.Helper()
	dir := filepath.Join(cfgDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateTopLevelToken(t *testing.T) {
	ps := []Plugin{{ID: DefaultSource, Config: map[string]string{}}}
	MigrateTopLevelToken(ps, "  tk ")
	if ps[0].Config["token"] != "tk" {
		t.Fatalf("顶层令牌应写入默认来源: %+v", ps[0].Config)
	}
	// 已有 token 不覆盖；空令牌不动。
	ps[0].Config["token"] = "keep"
	MigrateTopLevelToken(ps, "new")
	if ps[0].Config["token"] != "keep" {
		t.Fatalf("已有令牌不应被覆盖: %+v", ps[0].Config)
	}
	MigrateTopLevelToken(ps, "")
}

func TestMigrateAllTokens(t *testing.T) {
	ps := []Plugin{{ID: "x", Token: "a"}}
	MigrateAllTokens(ps)
	if ps[0].Token != "" || ps[0].Config["token"] != "a" {
		t.Fatalf("条目旧令牌未迁移: %+v", ps[0])
	}
}

func TestAdoptPluginDirs(t *testing.T) {
	cfgDir := t.TempDir()
	writeManifest(t, cfgDir, "ms", `{"name":"魔塔","kind":"repo-source","entry":"ms.exe","timeout_sec":15}`)
	ps := []Plugin{{ID: "ms", Command: "old-command"}}
	if !AdoptPluginDirs(&ps, cfgDir) {
		t.Fatal("发现清单应当认领并报告变化")
	}
	p := ps[0]
	if p.Dir != "plugins/ms" || p.Entry != "ms.exe" || p.Command != "" ||
		p.Kind != "repo-source" || p.Name != "魔塔" || p.TimeoutSec != 15 {
		t.Fatalf("认领字段不对: %+v", p)
	}
	// 已有 Dir 或无 id 的不动；无清单的不变化。
	again := []Plugin{{ID: "ms", Dir: "plugins/ms"}}
	if AdoptPluginDirs(&again, cfgDir) {
		t.Fatal("已有 Dir 的条目不应重复认领")
	}
}

func TestNormalizeSelection(t *testing.T) {
	ps := []Plugin{
		{ID: "on", Command: "a"},
		{ID: "off", Command: "b", Disabled: true},
		{ID: "bad"}, // 无 dir/command，清洗丢弃
	}
	def := "off"
	NormalizeSelection(&ps, &def)
	if len(ps) != 2 {
		t.Fatalf("坏条目应被清洗，剩 2 条，实际 %d", len(ps))
	}
	if def != "" {
		t.Fatalf("默认指向停用来源应置空，实际 %q", def)
	}
	def = "on"
	NormalizeSelection(&ps, &def)
	if def != "on" {
		t.Fatalf("启用的默认来源应保留，实际 %q", def)
	}
}

func TestValidatePlugins(t *testing.T) {
	ok := []Plugin{{ID: "a-b_1", Dir: "plugins/a", TimeoutSec: 30}}
	if err := ValidatePlugins(ok); err != nil {
		t.Fatalf("合法条目不应报错: %v", err)
	}
	for _, bad := range []Plugin{
		{ID: "bad/id", Dir: "x", TimeoutSec: 30},
		{ID: "nopath", TimeoutSec: 30},
		{ID: "timeout", Dir: "x", TimeoutSec: 0},
	} {
		if err := ValidatePlugins([]Plugin{bad}); err == nil {
			t.Fatalf("非法条目应当报错: %+v", bad)
		}
	}
}

func TestSeedDefaultSourcePacked(t *testing.T) {
	cfgDir := t.TempDir()
	writeManifest(t, cfgDir, DefaultSource,
		`{"name":"魔塔社区","kind":"repo-source","entry":"ms.exe","timeout_sec":20}`)
	var ps []Plugin
	seeded := false
	def := ""
	if !SeedDefaultSource(&ps, &seeded, &def, cfgDir, "fallback.exe") {
		t.Fatal("首次应报告变化")
	}
	if !seeded || def != DefaultSource {
		t.Fatalf("标志与默认来源应置位: seeded=%v def=%q", seeded, def)
	}
	if len(ps) != 1 {
		t.Fatalf("应登记 1 条，实际 %+v", ps)
	}
	p := ps[0]
	if p.Dir != "plugins/"+DefaultSource || p.Entry != "ms.exe" || p.TimeoutSec != 20 || p.Kind != "repo-source" {
		t.Fatalf("打包来源字段不对: %+v", p)
	}
	// 只种一次：第二次直接无变化。
	if SeedDefaultSource(&ps, &seeded, &def, cfgDir, "x.exe") {
		t.Fatal("已种过不应再报告变化")
	}
	if len(ps) != 1 {
		t.Fatalf("不应重复登记: %+v", ps)
	}
}

func TestSeedDefaultSourceCommandFallback(t *testing.T) {
	cfgDir := t.TempDir() // 没有 plugins/modelscope 清单
	var ps []Plugin
	seeded := false
	def := "already" // 已有默认值不覆盖
	if !SeedDefaultSource(&ps, &seeded, &def, cfgDir, "unionstudio-hub-modelscope.exe") {
		t.Fatal("首次应报告变化")
	}
	if ps[0].Command != "unionstudio-hub-modelscope.exe" || ps[0].Dir != "" {
		t.Fatalf("无包时应退回命令形态: %+v", ps[0])
	}
	if def != "already" {
		t.Fatalf("已有默认来源不应被覆盖: %q", def)
	}
}

func TestSeedContainerPackedAndMissing(t *testing.T) {
	cfgDir := t.TempDir()
	writeManifest(t, cfgDir, DefaultContainerID,
		`{"name":"模型仓库","kind":"repo-container"}`)
	var ps []Plugin
	core := false
	if !SeedContainer(&ps, &core, cfgDir) || len(ps) != 1 {
		t.Fatalf("有包时应登记容器: %+v", ps)
	}
	if ps[0].Kind != KindContainer || ps[0].Dir != "plugins/"+DefaultContainerID || ps[0].Entry != "" {
		t.Fatalf("容器条目不对: %+v", ps[0])
	}
	if SeedContainer(&ps, &core, cfgDir) {
		t.Fatal("第二次不应有变化")
	}

	// 缺包：置标志但不登记。
	missing := t.TempDir()
	var ps2 []Plugin
	core2 := false
	if !SeedContainer(&ps2, &core2, missing) || len(ps2) != 0 || !core2 {
		t.Fatalf("缺包应只置标志不登记: plugins=%+v core=%v", ps2, core2)
	}
}
