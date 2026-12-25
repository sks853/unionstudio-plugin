package hubcfg

// KindSource 是模型社区来源在清单/配置里的角色值，与 hub.KindRepoSource 一致。
const KindSource = "repo-source"

// InstallMeta 是插件包解包成功后用于登记的清单字段。
// 由上层从 hub.Manifest 映射，避免配置包反向依赖运行时 hub 包。
type InstallMeta struct {
	ID         string
	Name       string
	Kind       string
	Entry      string
	Version    string
	TimeoutSec int
}

// ApplyInstall 把一个已解包到 relDir（相对配置目录的 slash 路径）的插件登记进列表。
//
// 升级已存在条目时只覆盖来自包的字段（目录/类型/入口/名称/超时），并清空老写法的
// Command；用户填过的 Config、停用状态以及 Args/Env 等既有字段原地保留——换版本
// 不该把令牌或用户定制弄丢。新条目按打包形态追加，Config 初始化为空 map。
//
// 返回 true 表示是对已有条目的升级，false 表示新增。
func ApplyInstall(plugins *[]Plugin, meta InstallMeta, relDir string) bool {
	for i := range *plugins {
		if (*plugins)[i].ID != meta.ID {
			continue
		}
		p := &(*plugins)[i]
		p.Dir = relDir
		p.Kind = meta.Kind
		p.Entry = meta.Entry
		// 打包插件由 Entry 启动；清掉可能残留的命令式启动行，避免两套启动方式并存。
		p.Command = ""
		p.Name = meta.Name
		p.TimeoutSec = meta.TimeoutSec
		if p.Config == nil {
			p.Config = map[string]string{}
		}
		return true
	}

	*plugins = append(*plugins, Plugin{
		ID:         meta.ID,
		Name:       meta.Name,
		Kind:       meta.Kind,
		Dir:        relDir,
		Entry:      meta.Entry,
		TimeoutSec: meta.TimeoutSec,
		Config:     map[string]string{},
	})
	return false
}

// EnsureDefaultSource 在尚未指定默认来源时推导一个：
//  1. 优先取本次安装包里的第一个来源（容器没有检索能力，不能当默认来源）；
//  2. 本次没有来源时，退化为当前列表第一个条目（保持旧实现的兜底行为）；
//  3. 列表为空则返回空串。
//
// 已有默认值时原样保留，包括用户显式选择的容器或已删除 id（由后续校验/加载层处理）。
func EnsureDefaultSource(current string, installed []InstallMeta, all []Plugin) string {
	if current != "" {
		return current
	}
	for _, m := range installed {
		if m.Kind == KindSource {
			return m.ID
		}
	}
	if len(all) > 0 {
		return all[0].ID
	}
	return ""
}
