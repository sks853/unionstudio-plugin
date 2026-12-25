package main

import (
	"path/filepath"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/use-engine/internal/config"
)

// seedBundledHub 把随插件包发布的 hub 容器与默认来源释放到可写数据目录。
// 释放规则（只补缺失、不覆盖用户文件）统一在 hub.CopyMissingTree，
// 与独立 use-hub 进程共用同一份实现。
func seedBundledHub(exeDir, dataDir string) {
	hub.CopyMissingTree(
		filepath.Join(exeDir, "seed", "plugins"),
		filepath.Join(dataDir, "plugins"))
}

// registerHubSeeds 在配置里登记默认容器与默认来源；返回是否有配置变化需要落盘。
// 是否重复登记由 config 的 HubCoreSeeded / HubSeeded 一次性标志决定。
func registerHubSeeds(cfg *config.Config, cfgDir string) bool {
	changed := false
	if config.SeedContainer(cfg, cfgDir) {
		changed = true
	}
	if config.SeedDefaultPlugin(cfg, cfgDir, "unionstudio-hub-modelscope.exe") {
		changed = true
	}
	return changed
}
