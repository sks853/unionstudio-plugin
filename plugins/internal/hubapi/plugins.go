package hubapi

import (
	"path/filepath"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

// PluginView 是插件管理卡片/列表返回的一份数据，JSON 字段与单体 use-engine
// 既有 /api/hub/plugins 响应逐字段一致，前端无需区分后端进程。
type PluginView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// Kind / Container 来自清单：容器只声明页面，来源声明自己挂在哪个容器下。
	Kind      string `json:"kind"`
	Container string `json:"container"`
	Dir       string `json:"dir"`
	Entry     string `json:"entry"`
	// Command 等运行方式不回传：旧列表 DTO 也只暴露 Entry，避免把本机命令行/参数外泄到页面。
	TimeoutSec int  `json:"timeout_sec"`
	Disabled   bool `json:"disabled"`
	// Packaged 为 false 表示老写法的命令式配置，没有清单也就没有参数面板。
	Packaged bool              `json:"packaged"`
	Loaded   bool              `json:"loaded"`
	Error    string            `json:"error"`
	Fields   []hub.Field       `json:"fields"`
	Config   map[string]string `json:"config"`
}

// PluginsRoot 返回插件包解压根目录（cfgDir/plugins）。
func PluginsRoot(cfgDir string) string {
	return filepath.Join(cfgDir, "plugins")
}

// BuildPluginViews 把持久化插件条目、磁盘清单与注册表实时状态装配成列表视图。
// cfgDir 是配置（hub.json/engine.json）所在目录，插件相对路径相对它解析；
// reg 提供来源/容器的加载与错误状态，可为 nil（此时只返回配置与清单信息）。
//
// 该函数只读、无副作用，供 use-hub 与 use-engine 的列表接口共用。
func BuildPluginViews(cfgDir string, plugins []hubcfg.Plugin, reg *hub.Registry) []PluginView {
	live := map[string]hub.SourceInfo{}
	containers := map[string]hub.ContainerInfo{}
	if reg != nil {
		for _, it := range reg.List() {
			live[it.ID] = it
		}
		// 容器不是来源（没有可调用进程），加载状态单独取一份。
		for _, c := range reg.Containers() {
			containers[c.ID] = c
		}
	}

	out := make([]PluginView, 0, len(plugins))
	for _, p := range plugins {
		v := PluginView{
			ID:         p.ID,
			Name:       p.Name,
			Kind:       p.Kind,
			TimeoutSec: p.TimeoutSec,
			Disabled:   p.Disabled,
			Dir:        p.Dir,
			Entry:      p.Entry,
			Config:     map[string]string{},
		}
		if dir := hub.PackDir(p, cfgDir); dir != "" {
			if m, err := hub.ReadManifest(dir); err == nil {
				v.Packaged = true
				v.Version = m.Version
				v.Description = m.Description
				v.Fields = m.Fields
				v.Kind = m.Kind
				v.Container = m.Container
				if v.Name == "" {
					v.Name = m.Name
				}
			}
		}
		for k, val := range p.Config {
			if hubcfg.IsSecretKey(k) && val != "" {
				v.Config[k] = hubcfg.MaskSecret(val)
				continue
			}
			v.Config[k] = val
		}
		if it, ok := live[p.ID]; ok {
			v.Loaded = it.Enabled
			v.Error = it.Error
		} else if c, ok := containers[p.ID]; ok {
			v.Loaded = c.Loaded
			v.Error = c.Error
		} else if p.Disabled {
			// 主动停用不算错误：清掉探测失败文案，避免卡片一直飘红。
			v.Error = ""
		}
		if v.Name == "" {
			v.Name = p.ID
		}
		out = append(out, v)
	}
	return out
}
