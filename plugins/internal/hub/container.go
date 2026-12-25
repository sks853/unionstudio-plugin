package hub

// 容器：平台上的一个「页面」。它只由清单声明，不跑进程。
// 为什么要有容器：以前「模型仓库」是写死在导航里的，装一个来源插件就自动出现。
// 那等于平台替用户决定了界面上有什么。现在页面也由插件声明（kind=repo-container），
// 没有容器就没有这一页——来源插件装着也不显示，直到有人把容器装回来。
//
// 容器只读清单拿 name / version / ui.layout，没有任何可执行文件，
// 所以 entry 对它来说是可选字段（见 Manifest.Validate）。

// DefaultContainerLayout 是容器缺省的页面实现。本期平台只有一种渲染：
// 现有的仓库页（来源面板 + 检索 + 下载）。
const DefaultContainerLayout = "hub"

// ContainerInfo 是给界面看的容器描述。
//
// Loaded 为 false 时 Error 说明为什么没加载：清单缺失、清单写坏、
// 声明了本期不支持的自定义界面，或者被用户停用（停用不带错误，只是不显示）。
type ContainerInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Layout string `json:"layout"`
	// Page 表示容器包里带了自己的页面：有它时这一页由插件提供，
	// 宿主只给挂载点和 /api/hub/* 接口。
	Page   bool   `json:"page"`
	Loaded bool   `json:"loaded"`
	Error  string `json:"error"`
}

// ReadContainer 读一个容器插件的清单，给出界面要的容器描述。
//
// name 来自配置里的展示名：用户在设置里改过名就按用户改的来，
// 没改过时用清单里的 name，最后才退回 id。清单读不出来不算致命——
// 容器照样出现在列表里带原因，用户才知道自己装的东西为什么没生效。
func ReadContainer(id, dir, name string) ContainerInfo {
	c := ContainerInfo{ID: id, Name: name, Layout: DefaultContainerLayout}
	if c.Name == "" {
		c.Name = id
	}
	if dir == "" {
		c.Error = "没有配置插件目录，容器需要读包里的 " + ManifestName
		return c
	}
	m, err := ReadManifest(dir)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	if m.Name != "" && name == "" {
		c.Name = m.Name
	}
	if m.UI.Layout != "" {
		c.Layout = m.UI.Layout
	}
	if reason := m.BlockReason(); reason != "" {
		c.Error = reason
		return c
	}
	c.Page = PageExists(dir)
	c.Loaded = true
	return c
}
