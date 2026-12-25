package server

import (
	"os"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/use-engine/internal/config"
)

// writePack 在 cfgDir/plugins/<id>/ 里放一份清单。
func writePack(t *testing.T, cfgDir, id, body string) {
	t.Helper()
	dir := filepath.Join(cfgDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, hub.ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildSources 要把容器和来源分开：容器只读清单、不起进程，
// 来源带上 container / kind / ui_mode，界面据此决定渲染到哪一页。
func TestBuildSourcesSplitsContainers(t *testing.T) {
	cfgDir := t.TempDir()
	writePack(t, cfgDir, "hub", `{"id":"hub","name":"模型仓库","version":"1.0.0","kind":"repo-container","ui":{"layout":"hub"}}`)
	// 来源的 entry 指向不存在的文件：探测会立刻失败，正好用来验证
	// 「加载失败的来源仍然留在列表里」。
	writePack(t, cfgDir, "src", `{"id":"src","name":"某来源","kind":"repo-source","entry":"nope.exe"}`)

	cfg := config.Config{HubPlugins: []config.HubPlugin{
		{ID: "hub", Name: "模型仓库", Kind: "repo-container", Dir: "plugins/hub"},
		{ID: "src", Name: "某来源", Kind: "repo-source", Dir: "plugins/src", Entry: "nope.exe"},
	}}
	srcs, containers := hub.BuildSources(cfg.HubPlugins, cfgDir, hub.NewDownloads(1))

	if len(containers) != 1 {
		t.Fatalf("应当识别出 1 个容器，实际 %d：%+v", len(containers), containers)
	}
	c := containers[0]
	if c.ID != "hub" || !c.Loaded || c.Layout != "hub" || c.Name != "模型仓库" {
		t.Fatalf("容器描述不对：%+v", c)
	}
	// 容器不能出现在来源里：它没有进程，检索会全部失败。
	for _, s := range srcs {
		if s.ID() == "hub" {
			t.Fatalf("容器被当成了来源")
		}
	}
	if len(srcs) != 1 {
		t.Fatalf("应当有 1 个来源，实际 %d", len(srcs))
	}
	info := srcs[0].(interface{ Info() hub.SourceInfo }).Info()
	if info.Kind != hub.KindRepoSource || info.Container != "hub" || info.UIMode != hub.UIModeDeclarative {
		t.Fatalf("来源元数据不对：%+v", info)
	}
	if info.Enabled {
		t.Fatalf("exec 不存在，来源不该是已加载状态")
	}
	if info.Error == "" {
		t.Fatalf("加载失败的来源要带原因")
	}
}

// 容器目录被删掉之后：配置里还记着它是容器，界面上应当是「容器没加载」，
// 而不是凭空多出一个加载失败的来源。
func TestBuildSourcesKeepsBrokenContainer(t *testing.T) {
	cfgDir := t.TempDir()
	cfg := config.Config{HubPlugins: []config.HubPlugin{
		{ID: "hub", Name: "模型仓库", Kind: "repo-container", Dir: "plugins/hub"},
	}}
	srcs, containers := hub.BuildSources(cfg.HubPlugins, cfgDir, hub.NewDownloads(1))
	if len(srcs) != 0 {
		t.Fatalf("不该有来源，实际 %d", len(srcs))
	}
	if len(containers) != 1 || containers[0].Loaded || containers[0].Error == "" {
		t.Fatalf("应当报「容器没加载」并带原因，实际 %+v", containers)
	}
}

// 停用的容器：留在列表里（用户要知道它还在），但没有加载、也不算错误。
func TestBuildSourcesDisabledContainer(t *testing.T) {
	cfgDir := t.TempDir()
	writePack(t, cfgDir, "hub", `{"id":"hub","name":"模型仓库","kind":"repo-container","ui":{"layout":"hub"}}`)
	cfg := config.Config{HubPlugins: []config.HubPlugin{
		{ID: "hub", Name: "模型仓库", Kind: "repo-container", Dir: "plugins/hub", Disabled: true},
	}}
	_, containers := hub.BuildSources(cfg.HubPlugins, cfgDir, hub.NewDownloads(1))
	if len(containers) != 1 {
		t.Fatalf("停用的容器也要在列表里，实际 %+v", containers)
	}
	if containers[0].Loaded || containers[0].Error != "" {
		t.Fatalf("停用应当是「没加载、无错误」，实际 %+v", containers[0])
	}
}

// 注册表里默认来源不能是容器：容器没有检索能力，指到它等于没有默认来源。
func TestRegistryDefaultSkipsContainer(t *testing.T) {
	reg := hub.NewRegistry()
	srcs, containers := hub.BuildSources([]config.HubPlugin{
		{ID: "hub", Name: "模型仓库", Kind: "repo-container", Dir: "plugins/hub"},
	}, t.TempDir(), hub.NewDownloads(1))
	reg.Replace(srcs, containers, "hub")
	if got := reg.DefaultID(); got != "" {
		t.Fatalf("没有来源时默认来源应当为空，实际 %q", got)
	}
	if len(reg.Containers()) != 1 {
		t.Fatalf("容器应当被保留，实际 %+v", reg.Containers())
	}
}
