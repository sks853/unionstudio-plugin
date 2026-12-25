// Package hubcfg 是模型仓库（hub）域共享的插件配置模型与纯逻辑：
// 来源/容器条目的持久化结构、默认标识、清单轻量读取、清洗去重、
// 旧令牌迁移与标识校验。
//
// 它不依赖 use-engine 的整体 Config，也不负责下载队列或子进程运行时，
// 因此拆分后的独立 use-hub 进程可以用自己的存储复用同一份规则；
// 拆分过渡期 use-engine 的 config 包以类型别名和薄委托保持原有 API。
package hubcfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ManifestName 是插件包清单文件名，与 hub.ManifestName 一致；
// 这里留一份避免配置层反向依赖运行时 hub 包。
const ManifestName = "plugin.json"

// KindContainer 是仓库容器在清单/配置里的角色值，与 hub.KindRepoContainer 一致。
const KindContainer = "repo-container"

// DefaultSource 是随程序发布、默认启用的第一个模型社区来源标识。
// 它没有任何特权：删掉它后退化成「没有可用来源」。
const DefaultSource = "modelscope"

// DefaultSourceName 是默认来源的界面展示名。
const DefaultSourceName = "魔塔社区"

// DefaultContainerID 是随包发布的默认容器（模型仓库页）标识。
const DefaultContainerID = "hub"

// DefaultContainerName 是容器没写 name 时的兜底展示名。
const DefaultContainerName = "模型仓库"

// DefaultPluginTimeout 是来源子进程的默认超时（秒）。
const DefaultPluginTimeout = 30

// Plugin 是一个模型社区插件条目。
//
// 两种形态并存：
//   - 插件包（推荐）：Dir 指向解压目录，Entry 是目录里的可执行文件，
//     Name / TimeoutSec / 配置项都来自包里的 plugin.json；
//   - 老写法：直接写 Command（可执行文件或解释器）+ Args，不打包也能用。
type Plugin struct {
	// ID 是来源标识，会出现在接口参数里，只能用字母、数字、下划线和短横线。
	ID string `json:"id"`
	// Name 是界面上的展示名；留空用插件自己 describe 的名字。
	Name string `json:"name"`
	// Dir 是插件包目录，相对配置文件所在目录（如 plugins/modelscope）。
	Dir string `json:"dir,omitempty"`
	// Kind 是这个插件在平台里的角色（repo-container / repo-source / app），来自清单。
	// 记在配置里是为了清单被删掉时还知道它原本是什么：容器丢了要报「容器没加载」，
	// 而不是凭空出现一个加载失败的来源。
	Kind string `json:"kind,omitempty"`
	// Entry 是 Dir 里的可执行文件；容器不需要。
	Entry string `json:"entry,omitempty"`
	// Command 是老写法的可执行文件；Entry 为空时才用。
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// Env 是额外环境变量；插件配置项会另以 HUB_CFG_* 传入。
	Env map[string]string `json:"env,omitempty"`
	// Config 是插件在 plugin.json 里声明的配置项的值（令牌也在这里的 token 项）。
	Config map[string]string `json:"config,omitempty"`
	// Token 是旧版的单令牌字段，读取时并入 Config["token"]，之后不再写。
	Token string `json:"token,omitempty"`
	// TimeoutSec 是单次来源调用超时；<=0 时由清洗补默认值。
	TimeoutSec int `json:"timeout_sec"`
	// Disabled 为 true 时保留配置但不加载，方便临时停用。
	Disabled bool `json:"disabled"`
}

// ManifestLite 只取种子/认领目录阶段关心的几个清单字段。
type ManifestLite struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Entry      string `json:"entry"`
	TimeoutSec int    `json:"timeout_sec"`
}

// ReadManifestLite 读取目录下的 plugin.json 并只解析少量字段；
// 文件不存在或 JSON 损坏时返回零值，由调用方按缺省处理。
func ReadManifestLite(dir string) ManifestLite {
	var m ManifestLite
	b, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	return m
}

// CleanPlugins 丢掉既没有包目录也没有命令的条目，对 id 去重，并收敛
// 环境变量键与超时范围。手改坏的配置不该让整个模型库打不开，坏条目跳过即可。
func CleanPlugins(in []Plugin) []Plugin {
	out := make([]Plugin, 0, len(in))
	seen := map[string]bool{}
	for _, p := range in {
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.Command = strings.TrimSpace(p.Command)
		p.Dir = strings.TrimSpace(p.Dir)
		p.Entry = strings.TrimSpace(p.Entry)
		// 有包目录就按包来（Entry 缺了运行时再从清单读）；没有包目录必须有命令。
		if p.Dir == "" && p.Command == "" {
			continue
		}
		if p.ID == "" || seen[p.ID] {
			continue
		}
		// 环境变量里的 key 不能带 = 或为空，直接滤掉这种明显写坏的项。
		if p.Env != nil {
			env := make(map[string]string, len(p.Env))
			for k, v := range p.Env {
				k = strings.TrimSpace(k)
				if k == "" || strings.Contains(k, "=") {
					continue
				}
				env[k] = v
			}
			p.Env = env
		}
		if p.TimeoutSec <= 0 {
			p.TimeoutSec = DefaultPluginTimeout
		}
		if p.TimeoutSec < 1 {
			p.TimeoutSec = 1
		}
		if p.TimeoutSec > 600 {
			p.TimeoutSec = 600
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// HasID 只看条目在不在，不管停没停用；种子逻辑用它避免把停用的默认插件又加一份。
func HasID(list []Plugin, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

// HasEnabled 判断某个标识是否在列表里且没被停用。
func HasEnabled(list []Plugin, id string) bool {
	for _, p := range list {
		if p.ID == id && !p.Disabled {
			return true
		}
	}
	return false
}

// MigrateLegacyToken 把旧版单令牌字段并入插件配置表，并入后清空 Token。
func MigrateLegacyToken(p *Plugin) {
	if p.Token == "" {
		return
	}
	if p.Config == nil {
		p.Config = map[string]string{}
	}
	if p.Config["token"] == "" {
		p.Config["token"] = p.Token
	}
	p.Token = ""
}

// ValidID 限定来源标识的字符集：它会出现在 URL 查询参数和配置里。
func ValidID(s string) bool {
	if s == "" {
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
