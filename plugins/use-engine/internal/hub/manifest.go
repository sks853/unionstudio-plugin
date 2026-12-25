package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ManifestName 是插件包里必须带的清单文件名。
const ManifestName = "plugin.json"

// 插件在平台里扮演的角色。缺省是 repo-source：老包没有 kind，就是「一个来源」。
const (
	KindRepoContainer = "repo-container"
	KindRepoSource    = "repo-source"
	KindApp           = "app"
)

// 界面形态。本期只支持声明式：平台按 layout 用现有页面渲染。
const (
	UIModeDeclarative = "declarative"
	UIModeCustom      = "custom"
)

// 容器缺省是 hub：来源默认挂到「模型仓库」这个容器下。
const DefaultContainer = "hub"

// BlockedCustomUI 是「装了但没加载」的统一说法。
// 写在这里而不是散在调用方，界面上同一种原因只有一种说法。
const BlockedCustomUI = "本期不支持自定义界面，未加载"

// Manifest 是插件包里的清单：元信息、入口程序，以及插件自己声明的配置项。
//
// 平台不认识任何具体的模型社区：它只读这份清单，知道这个插件叫什么、怎么启动、
// 需要用户填哪些参数。参数面板由清单驱动，所以装一个插件不需要在平台里
// 手工填一堆字段——那些字段本来就属于插件作者的知识。
type Manifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// Kind 决定这个插件在平台里是什么：仓库容器、来源，还是一个独立应用。
	Kind string `json:"kind"`
	// Container 是这个来源要挂到哪个容器；只对 kind=repo-source 有意义。
	Container string `json:"container"`
	// Requires 是这份插件依赖的其它插件 id。第一层（仓库容器）没有依赖，
	// 第二层（来源）依赖容器：容器没装、没启用，来源就不该被拉起来。
	Requires []string `json:"requires"`
	// UI 声明界面形态；本期只认 declarative。
	UI ManifestUI `json:"ui"`
	// Page 是容器包内自带的页面（HTML 片段，相对路径）。容器在包里带页面时，
	// 平台只提供挂载点与接口，页面长什么样由容器决定；留空则用平台缺省布局。
	Page string `json:"page"`
	// Entry 是包内可执行文件的相对路径（Windows 上通常带 .exe）。
	Entry string   `json:"entry"`
	Args  []string `json:"args"`
	// TimeoutSec 是单次调用（一次请求一个进程）的超时上限。
	TimeoutSec int `json:"timeout_sec"`
	// Capabilities 是插件声称支持的能力：search / files / resolve / detail / siblings / logo。
	Capabilities []string `json:"capabilities"`
	// Fields 是插件自己定义的配置项，安装后在设置里按它渲染成表单。
	Fields []Field `json:"config"`
	// Contributes 是插件往平台已有页面里插的块（插槽 v1）。
	Contributes []Contribution `json:"contributes"`
}

// 插槽 v1 只开两个位置：全局面板的 KPI 卡、模型详情页底部的区块。
// 平台自己知道这两个位置怎么排版，插件只声明「放什么、叫什么、数据从哪个动作取」。
const (
	SlotDashboardCard = "dashboard.card"
	SlotModelSection  = "model.section"
)

// 插槽的内容形态：一个数字、一张键值表，或一段文本。
const (
	SlotTypeMetric = "metric"
	SlotTypeKV     = "kv"
	SlotTypeText   = "text"
)

// Contribution 是一条插槽声明（清单里的 contributes 数组元素）。
type Contribution struct {
	Slot string `json:"slot"`
	Type string `json:"type"`
	// Title 是区块标题；太长会截断，空标题的整条丢弃。
	Title string `json:"title"`
	// Op 是取数据时调用的动作名，必须已在 capabilities 里声明。
	Op    string   `json:"op"`
	Field string   `json:"field"`
	Items []string `json:"items,omitempty"`
	Unit  string   `json:"unit,omitempty"`
}

// slotMaxPerPlugin 是每个插件在每个位置最多能声明几块：
// 全局面板一个插件只给一张卡，模型详情最多两块，免得一个插件把页面填满。
var slotMaxPerPlugin = map[string]int{SlotDashboardCard: 1, SlotModelSection: 2}

// ManifestUI 是清单里的界面声明。
type ManifestUI struct {
	// Mode 是 declarative 或 custom；custom 本期能装但不加载。
	Mode string `json:"mode"`
	// Layout 是容器用哪个页面渲染，例如 hub。
	Layout string `json:"layout"`
}

// Field 是一个配置项。Type 决定控件形态，平台不猜语义。
type Field struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Type        string        `json:"type"`
	Placeholder string        `json:"placeholder"`
	Hint        string        `json:"hint"`
	Default     string        `json:"default"`
	Required    bool          `json:"required"`
	Options     []FieldOption `json:"options"`
}

// FieldOption 是 select 类型的一个选项。
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// 允许的控件类型。未知类型一律按 text 处理，免得一个写错的值让整个面板打不开。
var fieldTypes = map[string]bool{
	"text": true, "password": true, "number": true, "bool": true, "select": true,
}

// ReadManifest 读取并校验插件目录里的清单。
func ReadManifest(dir string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return m, fmt.Errorf("没有找到 %s", ManifestName)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s 不是合法 JSON：%v", ManifestName, err)
	}
	m.normalize()
	if err := m.Validate(); err != nil {
		return m, err
	}
	return m, nil
}

// normalize 收敛空值与写坏的字段，让后面只处理一种形状。
func (m *Manifest) normalize() {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.Entry = strings.TrimSpace(m.Entry)
	m.Kind = strings.ToLower(strings.TrimSpace(m.Kind))
	if m.Kind == "" {
		// 老包没有 kind：它们本来就是一个来源。
		m.Kind = KindRepoSource
	}
	m.Container = strings.ToLower(strings.TrimSpace(m.Container))
	if m.Container == "" {
		m.Container = DefaultContainer
	}
	m.UI.Mode = strings.ToLower(strings.TrimSpace(m.UI.Mode))
	if m.UI.Mode == "" {
		m.UI.Mode = UIModeDeclarative
	}
	m.UI.Layout = strings.ToLower(strings.TrimSpace(m.UI.Layout))
	// 页面只认包内相对路径 + .html：它会原样进浏览器，不能让清单指向别处的文件。
	if p := strings.TrimSpace(m.Page); p != "" {
		ok := !filepath.IsAbs(p) && !strings.Contains(p, "..") &&
			strings.EqualFold(filepath.Ext(p), ".html")
		if ok {
			m.Page = filepath.ToSlash(p)
		} else {
			m.Page = ""
		}
	}
	if m.TimeoutSec <= 0 {
		m.TimeoutSec = 30
	}
	if m.TimeoutSec > 600 {
		m.TimeoutSec = 600
	}
	if m.TimeoutSec < 1 {
		m.TimeoutSec = 1
	}
	args := make([]string, 0, len(m.Args))
	for _, a := range m.Args {
		if a = strings.TrimSpace(a); a != "" {
			args = append(args, a)
		}
	}
	m.Args = args

	seen := map[string]bool{}
	fields := make([]Field, 0, len(m.Fields))
	for _, f := range m.Fields {
		f.Key = strings.ToLower(strings.TrimSpace(f.Key))
		if f.Key == "" || seen[f.Key] || !validFieldKey(f.Key) {
			continue
		}
		if !fieldTypes[strings.ToLower(f.Type)] {
			f.Type = "text"
		}
		f.Type = strings.ToLower(f.Type)
		if f.Label = strings.TrimSpace(f.Label); f.Label == "" {
			f.Label = f.Key
		}
		if f.Type == "select" && len(f.Options) == 0 {
			// 没有选项的下拉框只会让用户困惑，退回文本输入。
			f.Type = "text"
		}
		seen[f.Key] = true
		fields = append(fields, f)
	}
	m.Fields = fields
	m.Contributes = normalizeContributes(m.Contributes, m.Capabilities)
}

// normalizeContributes 逐条校验插槽声明，不合格的单条丢弃。
//
// 这里只做「静默丢弃」：一条插槽写错不该让整个插件装不上，
// 用户装的东西还能用，只是少了一块内容。理由留在代码里，不铺到界面上。
func normalizeContributes(in []Contribution, caps []string) []Contribution {
	if len(in) == 0 {
		return nil
	}
	declared := map[string]bool{}
	for _, c := range caps {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			declared[c] = true
		}
	}
	used := map[string]int{}
	out := make([]Contribution, 0, len(in))
	for _, c := range in {
		c.Slot = strings.ToLower(strings.TrimSpace(c.Slot))
		c.Type = strings.ToLower(strings.TrimSpace(c.Type))
		c.Title = strings.TrimSpace(c.Title)
		c.Op = strings.ToLower(strings.TrimSpace(c.Op))
		c.Field = strings.TrimSpace(c.Field)
		c.Unit = strings.TrimSpace(c.Unit)
		max, ok := slotMaxPerPlugin[c.Slot]
		if !ok || used[c.Slot] >= max {
			continue
		}
		// 动作必须在 capabilities 里声明过：平台只调它认识的能力，不替插件猜。
		if c.Op == "" || !declared[c.Op] {
			continue
		}
		switch c.Type {
		case SlotTypeMetric:
			if c.Field == "" {
				continue
			}
		case SlotTypeKV:
			items := make([]string, 0, len(c.Items))
			for _, it := range c.Items {
				if it = strings.TrimSpace(it); it != "" {
					items = append(items, it)
				}
			}
			if len(items) == 0 {
				continue
			}
			c.Items = items
		case SlotTypeText:
			// 文本块不需要额外字段。
		default:
			continue
		}
		if c.Title == "" {
			continue
		}
		if runes := []rune(c.Title); len(runes) > 12 {
			c.Title = string(runes[:12])
		}
		used[c.Slot]++
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Validate 检查清单是否可用。失败就是「这个包不能装」，不做部分接受。
func (m Manifest) Validate() error {
	if !ValidPluginID(m.ID) {
		return errors.New("id 只能用字母、数字、下划线和短横线")
	}
	// 容器只是一个页面声明：平台只读清单拿 name / version / ui.layout，不起进程，
	// 所以 entry 对它是可选的。其它角色仍然必须给出可执行文件。
	if m.Entry == "" {
		if m.Kind != KindRepoContainer {
			return errors.New("缺少 entry（包内可执行文件的相对路径）")
		}
	} else if filepath.IsAbs(m.Entry) || strings.Contains(m.Entry, "..") {
		return errors.New("entry 必须是包内相对路径，不能跳出插件目录")
	}
	if m.Name == "" {
		return errors.New("缺少 name")
	}
	// 未知 kind 直接拒绝安装：装进来却不知道该拿它干什么，比不装更糟。
	switch m.Kind {
	case KindRepoContainer, KindRepoSource, KindApp:
	default:
		return fmt.Errorf("kind 只能是 %s / %s / %s", KindRepoContainer, KindRepoSource, KindApp)
	}
	// custom 能装不能跑：界面形态是本期的硬限制，但包本身是合法的，
	// 拒绝安装会让用户没法先把插件放进来等平台支持。
	switch m.UI.Mode {
	case UIModeDeclarative, UIModeCustom:
	default:
		return fmt.Errorf("ui.mode 只能是 %s 或 %s", UIModeDeclarative, UIModeCustom)
	}
	return nil
}

// NeedLoad 报告这个插件现在该不该被加载。
// custom 界面本期不加载，但安装与配置不受影响。
func (m Manifest) NeedLoad() bool { return m.UI.Mode != UIModeCustom }

// BlockReason 给出「不加载」的原因；空串表示可以加载。
func (m Manifest) BlockReason() string {
	if !m.NeedLoad() {
		return BlockedCustomUI
	}
	return ""
}

// ValidPluginID 限定插件标识的字符集：它会出现在 URL、配置和目录名里。
func ValidPluginID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// validFieldKey 限定配置项键名：要能变成 HUB_CFG_XXX 这样的环境变量。
func validFieldKey(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return s != ""
}
