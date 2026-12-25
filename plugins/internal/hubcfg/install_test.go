package hubcfg

import "testing"

func TestApplyInstallUpgradePreservesUserState(t *testing.T) {
	ps := []Plugin{{
		ID: "ms", Name: "旧名", Kind: KindSource, Dir: "plugins/old",
		Entry: "old.exe", Command: "legacy-cmd --x", Args: []string{"--keep-arg"},
		TimeoutSec: 9, Disabled: true,
		Config: map[string]string{"token": "keep"},
	}}

	replaced := ApplyInstall(&ps, InstallMeta{
		ID: "ms", Name: "新名", Kind: KindSource, Entry: "ms.exe", TimeoutSec: 30,
	}, "plugins/ms")

	if !replaced || len(ps) != 1 {
		t.Fatalf("已存在 id 应原地升级: replaced=%v len=%d", replaced, len(ps))
	}
	p := ps[0]
	if p.Dir != "plugins/ms" || p.Entry != "ms.exe" || p.Name != "新名" ||
		p.Kind != KindSource || p.TimeoutSec != 30 {
		t.Fatalf("包字段应更新: %+v", p)
	}
	if p.Command != "" {
		t.Fatalf("升级为打包插件后应清空旧 Command, got %q", p.Command)
	}
	if len(p.Args) != 1 || p.Args[0] != "--keep-arg" {
		t.Fatalf("未纳入包映射的 Args 应原地保留: %+v", p.Args)
	}
	if !p.Disabled || p.Config["token"] != "keep" {
		t.Fatalf("停用态与用户配置应保留: disabled=%v config=%+v", p.Disabled, p.Config)
	}
}

func TestApplyInstallAppendsPackaged(t *testing.T) {
	var ps []Plugin
	if ApplyInstall(&ps, InstallMeta{ID: "hub", Name: "模型仓库", Kind: KindContainer}, "plugins/hub") {
		t.Fatal("新增应返回 false")
	}
	if len(ps) != 1 {
		t.Fatalf("应追加 1 条, got %d", len(ps))
	}
	p := ps[0]
	if p.Dir != "plugins/hub" || p.Config == nil || p.Disabled {
		t.Fatalf("新条目形态不对: %+v", p)
	}
}

func TestEnsureDefaultSource(t *testing.T) {
	// 已有默认值不动。
	got := EnsureDefaultSource("custom",
		[]InstallMeta{{ID: "ms", Kind: KindSource}},
		[]Plugin{{ID: "a"}})
	if got != "custom" {
		t.Fatalf("已有默认值应保留, got %q", got)
	}

	// 从本次安装中选第一个来源，跳过容器。
	got = EnsureDefaultSource("",
		[]InstallMeta{
			{ID: "hub", Kind: KindContainer},
			{ID: "ms", Kind: KindSource},
			{ID: "hf", Kind: KindSource},
		},
		[]Plugin{{ID: "old"}})
	if got != "ms" {
		t.Fatalf("应选第一个来源, got %q", got)
	}

	// 本次无来源时退化为当前列表第一个。
	got = EnsureDefaultSource("",
		[]InstallMeta{{ID: "hub", Kind: KindContainer}},
		[]Plugin{{ID: "hub"}, {ID: "other"}})
	if got != "hub" {
		t.Fatalf("应回退到列表首项, got %q", got)
	}

	// 全空返回空。
	if got := EnsureDefaultSource("", nil, nil); got != "" {
		t.Fatalf("空列表应返回空串, got %q", got)
	}
}
