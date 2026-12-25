package hubcfg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 本文件承载模型仓库域「一份插件配置列表」的持久化编排规则：
// 首次种子、老条目认领、归一化、保存校验与旧令牌迁移。
//
// use-engine 的扁平 engine.json 与独立 use-hub 进程自己的 hub.json 都复用这一份，
// 区别只在外层结构和文件路径；调用方用指针把自己的字段传进来，不共享 Config 类型。

// MigrateTopLevelToken 把旧版顶层 modelscope_token 填入默认来源的 token 配置项；
// 已有 token 时不覆盖。调用方负责在迁移后清空自己的顶层旧字段。
func MigrateTopLevelToken(plugins []Plugin, token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	for i := range plugins {
		if plugins[i].ID != DefaultSource {
			continue
		}
		if plugins[i].Config == nil {
			plugins[i].Config = map[string]string{}
		}
		if plugins[i].Config["token"] == "" {
			plugins[i].Config["token"] = token
		}
	}
}

// MigrateAllTokens 把每个条目旧的单 Token 字段并入其 Config["token"]。
func MigrateAllTokens(plugins []Plugin) {
	for i := range plugins {
		MigrateLegacyToken(&plugins[i])
	}
}

// AdoptPluginDirs 把只写了命令的老条目认领到 plugins/<id>/：
// 目录里有 plugin.json 就补上 Dir / Entry / 名字 / 超时，
// 让老配置也能直接用上包里的参数面板。返回是否发生了认领（需要落盘）。
func AdoptPluginDirs(plugins *[]Plugin, cfgDir string) bool {
	changed := false
	for i := range *plugins {
		p := &(*plugins)[i]
		if p.Dir != "" || p.ID == "" {
			continue
		}
		dir := filepath.Join(cfgDir, "plugins", p.ID)
		if _, err := os.Stat(filepath.Join(dir, ManifestName)); err != nil {
			continue
		}
		m := ReadManifestLite(dir)
		p.Dir = filepath.ToSlash(filepath.Join("plugins", p.ID))
		if m.Kind != "" {
			p.Kind = m.Kind
		}
		if m.Entry != "" {
			p.Entry = m.Entry
			p.Command = ""
		}
		if p.Name == "" {
			p.Name = m.Name
		}
		if m.TimeoutSec > 0 && p.TimeoutSec <= 0 {
			p.TimeoutSec = m.TimeoutSec
		}
		changed = true
	}
	return changed
}

// NormalizeSelection 清洗插件列表并校正默认来源：默认来源必须仍存在且启用，
// 否则置空，由界面取列表第一个。
func NormalizeSelection(plugins *[]Plugin, defaultID *string) {
	*plugins = CleanPlugins(*plugins)
	*defaultID = strings.TrimSpace(*defaultID)
	if *defaultID != "" && !HasEnabled(*plugins, *defaultID) {
		*defaultID = ""
	}
}

// ValidatePlugins 校验即将保存的来源条目；默认来源指向停用/缺失项不算错误
// （NormalizeSelection 会把它置空）。
func ValidatePlugins(plugins []Plugin) error {
	for _, p := range plugins {
		if !ValidID(p.ID) {
			return fmt.Errorf("来源标识 %q 不合法：只能用字母、数字、下划线和短横线", p.ID)
		}
		if strings.TrimSpace(p.Dir) == "" && strings.TrimSpace(p.Command) == "" {
			return fmt.Errorf("来源 %s 既没有插件目录也没有命令", p.ID)
		}
		if p.TimeoutSec < 1 || p.TimeoutSec > 600 {
			return fmt.Errorf("来源 %s 的超时请填 1..600 秒", p.ID)
		}
	}
	return nil
}

// SeedDefaultSource 在首次运行时把随程序发布的默认社区来源写进列表。
// seeded 是「默认来源是否已种过」的一次性标志，defaultID 是当前默认来源字段；
// 返回是否产生了需要落盘的变化（标志首次置位也算）。
//
// 优先认 plugins/<id>/plugin.json 打包形态；目录不存在时退回直接写可执行文件名
// 的老形态，保证单独放一个 exe 也能跑。用户删掉后不会因 seeded 已置位而被加回。
func SeedDefaultSource(plugins *[]Plugin, seeded *bool, defaultID *string, cfgDir, exeName string) bool {
	if *seeded {
		return false
	}
	*seeded = true
	if HasID(*plugins, DefaultSource) {
		return true
	}
	dir := filepath.Join(cfgDir, "plugins", DefaultSource)
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); err == nil {
		m := ReadManifestLite(dir)
		name := m.Name
		if name == "" {
			name = DefaultSourceName
		}
		entry := m.Entry
		if entry == "" {
			entry = exeName
		}
		timeout := m.TimeoutSec
		if timeout <= 0 {
			timeout = DefaultPluginTimeout
		}
		*plugins = append(*plugins, Plugin{
			ID:         DefaultSource,
			Name:       name,
			Kind:       m.Kind,
			Dir:        filepath.ToSlash(filepath.Join("plugins", DefaultSource)),
			Entry:      entry,
			TimeoutSec: timeout,
			Config:     map[string]string{},
		})
	} else {
		*plugins = append(*plugins, Plugin{
			ID:         DefaultSource,
			Name:       DefaultSourceName,
			Command:    exeName,
			TimeoutSec: DefaultPluginTimeout,
			Config:     map[string]string{},
		})
	}
	if strings.TrimSpace(*defaultID) == "" {
		*defaultID = DefaultSource
	}
	return true
}

// SeedContainer 在首次运行时登记随包发布的默认仓库容器。
// coreSeeded 是独立于来源 seeded 的一次性标志（容器是页面本身，老配置可能已有
// 来源却还没有容器）。包不存在时只置标志、不登记，避免留下指向空目录的条目。
func SeedContainer(plugins *[]Plugin, coreSeeded *bool, cfgDir string) bool {
	if *coreSeeded {
		return false
	}
	*coreSeeded = true
	if HasID(*plugins, DefaultContainerID) {
		return true
	}
	dir := filepath.Join(cfgDir, "plugins", DefaultContainerID)
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); err != nil {
		return true
	}
	m := ReadManifestLite(dir)
	name := m.Name
	if name == "" {
		name = DefaultContainerName
	}
	// 容器没有可执行入口，超时无意义；列表归一化会给条目补默认 TimeoutSec。
	*plugins = append(*plugins, Plugin{
		ID:     DefaultContainerID,
		Name:   name,
		Kind:   KindContainer,
		Dir:    filepath.ToSlash(filepath.Join("plugins", DefaultContainerID)),
		Config: map[string]string{},
	})
	return true
}
