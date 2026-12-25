// Package config 负责 USE 配置文件的读取、校验与原子写回，
// 并把手改坏的字段收敛到能跑起来的默认值。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
)

// Config 是 USE 的全部可配置项。运行时只读这份结构，改配置后立即生效。
type Config struct {
	Listen       string   `json:"listen"`
	ModelDirs    []string `json:"model_dirs"`
	RuntimeDirs  []string `json:"runtime_dirs"`
	LlamaServer  string   `json:"llama_server"`
	MaxInstances int      `json:"max_instances"`
	// CapacityLevel 是显存预留档位，只有五个取值：none / loose / normal / cautious / strict，
	// 分别预留可用显存的 0% / 10% / 35% / 40% / 50%。不是任意百分比。
	CapacityLevel   string `json:"capacity_level"`
	LoadTimeoutSec  int    `json:"load_timeout_sec"`
	ModelScopeToken string `json:"modelscope_token"`
	// DownloadDir 是模型下载的落盘位置。留空就用 ModelDirs 的第一个目录；
	// 填了就必须落在某个模型目录之下，否则下载会被拒绝（配置写错不该把文件丢到别处）。
	DownloadDir string `json:"download_dir"`
	// HubDefault 是默认模型库来源的 id；留空表示用来源列表的第一个，
	// 用户把默认来源的插件删掉后就该是空的，不该硬指一个不存在的东西。
	HubDefault string `json:"hub_default"`
	// HubPlugins 是模型社区插件。随程序发布的默认社区也在这里，没有特权。
	HubPlugins []HubPlugin `json:"hub_plugins"`
	// HubSeeded 记录「默认社区插件是否已经写过一次」。
	// 用户删掉它之后不再自动加回来——删一次、重启一次又冒出来，等于不给删。
	HubSeeded bool `json:"hub_seeded"`
	// HubCoreSeeded 是「随包发布的默认容器是否已经装过一次」。
	// 和 HubSeeded 分开记：容器是页面本身，来源只是页面里的面板，
	// 两者的首次安装时机不同（老配置已经有来源，却还没有容器）。
	HubCoreSeeded bool `json:"hub_core_seeded"`

	// dirty 记录 Load 期间做过结构迁移（老条目认领到插件目录）。
	// 迁移结果要写回磁盘，否则每次启动都要重算一遍，config.json 也看不出插件是包形态。
	dirty bool
}

// Dirty 表示 Load 期间改过结构，调用方应当把配置写回一次。
func (c Config) Dirty() bool { return c.dirty }

// HubPlugin 是一个模型社区插件。
//
// 两种形态并存：
//   - 插件包（推荐）：Dir 指向解压目录，Entry 是目录里的可执行文件，
//     Name / TimeoutSec / 配置项都来自包里的 plugin.json；
//   - 老写法：直接写 Command（可执行文件或解释器）+ Args，不打包也能用。
type HubPlugin struct {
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
	Token      string `json:"token,omitempty"`
	TimeoutSec int    `json:"timeout_sec"`
	// Disabled 为 true 时保留配置但不加载，方便临时停用。
	Disabled bool `json:"disabled"`
}

const (
	DefaultListen = "127.0.0.1:8099"
	// DefaultMaxInst = 0 表示不限：能同时驻留几个模型由显存决定，
	// 不由程序拍一个数字。只有用户显式填了正数才按那个数限制。
	DefaultMaxInst = 0
	// DefaultLoadTimeout 是加载模型时的默认超时（秒）。
	DefaultLoadTimeout = 240
	// DefaultCapacity 是显存预留的出厂档位：宽松（10%）。
	DefaultCapacity = "loose"
)

// capacityLevels 是唯一允许的五个档位。
var capacityLevels = []string{"none", "loose", "normal", "cautious", "strict"}

// Default 返回不绑定任何第三方软件的默认配置：模型目录、运行时目录都留空，
// 由用户在自己的面板里添加，程序不去猜别的软件把文件放在哪。
func Default() Config {
	return Config{
		Listen:         DefaultListen,
		ModelDirs:      []string{},
		RuntimeDirs:    []string{},
		LlamaServer:    "",
		MaxInstances:   DefaultMaxInst,
		CapacityLevel:  DefaultCapacity,
		LoadTimeoutSec: DefaultLoadTimeout,
	}
}

// Load 读取配置文件；文件不存在时返回默认配置。
func Load(path string) (Config, error) {
	cfg := Default()
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	// 容忍 UTF-8 BOM：记事本另存会带上。
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	if len(strings.TrimSpace(string(b))) == 0 {
		return cfg, nil
	}
	var raw Config
	if err := json.Unmarshal(b, &raw); err != nil {
		return cfg, err
	}
	if raw.Listen != "" {
		cfg.Listen = raw.Listen
	}
	if len(raw.ModelDirs) > 0 {
		cfg.ModelDirs = raw.ModelDirs
	}
	if len(raw.RuntimeDirs) > 0 {
		cfg.RuntimeDirs = raw.RuntimeDirs
	}
	cfg.LlamaServer = raw.LlamaServer
	cfg.ModelScopeToken = strings.TrimSpace(raw.ModelScopeToken)
	cfg.DownloadDir = strings.TrimSpace(raw.DownloadDir)
	cfg.HubDefault = strings.TrimSpace(raw.HubDefault)
	cfg.HubPlugins = raw.HubPlugins
	cfg.HubSeeded = raw.HubSeeded
	cfg.HubCoreSeeded = raw.HubCoreSeeded
	// 旧配置把魔搭令牌单独放在 modelscope_token；现在令牌是插件自己的配置项，
	// 读进来就搬过去，免得用户以为令牌还在生效。
	if cfg.ModelScopeToken != "" {
		for i := range cfg.HubPlugins {
			if cfg.HubPlugins[i].ID == DefaultHubSource {
				if cfg.HubPlugins[i].Config == nil {
					cfg.HubPlugins[i].Config = map[string]string{}
				}
				if cfg.HubPlugins[i].Config["token"] == "" {
					cfg.HubPlugins[i].Config["token"] = cfg.ModelScopeToken
				}
			}
		}
		cfg.ModelScopeToken = ""
	}
	// 老配置里的单令牌字段并入插件配置表；再尝试把「只写了命令」的老条目
	// 认领到 plugins/<id>/ 下，让它们也能用上包里的参数面板。
	for i := range cfg.HubPlugins {
		migrateLegacyToken(&cfg.HubPlugins[i])
	}
	if cfg.adoptPluginDirs(filepath.Dir(path)) {
		cfg.dirty = true
	}
	if raw.MaxInstances > 0 {
		cfg.MaxInstances = raw.MaxInstances
	}
	if raw.CapacityLevel != "" {
		cfg.CapacityLevel = raw.CapacityLevel
	}
	if raw.LoadTimeoutSec > 0 {
		cfg.LoadTimeoutSec = raw.LoadTimeoutSec
	}
	cfg.normalize()
	return cfg, nil
}

// Save 原子写入配置，避免断电留下半个文件。
func Save(path string, cfg Config) error {
	cfg.normalize()
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// normalize 补齐非法或缺失的字段，避免运行期到处判空。
func (c *Config) normalize() {
	if strings.TrimSpace(c.Listen) == "" {
		c.Listen = DefaultListen
	}
	// 手改坏的 listen 不该让程序起不来，直接退回默认值。
	if _, _, err := c.ListenAddr(); err != nil {
		c.Listen = DefaultListen
	}
	// 0 表示不限。负数按 0 处理；给个宽到没意义的上界只为拦住手滑写错的大数。
	if c.MaxInstances < 0 {
		c.MaxInstances = 0
	}
	if c.MaxInstances > 64 {
		c.MaxInstances = 64
	}
	// 0 表示没配，用默认值；填了正数就按 Save 的校验下限抬到 10 秒，
	// 免得手写文件能存进一个接口拒绝接受的值。
	if c.LoadTimeoutSec <= 0 {
		c.LoadTimeoutSec = DefaultLoadTimeout
	}
	if c.LoadTimeoutSec < 10 {
		c.LoadTimeoutSec = 10
	}
	if c.LoadTimeoutSec > 3600 {
		c.LoadTimeoutSec = 3600
	}
	// 档位只认这五个；手改坏的值退回默认，不让运行期拿到一个没有含义的字符串。
	c.CapacityLevel = strings.ToLower(strings.TrimSpace(c.CapacityLevel))
	if !isCapacityLevel(c.CapacityLevel) {
		c.CapacityLevel = DefaultCapacity
	}
	c.LlamaServer = strings.TrimSpace(c.LlamaServer)
	// 下载位置留空表示跟随第一个模型目录；填了就把相对写法归一成绝对路径。
	if c.DownloadDir != "" {
		if abs, err := filepath.Abs(c.DownloadDir); err == nil {
			c.DownloadDir = abs
		} else {
			c.DownloadDir = filepath.Clean(c.DownloadDir)
		}
	}
	c.ModelDirs = cleanModelDirs(c.ModelDirs)
	c.RuntimeDirs = cleanDirs(c.RuntimeDirs)
	c.HubPlugins = cleanHubPlugins(c.HubPlugins)
	c.HubDefault = strings.TrimSpace(c.HubDefault)
	// 默认来源必须真实存在。指向一个不存在的插件就置空，由前端取列表第一个；
	// 硬塞回某个固定来源会出现「下拉里选不到、状态栏却写着它」的矛盾。
	if c.HubDefault != "" && !hasHubPlugin(c.HubPlugins, c.HubDefault) {
		c.HubDefault = ""
	}
}

// SeedDefaultPlugin 在首次运行时把随程序发布的默认社区插件写进配置。
// 返回 true 表示配置有变化，调用方负责落盘。
//
// 优先认 plugins/<id>/plugin.json 这种打包形态（参数面板由清单提供）；
// 目录不存在时退回「直接写可执行文件名」的老形态，保证单独放一个 exe 也能跑。
//
// 用户删掉它之后不会再被加回来：HubSeeded 一旦置位就一直保持。
func SeedDefaultPlugin(c *Config, cfgDir, exeName string) bool {
	if c.HubSeeded {
		return false
	}
	c.HubSeeded = true
	if hasPluginID(c.HubPlugins, DefaultHubSource) {
		return true
	}
	dir := filepath.Join(cfgDir, "plugins", DefaultHubSource)
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err == nil {
		m := readManifestLite(dir)
		name := m.Name
		if name == "" {
			name = DefaultHubName
		}
		entry := m.Entry
		if entry == "" {
			entry = exeName
		}
		timeout := m.TimeoutSec
		if timeout <= 0 {
			timeout = DefaultPluginTimeout
		}
		c.HubPlugins = append(c.HubPlugins, HubPlugin{
			ID:         DefaultHubSource,
			Name:       name,
			Kind:       m.Kind,
			Dir:        filepath.ToSlash(filepath.Join("plugins", DefaultHubSource)),
			Entry:      entry,
			TimeoutSec: timeout,
			Config:     map[string]string{},
		})
	} else {
		c.HubPlugins = append(c.HubPlugins, HubPlugin{
			ID:         DefaultHubSource,
			Name:       DefaultHubName,
			Command:    exeName,
			TimeoutSec: DefaultPluginTimeout,
			Config:     map[string]string{},
		})
	}
	if c.HubDefault == "" {
		c.HubDefault = DefaultHubSource
	}
	return true
}

// manifestName 与 hub.ManifestName 一致；这里留一份避免 config 反向依赖 hub。
const manifestName = "plugin.json"

// kindRepoContainer 与 hub.KindRepoContainer 一致，同样避免反向依赖。
const kindRepoContainer = "repo-container"

// DefaultContainerID 是随包发布的默认容器（模型仓库页）的标识。
const DefaultContainerID = "hub"

// DefaultContainerName 是它没写 name 时的兜底展示名。
const DefaultContainerName = "模型仓库"

// SeedContainer 在首次运行时登记随包发布的默认容器。
// 返回 true 表示配置有变化，调用方负责落盘。
//
// 容器只是一个页面声明：包里没有可执行文件，平台只读清单拿名字，
// 所以这里只写一条目录条目，不写 entry。包本身由调用方先解到
// <配置目录>/plugins/<id>/（沿用插件包的解压流程）。
//
// 沿用「只种一次」语义：hub_core_seeded 一旦置位就不再回来，
// 用户删掉容器后不会在下次启动时又冒出来。包不存在时不登记——宁可没有这一页，
// 也不要留一个指向空目录的条目。
func SeedContainer(c *Config, cfgDir string) bool {
	if c.HubCoreSeeded {
		return false
	}
	c.HubCoreSeeded = true
	if hasPluginID(c.HubPlugins, DefaultContainerID) {
		return true
	}
	dir := filepath.Join(cfgDir, "plugins", DefaultContainerID)
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err != nil {
		return true
	}
	m := readManifestLite(dir)
	name := m.Name
	if name == "" {
		name = DefaultContainerName
	}
	timeout := m.TimeoutSec
	if timeout <= 0 {
		timeout = DefaultPluginTimeout
	}
	c.HubPlugins = append(c.HubPlugins, HubPlugin{
		ID:         DefaultContainerID,
		Name:       name,
		Kind:       kindRepoContainer,
		Dir:        filepath.ToSlash(filepath.Join("plugins", DefaultContainerID)),
		TimeoutSec: timeout,
		Config:     map[string]string{},
	})
	return true
}

// manifestLite 只取种子阶段关心的几个字段。
type manifestLite struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Entry      string `json:"entry"`
	TimeoutSec int    `json:"timeout_sec"`
}

func readManifestLite(dir string) manifestLite {
	var m manifestLite
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	return m
}

// migrateLegacyToken 把旧版单令牌字段并入插件配置表。
func migrateLegacyToken(p *HubPlugin) {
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

// adoptPluginDirs 把只写了命令的老条目认领到 plugins/<id>/：
// 目录里有 plugin.json 就补上 Dir / Entry / 名字 / 超时，
// 于是老配置也能直接用上包里的参数面板，不用手工重建。
func (c *Config) adoptPluginDirs(cfgDir string) bool {
	changed := false
	for i := range c.HubPlugins {
		p := &c.HubPlugins[i]
		if p.Dir != "" || p.ID == "" {
			continue
		}
		dir := filepath.Join(cfgDir, "plugins", p.ID)
		if _, err := os.Stat(filepath.Join(dir, manifestName)); err != nil {
			continue
		}
		m := readManifestLite(dir)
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

// DefaultHubSource 是随程序发布、默认启用的第一个模型社区插件的标识。
// 它没有任何特权：删掉它，模型库就退化成「没有可用来源」，界面提示去设置里加。
const DefaultHubSource = "modelscope"

// DefaultHubName 是这个插件在界面上的展示名。
const DefaultHubName = "魔塔社区"

// DefaultPluginTimeout 是插件的默认超时（秒）。
const DefaultPluginTimeout = 30

// cleanHubPlugins 丢掉既没有包目录也没有命令的条目，并对 id 去重。
// 手改坏的配置不该让整个模型库打不开，坏的那条跳过就行。
func cleanHubPlugins(in []HubPlugin) []HubPlugin {
	out := make([]HubPlugin, 0, len(in))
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
		// 环境变量里的 key 不能带 = 或空，直接滤掉这种明显写坏的项。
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
			p.TimeoutSec = 30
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

// hasPluginID 只看条目在不在，不管停没停用；种子逻辑用它避免把停用的默认插件又加一份。
func hasPluginID(list []HubPlugin, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

// hasHubPlugin 判断某个标识是否在插件列表里且没被停用。
func hasHubPlugin(list []HubPlugin, id string) bool {
	for _, p := range list {
		if p.ID == id && !p.Disabled {
			return true
		}
	}
	return false
}

// isCapacityLevel 判断档位字符串是否属于那五个合法取值。
func isCapacityLevel(s string) bool {
	for _, v := range capacityLevels {
		if s == v {
			return true
		}
	}
	return false
}

// cleanModelDirs 比 cleanDirs 多做两件事，专门对付"目录互相重叠"：
//
//  1. 目录别名归到同一份：Windows 的 junction、符号链接、以及同一个目录的
//     不同写法（大小写混排、末尾多一个分隔符），解析成真实路径后只留一条；
//  2. 去掉被已收录目录包住的子目录：父目录本来就递归扫到底，子目录再配一遍，
//     同一批文件会被扫两次，模型库里就出现两条同名记录，用户没法区分点哪个。
//
// 顺序保持用户填写的先后；解析失败的路径按归一化后的绝对路径处理，不让一个
// 坏路径把整份配置带崩。
func cleanModelDirs(in []string) []string {
	type item struct{ disp, key string }
	var items []item
	for _, d := range in {
		t := strings.TrimSpace(d)
		if t == "" {
			continue
		}
		abs, err := filepath.Abs(t)
		if err != nil {
			abs = filepath.Clean(t)
		}
		key := abs
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			key = real
		}
		items = append(items, item{disp: abs, key: key})
	}

	seen := map[string]bool{}
	uniq := make([]item, 0, len(items))
	for _, it := range items {
		k := pathutil.Key(it.key)
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, it)
	}

	out := make([]string, 0, len(uniq))
	for i, it := range uniq {
		covered := false
		for j, other := range uniq {
			if i != j && pathutil.IsStrictlyUnder(it.key, other.key) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, it.disp)
		}
	}
	return out
}

// cleanDirs 去掉空白项和重复项，保持用户填写的顺序。
func cleanDirs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, d := range in {
		t := strings.TrimSpace(d)
		if t == "" {
			continue
		}
		key := pathutil.Key(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		// 存归一化后的路径：手写的多余分隔符不至于一路带到界面和子进程参数里。
		out = append(out, filepath.Clean(t))
	}
	return out
}

// ListenAddr 把 listen 拆成 host/port，并校验端口范围。
func (c Config) ListenAddr() (string, int, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(c.Listen))
	if err != nil {
		return "", 0, fmt.Errorf("监听地址格式不对，应该是 host:port，例如 127.0.0.1:8099")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, errors.New("端口必须在 1..65535 之间")
	}
	if host == "" {
		host = "0.0.0.0"
	}
	return host, port, nil
}

// Validate 校验即将保存的配置。
func (c Config) Validate() error {
	if strings.TrimSpace(c.Listen) == "" {
		return errors.New("监听地址不能为空")
	}
	if _, _, err := c.ListenAddr(); err != nil {
		return err
	}
	if c.MaxInstances < 0 || c.MaxInstances > 64 {
		return errors.New("同时驻留的模型数上限请填 0..64，0 表示不限（只受显存约束）")
	}
	if c.LoadTimeoutSec < 10 || c.LoadTimeoutSec > 3600 {
		return errors.New("加载超时必须在 10..3600 秒之间")
	}
	if c.CapacityLevel != "" && !isCapacityLevel(strings.ToLower(strings.TrimSpace(c.CapacityLevel))) {
		return errors.New("显存预留档位只能是 none（0%）/ loose（10%）/ normal（35%）/ cautious（40%）/ strict（50%）")
	}
	if c.DownloadDir != "" {
		if !filepath.IsAbs(c.DownloadDir) {
			return errors.New("下载位置要填完整路径（从盘符或根目录开始）；留空表示用第一个模型目录")
		}
		// 下到模型目录外面 USE 扫不到，等于白下；保存时就拦下来，别等点下载才报错。
		under := false
		for _, d := range c.ModelDirs {
			if pathutil.IsUnder(c.DownloadDir, d) {
				under = true
				break
			}
		}
		if !under {
			return errors.New("下载位置要放在模型目录里：填模型目录本身或它的子目录")
		}
	}
	for _, p := range c.HubPlugins {
		if !validPluginID(p.ID) {
			return fmt.Errorf("来源标识 %q 不合法：只能用字母、数字、下划线和短横线", p.ID)
		}
		if strings.TrimSpace(p.Dir) == "" && strings.TrimSpace(p.Command) == "" {
			return fmt.Errorf("来源 %s 既没有插件目录也没有命令", p.ID)
		}
		if p.TimeoutSec < 1 || p.TimeoutSec > 600 {
			return fmt.Errorf("来源 %s 的超时请填 1..600 秒", p.ID)
		}
	}
	// 默认来源指向被停用或不存在的插件不算错误：normalize 会把它置空，
	// 由前端选列表里的第一个；停用一个插件不该连带让整次保存失败。
	return nil
}

// validPluginID 限定来源标识的字符集：它会出现在 URL 查询参数和配置里。
func validPluginID(s string) bool {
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
