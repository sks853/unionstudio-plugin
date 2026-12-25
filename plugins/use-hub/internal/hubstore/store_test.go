package hubstore

import (
	"os"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hubcfg"
)

func TestLoadMissingReturnsEmpty(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("文件不存在不应报错: %v", err)
	}
	if s.Plugins == nil {
		t.Fatal("Plugins 应初始化为非 nil 切片")
	}
	if s.Default != "" || s.Seeded || s.CoreSeeded {
		t.Fatalf("空设置零值不对: %+v", s)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := &Settings{
		Default: "modelscope",
		Plugins: []hubcfg.Plugin{
			{ID: "hub", Kind: hubcfg.KindContainer, Dir: "plugins/hub", TimeoutSec: 30},
			{ID: "modelscope", Command: "ms.exe", TimeoutSec: 30},
		},
		Seeded:     true,
		CoreSeeded: true,
	}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Fatalf("配置文件未落盘: %v", err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Default != "modelscope" || !got.Seeded || !got.CoreSeeded || len(got.Plugins) != 2 {
		t.Fatalf("往返字段丢失: %+v", got)
	}
	if got.Plugins[0].Kind != hubcfg.KindContainer {
		t.Fatalf("容器角色丢失: %+v", got.Plugins[0])
	}
}

func TestSeedDefaultSourceCommandFallbackOnce(t *testing.T) {
	dir := t.TempDir() // 没有随包清单：退回命令形态
	s, _ := Load(dir)
	if !s.Seed(dir, DefaultSourceExe) {
		t.Fatal("首次种子应报告变化")
	}
	if !s.Seeded || s.Default != hubcfg.DefaultSource {
		t.Fatalf("种子标志/默认来源不对: seeded=%v default=%q", s.Seeded, s.Default)
	}
	if len(s.Plugins) != 1 || s.Plugins[0].Command != DefaultSourceExe || s.Plugins[0].Dir != "" {
		t.Fatalf("缺包时应登记命令形态来源: %+v", s.Plugins)
	}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	// 重新加载后再种：标志已持久化，不能重复添加。
	reloaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Seed(dir, DefaultSourceExe) {
		t.Fatal("已种过不应再报告变化")
	}
	if len(reloaded.Plugins) != 1 {
		t.Fatalf("不应重复登记: %+v", reloaded.Plugins)
	}
}

func TestSeedContainerFromPack(t *testing.T) {
	dir := t.TempDir()
	pack := filepath.Join(dir, "plugins", hubcfg.DefaultContainerID)
	if err := os.MkdirAll(pack, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"模型仓库","kind":"repo-container"}`
	if err := os.WriteFile(filepath.Join(pack, hubcfg.ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := Load(dir)
	if !s.Seed(dir, DefaultSourceExe) {
		t.Fatal("首次种子应报告变化")
	}
	var foundContainer bool
	for _, p := range s.Plugins {
		if p.ID == hubcfg.DefaultContainerID {
			foundContainer = true
			if p.Kind != hubcfg.KindContainer || p.Dir != "plugins/"+hubcfg.DefaultContainerID || p.Entry != "" {
				t.Fatalf("容器条目不对: %+v", p)
			}
		}
	}
	if !foundContainer {
		t.Fatalf("应登记容器: %+v", s.Plugins)
	}
}

func TestLoadNormalizesMissingDefault(t *testing.T) {
	dir := t.TempDir()
	raw := `{"hub_default":"ghost","hub_plugins":[{"id":"on","command":"a.exe","timeout_sec":30}]}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Default != "" {
		t.Fatalf("指向不存在来源的默认值应被置空，实际 %q", s.Default)
	}
}

func TestLoadMigratesLegacyToken(t *testing.T) {
	dir := t.TempDir()
	raw := `{"modelscope_token":"tk","hub_plugins":[{"id":"modelscope","command":"a.exe","timeout_sec":30}]}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.LegacyToken != "" {
		t.Fatal("迁移后内存中的旧顶层字段应清空")
	}
	if got := s.Plugins[0].Config["token"]; got != "tk" {
		t.Fatalf("令牌应迁入来源配置，实际 %q", got)
	}
}
