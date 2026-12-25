package hub

import (
	"context"
	"errors"
	"fmt"
)

// Source 是一个「模型库来源」。平台只认这一组动作：检索、列文件、取下载地址。
// 具体是魔塔、Hugging Face 还是某个私有仓库，由实现方决定。
//
// 内置的魔塔实现（Client）编译在二进制里；外部实现由 plugin.go 通过子进程加载，
// 两者在这里是同一种东西，上层不需要区分。
type Source interface {
	// ID 是稳定标识，用于接口参数、配置与前端选择，不可重复。
	ID() string
	// Name 是展示名，例如「魔塔社区」。
	Name() string
	// Search 按关键词检索，返回这一页的模型与总数。
	Search(ctx context.Context, q string, size, page int) ([]Model, int64, error)
	// Files 列出一个仓库里的文件。
	Files(ctx context.Context, repo string) ([]File, error)
	// Resolve 把「仓库 + 文件」换成可以直接下载的地址。
	// 平台自己负责下载、进度与断点续传，来源只提供地址和必要的请求头。
	Resolve(ctx context.Context, repo, file string) (Link, error)
	// Offline 表示最近一次失败是否属于「根本连不上」，界面据此提示断网。
	Offline() bool
	// OfflineMsg 返回最近一次网络失败的原因。
	OfflineMsg() string
	// NoteNet 由下载器在遇到网络错误时回报，来源据此进入短暂冷却。
	NoteNet(err error)
	// NoteOK 表示一次成功，清掉冷却。
	NoteOK()
}

// Link 是一次下载所需的全部信息。
type Link struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Size    int64             `json:"size,omitempty"`
}

// Detailer 是可选的增强能力：能给出仓库详情、同族版本、发布方图标。
// 没实现的来源照样能用——界面上详情页退回基础字段，不显示同族与头像。
//
// Siblings 第一个返回值是同族基名（组织/去格式后缀的名字），拿不到时返回空串。
type Detailer interface {
	Detail(ctx context.Context, repo string) (*Detail, error)
	Siblings(ctx context.Context, repo string) (string, []Sibling, error)
	OrgAvatar(ctx context.Context, owner string) (string, error)
}

// SourceInfo 是给界面看的来源描述，不含任何实现细节。
type SourceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind 是插件在清单里声明的角色。v2 起来源一律由插件提供，
	// 所以这里报的是清单里的 kind（repo-source / app），不再是 builtin|plugin。
	Kind string `json:"kind"`
	// Container 是这个来源挂到哪个容器下；容器缺失或没加载时，
	// 界面不渲染它，但设置页照常列出、参数照常可改。
	Container string `json:"container"`
	// UIMode 是清单里的 ui.mode；本期只有 declarative 会真正加载。
	UIMode  string `json:"ui_mode"`
	Enabled bool   `json:"enabled"`
	// Loaded 与 Enabled 同值：给界面一个统一说法，容器那边也用 loaded。
	Loaded     bool     `json:"loaded"`
	Capable    []string `json:"capable"`
	Offline    bool     `json:"offline"`
	OfflineMsg string   `json:"offline_msg,omitempty"`
	// Contributes 是插件往平台页面里插的块；没有就不出现这个字段，
	// 界面据此决定要不要为它建容器（没有就不建，DOM 与之前一致）。
	Contributes []Contribution `json:"contributes,omitempty"`
	// View 表示插件包里带了自己的结果视图（view/view.js）：
	// 容器页面把这批结果交给它画，没带的走容器的缺省样式。
	View bool `json:"view,omitempty"`
	// Error 只在插件加载失败时出现，说明改哪一行配置能修好。
	Error string `json:"error,omitempty"`
}

// ErrSourceNotFound 表示请求里指定的来源不存在或未启用。
var ErrSourceNotFound = errors.New("模型库来源不存在或未启用")

// ErrUnsupported 表示这个来源没实现某可选能力（详情、同族、图标）。
// 调用方据此降级，而不是当成错误弹给用户。
var ErrUnsupported = errors.New("来源不支持该能力")

// errBadPlugin 把插件返回的错误包成一句人读得懂的话。
func errBadPlugin(id, msg string) error {
	return fmt.Errorf("插件 %s 返回失败：%s", id, msg)
}
