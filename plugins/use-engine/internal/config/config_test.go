package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Load 是按字段搬运的，漏一个字段就会「写进去了、读回来是零值」。
// 这里守一次往返：种子标记、插件角色都要能原样读回来。
func TestLoadKeepsSeedFlagsAndKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	in := Default()
	in.HubSeeded = true
	in.HubCoreSeeded = true
	in.HubPlugins = []HubPlugin{{ID: "hub", Name: "模型仓库", Kind: kindRepoContainer, Dir: "plugins/hub"}}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HubSeeded || !got.HubCoreSeeded {
		t.Fatalf("种子标记没有读回来：%+v", got)
	}
	if len(got.HubPlugins) != 1 || got.HubPlugins[0].Kind != kindRepoContainer {
		t.Fatalf("插件角色没有读回来：%+v", got.HubPlugins)
	}
}

// 默认容器沿用「只种一次」：装了就没有第二份，删掉了也不会自己回来。
func TestSeedContainer(t *testing.T) {
	cfgDir := t.TempDir()
	dir := filepath.Join(cfgDir, "plugins", "hub")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"hub","name":"模型仓库","version":"1.0.0","kind":"repo-container","ui":{"layout":"hub"}}`
	if err := os.WriteFile(filepath.Join(dir, manifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	var c Config
	if !SeedContainer(&c, cfgDir) {
		t.Fatal("首次运行应当登记容器")
	}
	if len(c.HubPlugins) != 1 {
		t.Fatalf("应当写一条插件条目，实际 %+v", c.HubPlugins)
	}
	p := c.HubPlugins[0]
	if p.ID != DefaultContainerID || p.Kind != kindRepoContainer || p.Dir != "plugins/hub" || p.Entry != "" {
		t.Fatalf("容器条目不对：%+v", p)
	}
	if p.Name != "模型仓库" {
		t.Fatalf("名字应当取清单里的，实际 %q", p.Name)
	}
	// 已有条目时不重复添加；标记已经置位，第二次不会再报「有变化」。
	if SeedContainer(&c, cfgDir) {
		t.Fatal("已经种过一次，第二次不该再报配置有变化")
	}
	if len(c.HubPlugins) != 1 {
		t.Fatalf("不该重复登记，实际 %+v", c.HubPlugins)
	}
}

// 用户删掉容器之后重启：标记已经在，不能再回来。
func TestSeedContainerOnlyOnce(t *testing.T) {
	cfgDir := t.TempDir()
	dir := filepath.Join(cfgDir, "plugins", "hub")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), []byte(`{"id":"hub","name":"模型仓库","kind":"repo-container"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c := Config{HubCoreSeeded: true}
	if SeedContainer(&c, cfgDir) {
		t.Fatal("已经种过一次就不该再动配置")
	}
	if len(c.HubPlugins) != 0 {
		t.Fatalf("不该登记任何条目，实际 %+v", c.HubPlugins)
	}
}

// 包里没有清单（比如只拷了一个 exe）：不登记，宁可没有这一页，
// 也不要留一个指向空目录的条目。
func TestSeedContainerWithoutPack(t *testing.T) {
	cfgDir := t.TempDir()
	var c Config
	if !SeedContainer(&c, cfgDir) {
		t.Fatal("首次运行应当报告标记置位")
	}
	if len(c.HubPlugins) != 0 {
		t.Fatalf("没有包时不该登记，实际 %+v", c.HubPlugins)
	}
	if !c.HubCoreSeeded {
		t.Fatal("标记应当置位，避免每次启动重试")
	}
}
