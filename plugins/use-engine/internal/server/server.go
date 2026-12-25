// Package server 提供 USE 的 HTTP 接口：管理面板、OpenAI 兼容入口与内嵌前端页面。
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/config"
	"unionstudio-plugin/plugins/use-engine/internal/engine"
	"unionstudio-plugin/plugins/use-engine/internal/hub"
	"unionstudio-plugin/plugins/use-engine/internal/model"
	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
	"unionstudio-plugin/plugins/use-engine/internal/web"
)

// Server 提供 REST 接口和内嵌的前端页面。
type Server struct {
	cfgPath string
	version string
	commit  string
	builtAt string
	started time.Time

	mu  sync.Mutex
	cfg config.Config
	// publicListen 是界面上该露出的地址。跑在内核里时监听归内核，
	// 引擎自己的 listen 只是老形态的遗留值，照它显示会指向一个没人监听的端口。
	publicListen string

	mgr *engine.Manager
	// hubs 是全部模型库来源：内置魔塔 + 配置里加载的外部社区插件。
	hubs *hub.Registry
	dl   *hub.Downloads

	// params 按模型保存加载参数（默认一套 + 若干命名预设），文件与 config.json 同目录。
	params *paramsStore
	// favs 收藏的模型路径，同样与 config.json 同目录。
	favs *favStore
	// recent 最近加载过的模型，用来支持「按最近使用」排序。
	recent *recentStore

	runtimes []engine.Runtime

	// logos 缓存发布方商标，免得每次刷检索列表都把同一个组织问一遍。
	logoMu sync.Mutex
	logos  map[string]string
}

// New 创建服务实例；cfgPath 决定各类旁路文件的存放目录，页面由 internal/web 渲染。
func New(cfgPath string, cfg config.Config, mgr *engine.Manager, version, commit, builtAt string) *Server {
	mgr.SetCapacityLevel(engine.ParseLevel(cfg.CapacityLevel))
	// 下载队列必须先于来源列表建出来：每个插件的宿主通道要挂在这条队列上，
	// 没有队列插件就没法把文件下到模型目录里。
	dl := hub.NewDownloads(2)
	dl.SetRootDir(downloadRoot(cfg))
	reg := hub.NewRegistry()
	srcs, containers := buildSources(cfg, filepath.Dir(cfgPath), dl)
	reg.Replace(srcs, containers, cfg.HubDefault)
	return &Server{
		cfgPath: cfgPath,
		version: version,
		commit:  commit,
		builtAt: builtAt,
		started: time.Now(),
		cfg:     cfg,
		mgr:     mgr,
		hubs:    reg,
		dl:      dl,
		params:  newParamsStore(cfgPath),
		favs:    newFavStore(cfgPath),
		recent:  newRecentStore(cfgPath),
	}
}

// buildSources 组装来源与容器：全部来自配置里的插件，没有内置特权来源。
// 停用的插件不加载；探测失败不摘掉它，界面上能看到「哪条配置没加载起来」，改完保存即可生效。
//
// 插件是分层的：容器（第一层）只读清单、不起进程，它决定界面上有没有那一页；
// 来源（第二层）挂在容器上，容器没装或没启用时来源不起进程，只留一条原因——
// 让「装了来源却什么也没出现」有一个能读到的解释。
func buildSources(cfg config.Config, cfgDir string, dl *hub.Downloads) ([]hub.Source, []hub.ContainerInfo) {
	srcs := make([]hub.Source, 0, len(cfg.HubPlugins))
	containers := make([]hub.ContainerInfo, 0, 1)
	// ready 记第一层此刻能不能用：装上了且没停用。第二层据此决定是否加载。
	ready := make(map[string]bool, 2)
	names := make(map[string]string, 2)
	for _, p := range cfg.HubPlugins {
		dir := packDir(p, cfgDir)
		// 先读清单判断角色。清单读不出来时退回配置里记着的 kind（安装/种子时写过），
		// 这样「装了容器又删掉 plugins/hub」也能报成「容器没加载」，
		// 而不是凭空多出一个加载失败的来源。
		var m hub.Manifest
		var mErr error
		if dir != "" {
			m, mErr = hub.ReadManifest(dir)
		}
		kind := p.Kind
		if mErr == nil {
			kind = m.Kind
		}
		if kind != hub.KindRepoContainer {
			continue
		}
		c := hub.ReadContainer(p.ID, dir, p.Name)
		if p.Disabled {
			// 停用不是错误：容器留在列表里，只是不渲染页面。
			c.Loaded = false
			c.Error = ""
		} else if c.Error != "" {
			c.Loaded = false
		}
		containers = append(containers, c)
		ready[p.ID] = !p.Disabled && c.Loaded
		name := p.Name
		if name == "" && mErr == nil {
			name = m.Name
		}
		names[p.ID] = name
	}
	for _, p := range cfg.HubPlugins {
		dir := packDir(p, cfgDir)
		var m hub.Manifest
		var mErr error
		if dir != "" {
			m, mErr = hub.ReadManifest(dir)
		}
		kind := p.Kind
		if mErr == nil {
			kind = m.Kind
		}
		if kind == hub.KindRepoContainer {
			continue
		}
		if p.Disabled {
			continue
		}
		cmd, args := pluginCommand(p, cfgDir)
		spec := hub.PluginSpec{
			ID:         p.ID,
			Name:       p.Name,
			Command:    cmd,
			Args:       args,
			Env:        p.Env,
			Config:     p.Config,
			Token:      p.Token,
			TimeoutSec: p.TimeoutSec,
		}
		if mErr == nil {
			spec.Kind = m.Kind
			spec.Container = m.Container
			spec.UIMode = m.UI.Mode
			// 插槽声明随来源描述交给界面；界面没有这份元数据就无法插入任何东西。
			spec.Contributes = m.Contributes
			// 包里带了视图就告诉界面：这一家的结果由它自己画。
			spec.View = hub.HasView(dir)
		}
		ps := hub.NewPluginSource(spec)
		// 每个插件挂一条只属于自己的宿主通道：插件经它提交下载、查自己的任务，
		// 队列与来源上下文都由这条通道注入，插件自己接触不到磁盘和别家的任务。
		ps.SetHost(hub.NewHost(dl, spec))
		// 包形态的插件先读清单：声明了本期不支持的自定义界面就不起进程，
		// 但来源留在列表里带原因，用户才知道自己装的东西为什么没生效；
		// 清单读不出来按现状走探测，错误会由探测给出更具体的信息。
		if mErr == nil {
			if reason := m.BlockReason(); reason != "" {
				ps.Block(reason)
				srcs = append(srcs, ps)
				continue
			}
			if need := unmetContainer(m, spec.Container, ready, names); need != "" {
				ps.Block(need)
				srcs = append(srcs, ps)
				continue
			}
		}
		// 探测只是问一句「你能干什么」，超时给短一点，别拖慢启动。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = ps.Probe(ctx)
		cancel()
		srcs = append(srcs, ps)
	}
	return srcs, containers
}

// unmetContainer 返回「这层依赖没就绪」的原因；都就绪时返回空。
// container 是清单里显式写的挂载点，requires 是通用依赖，两者都要满足。
func unmetContainer(m hub.Manifest, container string, ready map[string]bool, names map[string]string) string {
	want := append([]string(nil), m.Requires...)
	if container != "" {
		want = append(want, container)
	}
	for _, id := range want {
		if id == "" || ready[id] {
			continue
		}
		if names[id] != "" {
			return "依赖的仓库容器没有就绪：" + names[id]
		}
		return "依赖的仓库容器没有就绪：" + id
	}
	return ""
}

// packDir 把配置里的插件目录解析成绝对路径；命令式条目返回空。
func packDir(p config.HubPlugin, cfgDir string) string {
	if strings.TrimSpace(p.Dir) == "" {
		return ""
	}
	if filepath.IsAbs(p.Dir) {
		return filepath.Clean(p.Dir)
	}
	return filepath.Join(cfgDir, filepath.FromSlash(p.Dir))
}

// downloadRoot 是插件下载的落盘根目录：设置里指定的下载位置优先，没填就用第一个模型目录。
func downloadRoot(cfg config.Config) string {
	if dir := strings.TrimSpace(cfg.DownloadDir); dir != "" {
		return dir
	}
	if len(cfg.ModelDirs) > 0 {
		return cfg.ModelDirs[0]
	}
	return ""
}

// pluginCommand 算出插件该执行什么：
// 打包形态是 <配置目录>/<Dir>/<Entry>，老形态走命令名解析。
func pluginCommand(p config.HubPlugin, cfgDir string) (string, []string) {
	if p.Dir != "" {
		entry := p.Entry
		if entry == "" {
			if m, err := hub.ReadManifest(filepath.Join(cfgDir, filepath.FromSlash(p.Dir))); err == nil {
				entry = m.Entry
			}
		}
		if entry != "" {
			return filepath.Join(cfgDir, filepath.FromSlash(p.Dir), filepath.FromSlash(entry)), p.Args
		}
	}
	return resolvePluginCommand(p.Command), p.Args
}

// resolvePluginCommand 让配置里只写文件名（如 unionstudio-hub-modelscope.exe）
// 也能找到随程序一起发布的插件：先看引擎所在目录，找不到再交给 PATH。
// 这样整个目录挪到别的机器上，插件路径不会失效。
func resolvePluginCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || filepath.IsAbs(cmd) || strings.ContainsAny(cmd, `/\:`) {
		return cmd
	}
	exe, err := os.Executable()
	if err != nil {
		return cmd
	}
	p := filepath.Join(filepath.Dir(exe), cmd)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return cmd
}

// DetectRuntimes 读取（或重新探测）本机运行时。force=false 时走缓存，
// 不会为了识别运行时去起一堆 llama-server --version 子进程。
func (s *Server) DetectRuntimes(force bool) {
	s.mu.Lock()
	configured := s.cfg.LlamaServer
	dirs := append([]string(nil), s.cfg.RuntimeDirs...)
	s.mu.Unlock()
	list := engine.DetectCached(filepath.Dir(s.cfgPath), configured, dirs, force)
	s.AdoptRuntimes(list)
}

// AdoptRuntimes 接收一份已经探测好的运行时列表，并挑出实际使用的那个。
// 只认用户明确选过的那一份（写在 config.llama_server 里）：列表里分数最高
// 不等于「他要用它」，所以这里不再自动挑一个塞进去。没有明确选择就留空，
// 加载模型前的界面会提示去列表里点选。
func (s *Server) AdoptRuntimes(list []engine.Runtime) {
	s.mu.Lock()
	s.runtimes = list
	configured := s.cfg.LlamaServer
	s.mu.Unlock()
	if rt, ok := engine.Pick(list, configured); ok {
		s.mgr.SetRuntime(rt)
		return
	}
	// 没选、或选中的那份已经不在列表里：清掉内存里的运行时，
	// 否则界面显示“没有运行时”，加载模型时却又跑去用一个不该用的旧路径。
	s.mgr.SetRuntime(engine.Runtime{})
}

// routeDef 是一条接口定义。方法单独存一个字段，
// 独立运行时拼成 "GET /api/x"，挂到内核时分别填 Route.Method / Route.Pattern。
type routeDef struct {
	method  string
	pattern string
	h       http.HandlerFunc
}

// routeDefs 是接口表的唯一来源：独立运行与内核挂载都从这里取。
//
// 与内核同名的三条（status / config / downloads）改用 /api/engine 前缀：
// 内核自己也占着 /api/status、/api/config、/api/downloads，挂在同一个 mux 上
// 会直接 panic（重复注册），前缀也让「这是引擎的接口」一眼可辨。
func (s *Server) routeDefs() []routeDef {
	return []routeDef{
		{http.MethodGet, "/api/engine/status", s.handleStatus},
		{http.MethodGet, "/api/models", s.handleModels},
		{http.MethodGet, "/api/models/one", s.handleModelOne},
		{http.MethodGet, "/api/models/detail", s.handleModelDetail},
		{http.MethodGet, "/api/models/params", s.handleModelParams},
		{http.MethodPost, "/api/models/params", s.handleSaveModelParams},
		{http.MethodGet, "/api/models/favorites", s.handleFavorites},
		{http.MethodPost, "/api/models/favorites", s.handleSetFavorite},
		{http.MethodGet, "/api/runtimes", s.handleRuntimes},
		{http.MethodPost, "/api/runtimes/select", s.handleRuntimeSelect},
		{http.MethodGet, "/api/instances", s.handleInstances},
		{http.MethodPost, "/api/instances", s.handleLoad},
		{http.MethodPost, "/api/instances/batch", s.handleBatch},
		{http.MethodDelete, "/api/instances/{id}", s.handleRemove},
		{http.MethodGet, "/api/instances/{id}/logs", s.handleLogs},
		{http.MethodGet, "/api/hub/sources", s.handleHubSources},
		// 页面归插件：容器包里带 page.html 时，界面从这里取它；来源带视图时从这里取 view.js。
		{http.MethodGet, "/api/hub/page", s.handleHubPage},
		{http.MethodGet, "/api/hub/view/{id}/{name}", s.handleHubView},
		{http.MethodGet, "/api/hub/plugins", s.handlePluginsList},
		{http.MethodPost, "/api/hub/plugins/install", s.handlePluginInstall},
		{http.MethodDelete, "/api/hub/plugins/{id}", s.handlePluginRemove},
		{http.MethodPost, "/api/hub/plugins/{id}/config", s.handlePluginConfig},
		{http.MethodPost, "/api/hub/plugins/{id}/toggle", s.handlePluginToggle},
		{http.MethodPost, "/api/hub/plugins/{id}/op", s.handlePluginOp},
		{http.MethodGet, "/api/hub/search", s.handleHubSearch},
		{http.MethodGet, "/api/hub/logo", s.handleHubLogo},
		{http.MethodGet, "/api/hub/siblings", s.handleHubSiblings},
		{http.MethodGet, "/api/hub/detail", s.handleHubDetail},
		{http.MethodGet, "/api/hub/files", s.handleHubFiles},
		{http.MethodGet, "/api/hub/downloads", s.handleDownloads},
		{http.MethodPost, "/api/hub/downloads", s.handleDownloadStart},
		{http.MethodPost, "/api/hub/downloads/{id}/cancel", s.handleDownloadCancel},
		{http.MethodPost, "/api/hub/downloads/{id}/delete", s.handleDownloadDelete},
		{http.MethodDelete, "/api/hub/downloads", s.handleDownloadClean},
		{http.MethodGet, "/api/engine/config", s.handleGetConfig},
		{http.MethodPost, "/api/engine/config", s.handlePostConfig},
		{http.MethodGet, "/api/engine/config/export", s.handleExportConfig},
		{http.MethodPost, "/api/engine/config/import", s.handleImportConfig},
		{http.MethodPost, "/api/dialog/folder", s.handlePickFolder},
		// OpenAI 兼容入口：服务由 USE 自己常驻提供，模型必须先在界面或 API 加载。
		{http.MethodGet, "/v1/models", s.handleV1Models},
		{http.MethodGet, "/v1/models/{id}", s.handleV1Model},
		{http.MethodPost, "/v1/chat/completions", s.handleV1Proxy},
		{http.MethodPost, "/v1/completions", s.handleV1Proxy},
		{http.MethodPost, "/v1/embeddings", s.handleV1Proxy},
		// 探活：客户端和脚本常打这里确认"入口活着"，与有没有加载模型无关。
		{http.MethodGet, "/health", s.handleV1Health},
	}
}

// Handler 返回独立运行时的完整路由表（含内嵌页面）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, d := range s.routeDefs() {
		mux.HandleFunc(d.method+" "+d.pattern, d.h)
	}
	mux.HandleFunc("GET /", s.handleIndex)
	return withCORS(mux)
}


// withCORS 让浏览器里的网页直接调这个本地入口。
//
// 没有这一层，任何从 http://localhost:3000 这类页面发起的 fetch 都会被浏览器
// 以"缺少 Access-Control-Allow-Origin"拦掉——而网页版聊天前端、自写的小工具
// 恰恰是最常见的调用方式。本地服务不涉及凭据，放开来源即可。
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-Requested-With, X-Use-Model")
		h.Set("Access-Control-Expose-Headers", "X-Use-Model, Content-Type")
		h.Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	// 先渲染到内存再写响应：模板出错时还能给出 500，而不是吐半页再补错误。
	var buf bytes.Buffer
	page := web.Page{Title: "UnionStudioEngine", Version: s.version}
	if err := web.Render(&buf, "index.html", page); err != nil {
		http.Error(w, "页面渲染失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	rt := s.mgr.Runtime()
	insts := s.mgr.Snapshot()
	loaded := 0
	for _, i := range insts {
		if i.State == engine.StateReady {
			loaded++
		}
	}
	hubOffline, hubMsg := false, ""
	if def := s.hubs.Default(); def != nil {
		hubOffline, hubMsg = def.Offline(), def.OfflineMsg()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       s.version,
		"commit":        s.commit,
		"build_time":    s.builtAt,
		"listen":        s.publicAddr(cfg.Listen),
		"uptime_sec":    int(time.Since(s.started).Seconds()),
		"model_dirs":    cfg.ModelDirs,
		"download_dir":  cfg.DownloadDir,
		"max_instances": cfg.MaxInstances,
		"loaded":        loaded,
		// 硬件只给概览卡用，探测结果缓存一分钟，不会每两秒起一次 nvidia-smi。
		"hardware": cachedHardware(),
		// 连不上模型社区时这里为 true：仓库页据此提示，本地功能完全不受影响。
		"hub_offline": hubOffline,
		"hub_msg":     hubMsg,
		"hub_source":  s.hubs.DefaultID(),
		"hub_sources": s.hubs.List(),
		"runtime": map[string]any{
			"path":    rt.Path,
			"name":    rt.Name,
			"backend": rt.Backend,
			"version": rt.Version,
			"ok":      rt.OK,
			"err":     rt.Err,
		},
	})
}

// modelRow 是模型库里的一行：扫描到的元数据 + 运行状态 + 收藏 + 最近使用。
type modelRow struct {
	model.Entry
	Loaded    string            `json:"loaded"`
	Progress  int               `json:"progress,omitempty"` // 仅加载中有意义：0-100
	Phase     string            `json:"phase,omitempty"`
	Fav       bool              `json:"fav"`
	Recent    int64             `json:"recent,omitempty"`
	Instances []engine.Instance `json:"instances,omitempty"` // 同一个文件已加载的实例，可能多份
}

// libraryQuery 是模型库列表的查询条件。过滤、排序、分页都放在服务端做，
// 大目录下浏览器只拿到当前页，不用把几千条全塞进去再自己筛。
type libraryQuery struct {
	Q      string
	Filter string // all / vision / loaded / starred / broken
	Sort   string // name / size / ctx / recent / quant
	Offset int
	Limit  int
	Pin    bool
}

func parseLibraryQuery(r *http.Request) libraryQuery {
	v := r.URL.Query()
	q := libraryQuery{
		Q:      strings.TrimSpace(v.Get("q")),
		Filter: strings.ToLower(strings.TrimSpace(v.Get("filter"))),
		Sort:   strings.ToLower(strings.TrimSpace(v.Get("sort"))),
	}
	switch q.Filter {
	case "vision", "loaded", "starred", "broken", "recent":
	default:
		q.Filter = "all"
	}
	switch q.Sort {
	case "size", "ctx", "recent", "quant":
	default:
		q.Sort = "name"
	}
	q.Offset, _ = strconv.Atoi(v.Get("offset"))
	q.Limit, _ = strconv.Atoi(v.Get("limit"))
	if q.Offset < 0 {
		q.Offset = 0
	}
	// limit=0 表示不限（兼容不带参数的老调用方）；单页最多 500 条。
	if q.Limit < 0 {
		q.Limit = 0
	}
	if q.Limit > 500 {
		q.Limit = 500
	}
	q.Pin = v.Get("pin") == "1" || q.Filter == "starred"
	return q
}

func (s *Server) scanModels() ([]string, []model.Entry, error) {
	s.mu.Lock()
	dirs := append([]string(nil), s.cfg.ModelDirs...)
	s.mu.Unlock()

	// /v1/models 经常被 OpenAI 客户端在每次请求前问一遍，目录里几千个文件时
	// 每次都全盘 stat 很浪费，也拖慢首字延迟。按"目录列表"做键缓存 10 秒：
	// 改目录立刻生效，目录里的文件增删最多晚 10 秒反映出来。
	key := strings.Join(dirs, "|")
	scanCache.mu.Lock()
	defer scanCache.mu.Unlock()
	if scanCache.key == key && time.Since(scanCache.at) < 10*time.Second {
		return scanCache.dirs, scanCache.ents, nil
	}
	ents, err := model.Scan(dirs)
	if err != nil {
		return dirs, ents, err
	}
	scanCache.key, scanCache.dirs, scanCache.ents, scanCache.at = key, dirs, ents, time.Now()
	return dirs, ents, nil
}

// modelScanCache 是模型目录扫描的短缓存。
var scanCache struct {
	mu   sync.Mutex
	at   time.Time
	key  string
	dirs []string
	ents []model.Entry
}

// loadedInfo 返回 模型键 → 状态，以及加载中实例的百分比。
// 只算真正占着显存的实例，崩溃和已停止的不算。
// 同一个文件可能加载了多份，列表上只给一个状态：就绪优先于加载中，
// 进度取所有同文件实例里的最大值，免得一份刚开加载就把"已就绪"顶掉。
func (s *Server) loadedInfo() (map[string]string, map[string]int, map[string]string) {
	states := map[string]string{}
	prog := map[string]int{}
	phase := map[string]string{}
	for _, inst := range s.mgr.Snapshot() {
		if inst.State != engine.StateStarting && inst.State != engine.StateReady {
			continue
		}
		k := model.Key(inst.ModelPath)
		if inst.State == engine.StateReady || states[k] == "" {
			states[k] = inst.State
			phase[k] = inst.Phase
		}
		if inst.Progress > prog[k] {
			prog[k] = inst.Progress
		}
	}
	return states, prog, phase
}

// loadedMap 只要状态的地方用它，兼容旧调用。
func (s *Server) loadedMap() map[string]string {
	st, _, _ := s.loadedInfo()
	return st
}

// instancesOf 列出落在同一份模型文件上的实例，最新启动的排在前面。
// 同一个文件可以加载多份（换运行时、换参数），详情页据此逐条展示。
func (s *Server) instancesOf(paths ...string) []engine.Instance {
	want := map[string]bool{}
	for _, p := range paths {
		if p != "" {
			want[model.Key(p)] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	var out []engine.Instance
	for _, inst := range s.mgr.Snapshot() {
		if want[model.Key(inst.ModelPath)] {
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt > out[j].StartedAt })
	return out
}

// entryHasPath 判断 key 是不是这条记录的某个位置：同一份模型可能同时存在于
// 多个目录，合并成一条后，任何一个副本路径都应该能打开它的详情。
func entryHasPath(e model.Entry, key string) bool {
	if key == "" {
		return false
	}
	if model.Key(e.Path) == key {
		return true
	}
	for _, p := range e.Paths {
		if model.Key(p) == key {
			return true
		}
	}
	return false
}

// firstNonZero 在记录的所有位置里找第一个有值的结果。模型从哪个副本路径加载
// 都算"已加载"——合并之后只看主路径会漏掉状态。
func firstNonZero[V comparable](e model.Entry, m map[string]V) V {
	var zero V
	if v, ok := m[model.Key(e.Path)]; ok && v != zero {
		return v
	}
	for _, p := range e.Paths {
		if v, ok := m[model.Key(p)]; ok && v != zero {
			return v
		}
	}
	return zero
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	dirs, entries, err := s.scanModels()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	loaded, prog, phase := s.loadedInfo()
	favKeys := s.favs.Keys()
	recent := s.recent.All()

	// 统计口径永远是全量：筛选只影响列表，不影响「共 N 个模型」这些数字。
	var totalSize int64
	var vision, broken, favN, loadedN, recentN int
	for _, e := range entries {
		totalSize += e.Size
		if e.Vision {
			vision++
		}
		if e.Err != "" {
			broken++
		}
		if firstNonZero(e, favKeys) {
			favN++
		}
		if firstNonZero(e, loaded) != "" {
			loadedN++
		}
		if firstNonZero(e, recent) != 0 {
			recentN++
		}
	}

	q := parseLibraryQuery(r)
	matched := make([]model.Entry, 0, len(entries))
	for _, e := range entries {
		if !model.Matches(e, q.Q) {
			continue
		}
		switch q.Filter {
		case "vision":
			if !e.Vision {
				continue
			}
		case "broken":
			if e.Err == "" {
				continue
			}
		case "loaded":
			if firstNonZero(e, loaded) == "" {
				continue
			}
		case "starred":
			if !firstNonZero(e, favKeys) {
				continue
			}
		case "recent":
			if firstNonZero(e, recent) == 0 {
				continue
			}
		}
		matched = append(matched, e)
	}
	var pinned map[string]bool
	if q.Pin {
		pinned = favKeys
	}
	model.SortBy(matched, q.Sort, recent, pinned)

	page, hasMore := model.Page(matched, q.Offset, q.Limit)
	rows := make([]modelRow, 0, len(page))
	for _, e := range page {
		rows = append(rows, modelRow{
			Entry:    e,
			Loaded:   firstNonZero(e, loaded),
			Progress: firstNonZero(e, prog),
			Phase:    firstNonZero(e, phase),
			Fav:      firstNonZero(e, favKeys),
			Recent:   firstNonZero(e, recent),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"models":    rows,
		"dirs":      dirs,
		"total":     len(matched),
		"total_all": len(entries),
		"offset":    q.Offset,
		"limit":     q.Limit,
		"has_more":  hasMore,
		"filter":    q.Filter,
		"sort":      q.Sort,
		"q":         q.Q,
		// total_size 保持全量口径，界面上「总占用」不该随筛选变化。
		"total_size": totalSize,
		"stats": map[string]any{
			"total":      len(entries),
			"total_size": totalSize,
			"loaded":     loadedN,
			"vision":     vision,
			"fav":        favN,
			"recent":     recentN,
			"broken":     broken,
			"dirs":       dirs,
		},
	})
}

// handleModelOne 返回单个模型的当前状态（含收藏、运行状态），给详情页用。
func (s *Server) handleModelOne(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSpace(r.URL.Query().Get("path"))
	if p == "" {
		writeErr(w, http.StatusBadRequest, "path 不能为空")
		return
	}
	key := model.Key(p)
	_, entries, err := s.scanModels()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, e := range entries {
		if !entryHasPath(e, key) {
			continue
		}
		loaded, prog, phase := s.loadedInfo()
		writeJSON(w, http.StatusOK, modelRow{
			Entry:     e,
			Loaded:    firstNonZero(e, loaded),
			Progress:  firstNonZero(e, prog),
			Phase:     firstNonZero(e, phase),
			Fav:       firstNonZero(e, s.favs.Keys()),
			Recent:    firstNonZero(e, s.recent.All()),
			Instances: s.instancesOf(append([]string{e.Path}, e.Paths...)...),
		})
		return
	}
	writeErr(w, http.StatusNotFound, "这个模型不在任何已配置的目录里，可能已经被移动或删除")
}

func (s *Server) handleFavorites(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"paths": s.favs.Paths()})
}

func (s *Server) handleSetFavorite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, http.StatusBadRequest, "path 不能为空")
		return
	}
	// 收藏记的是「这个文件现在还在」：路径写错或模型被删掉的记录一旦存进去，
	// 列表里会多一条点不开的条目，统计也跟着虚高。
	if body.On {
		if st, err := os.Stat(body.Path); err != nil || st.IsDir() {
			writeErr(w, http.StatusBadRequest, "模型文件不存在，不能收藏")
			return
		}
	}
	paths, err := s.favs.Set(body.Path, body.On)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "收藏保存失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paths": paths, "count": len(paths)})
}

func (s *Server) handleModelDetail(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSpace(r.URL.Query().Get("path"))
	if p == "" {
		writeErr(w, http.StatusBadRequest, "path 不能为空")
		return
	}
	abs, err := filepath.Abs(p)
	if err != nil || !strings.EqualFold(filepath.Ext(abs), ".gguf") {
		writeErr(w, http.StatusBadRequest, "不是有效的 GGUF 路径")
		return
	}
	meta, err := model.ParseFile(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "解析失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

// modelBaseInfo 返回模型的体积、层数、训练上下文。优先用扫描缓存，
// 不在扫描目录里的模型（手动填的路径）直接读一遍文件头。
func (s *Server) modelBaseInfo(abs string) (size int64, blocks, ctx int) {
	if _, ents, err := s.scanModels(); err == nil {
		for _, e := range ents {
			if strings.EqualFold(e.Path, abs) {
				return e.Size, e.Blocks, e.Ctx
			}
		}
	}
	if meta, mErr := model.ParseFile(abs); mErr == nil {
		return meta.Size, meta.BlockCount, meta.ContextSize
	}
	return 0, 0, 0
}

// recommendFor 给出某个模型的推荐参数（含自动找到的视觉投影）。
func (s *Server) recommendFor(abs string) engine.Params {
	size, blocks, ctx := s.modelBaseInfo(abs)
	rec := engine.Recommend(size, blocks, ctx, cachedHardware())
	if mm := engine.FindMMProj(abs); mm != "" {
		rec.MMProj = mm
	}
	return rec
}

// quickParams 汇总「点一下就跑」要用的参数：用户存过的默认套 > 本机推荐。
// 快速加载、批量加载都走这里，保证同一条模型在哪儿点都是同一套参数。
func (s *Server) quickParams(abs string, preset string) (engine.Params, string) {
	if strings.TrimSpace(preset) != "" {
		if v, ok := s.params.Preset(abs, preset); ok {
			return v, "preset"
		}
	}
	if v, ok := s.params.Get(abs); ok {
		return v, "saved"
	}
	return s.recommendFor(abs), "recommend"
}

// handleModelParams 返回某个模型的推荐参数、已保存参数（默认套 + 命名预设）
// 和本机硬件概况。前端打开加载对话框时先拉一次，用推荐值预填表单。
func (s *Server) handleModelParams(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSpace(r.URL.Query().Get("path"))
	if p == "" {
		writeErr(w, http.StatusBadRequest, "path 不能为空")
		return
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "路径非法")
		return
	}
	// 视觉投影文件不能单独加载，只能作为主模型的 --mmproj 参数。
	// 模型库已经不给它出卡片了，这里再挡一道，免得直接调接口的人配出一个
	// “自己给自己当视觉投影”的加载参数。
	if model.IsProjector(abs) {
		writeErr(w, http.StatusBadRequest, "这是视觉投影文件（mmproj），不能单独启动，请选择它对应的主模型")
		return
	}

	hw := cachedHardware()
	rec := s.recommendFor(abs)

	hasSaved, names, presets := s.params.List(abs)
	resp := map[string]any{
		"path":         abs,
		"recommend":    rec,
		"hardware":     hw,
		"has_saved":    hasSaved,
		"presets":      presets,
		"preset_names": names,
	}
	if saved, ok := s.params.Get(abs); ok {
		resp["saved"] = saved
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSaveModelParams 单独保存/删除某个模型的参数，不必真的加载一次。
// name 为空表示默认套（点「加载」时用的那套），否则是该名字的命名预设。
func (s *Server) handleSaveModelParams(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path   string         `json:"path"`
		Name   string         `json:"name"`
		Params *engine.Params `json:"params"` // null 表示删除
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		// 把真实原因带出来，否则类型不匹配也会被说成"JSON 不合法"，很难查。
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON："+err.Error())
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, http.StatusBadRequest, "path 不能为空")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name != "" && len([]rune(name)) > 40 {
		writeErr(w, http.StatusBadRequest, "预设名字不能超过 40 个字")
		return
	}
	if body.Params == nil {
		var err error
		if name == "" {
			err = s.params.Delete(body.Path)
		} else {
			err = s.params.DeletePreset(body.Path, name)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "清除失败: "+err.Error())
			return
		}
		_, names, presets := s.params.List(body.Path)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "cleared": true, "presets": presets, "preset_names": names,
		})
		return
	}
	v, err := body.Params.Normalize(body.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if name == "" {
		err = s.params.Put(body.Path, v)
	} else {
		err = s.params.PutPreset(body.Path, name, v)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	_, names, presets := s.params.List(body.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "name": name, "params": v,
		"presets": presets, "preset_names": names,
	})
}

func (s *Server) handleRuntimes(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		s.DetectRuntimes(true)
	}
	s.mu.Lock()
	list := append([]engine.Runtime(nil), s.runtimes...)
	s.mu.Unlock()
	cur := s.mgr.Runtime()
	writeJSON(w, http.StatusOK, map[string]any{"runtimes": list, "current": cur})
}

func (s *Server) handleRuntimeSelect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, http.StatusBadRequest, "请指定 llama-server 路径")
		return
	}
	// 只接受来自授权来源的可执行文件：这个接口会真的把文件当作程序跑起来
	// （--version），不能让它变成“给个路径就执行”的通道。
	s.mu.Lock()
	dirs := append([]string(nil), s.cfg.RuntimeDirs...)
	s.mu.Unlock()
	if !engine.LooksLikeServer(body.Path) {
		writeErr(w, http.StatusBadRequest, "这里只能选 llama-server 的可执行文件")
		return
	}
	if !engine.Authorized(body.Path, dirs) {
		writeErr(w, http.StatusBadRequest, "该路径不在任何已添加的运行时目录内，请先在上面的目录列表里添加它所在的目录")
		return
	}
	rt := engine.Probe(body.Path)
	if !rt.OK {
		writeErr(w, http.StatusBadRequest, "该文件不可用: "+rt.Err)
		return
	}
	s.mgr.SetRuntime(rt)
	s.mu.Lock()
	s.cfg.LlamaServer = rt.Path
	s.mu.Unlock()
	if err := s.saveConfig(); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rt)
}

// runtimeByPath 把加载请求里指定的运行时解析成 Probe 过的运行时。
// 不在已探测列表里的现场探一次；校验口径与「切换默认运行时」一致：
// 必须是 llama-server，且来自已添加的运行时目录——否则这个接口就成了
// 「给个路径就跑一个程序」的通道。
func (s *Server) runtimeByPath(p string) (engine.Runtime, error) {
	if !engine.LooksLikeServer(p) {
		return engine.Runtime{}, fmt.Errorf("运行时只能是 llama-server 的可执行文件")
	}
	s.mu.Lock()
	dirs := append([]string(nil), s.cfg.RuntimeDirs...)
	list := append([]engine.Runtime(nil), s.runtimes...)
	s.mu.Unlock()
	if !engine.Authorized(p, dirs) {
		return engine.Runtime{}, fmt.Errorf("该运行时不在任何已添加的运行时目录内，请先添加它所在的目录")
	}
	for _, rt := range list {
		if strings.EqualFold(rt.Path, p) {
			if !rt.OK {
				return rt, fmt.Errorf("该运行时不可用: %s", rt.Err)
			}
			return rt, nil
		}
	}
	rt := engine.Probe(p)
	if !rt.OK {
		return rt, fmt.Errorf("该运行时不可用: %s", rt.Err)
	}
	return rt, nil
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"instances": s.mgr.Snapshot()})
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	var req engine.LoadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	// 视觉投影文件不能单独加载，只能是主模型的 --mmproj 参数。
	if model.IsProjector(req.ModelPath) {
		writeErr(w, http.StatusBadRequest, "这是视觉投影文件（mmproj），不能单独启动，请选择它对应的主模型")
		return
	}
	// 快速加载/按预设加载：参数由服务端决定，请求体里的采样参数不参与，
	// 也不能顺手把推荐值写成用户的默认套。
	source := ""
	if src, abs, err := s.resolveParams(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	} else {
		source = src
		req.ModelPath = abs
	}
	// 指定了运行时就用它跑这一份实例；没指定则跟随全局默认运行时。
	if rp := strings.TrimSpace(req.RuntimePath); rp != "" {
		abs, err := filepath.Abs(rp)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "运行时路径非法")
			return
		}
		rt, err := s.runtimeByPath(abs)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		req.RuntimePath = rt.Path
		req.Runtime = rt
	}
	inst, err := s.mgr.Load(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 记一次「最近使用」：排序和收藏一起构成本地模型库的使用习惯。
	_ = s.recent.Mark(req.ModelPath)
	// 勾了「记住参数」才落盘；保存失败不影响本次加载，但要在响应里说清楚。
	var paramsErr string
	if req.Persist {
		if perr := s.params.Put(req.ModelPath, req.Params); perr != nil {
			paramsErr = "参数保存失败: " + perr.Error()
		}
	}
	// 返回快照：awaitReady 那边会持续改 State，直接把结构体编码出去是数据竞争。
	if snap, ok := s.mgr.SnapshotOne(inst.ID); ok {
		body := map[string]any{}
		if b, mErr := json.Marshal(snap); mErr == nil {
			_ = json.Unmarshal(b, &body)
		}
		body["params_source"] = source
		if req.Persist {
			body["params_saved"] = paramsErr == ""
		}
		if paramsErr != "" {
			body["params_error"] = paramsErr
		}
		writeJSON(w, http.StatusOK, body)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": inst.ModelName, "id": inst.ID, "state": engine.StateStarting, "params_source": source})
}

// resolveParams 处理「参数从哪儿来」。返回来源标记和归一化后的绝对路径。
// 没指定 use/preset 时原样返回，前端提交的字段自己说了算。
func (s *Server) resolveParams(req *engine.LoadRequest) (string, string, error) {
	if strings.TrimSpace(req.ModelPath) == "" {
		return "", "", fmt.Errorf("模型路径不能为空")
	}
	abs, err := filepath.Abs(req.ModelPath)
	if err != nil {
		return "", "", fmt.Errorf("模型路径非法: %w", err)
	}
	if req.Use != "quick" && strings.TrimSpace(req.Preset) == "" {
		return "", abs, nil
	}
	if req.Use == "quick" && strings.TrimSpace(req.Preset) != "" {
		return "", "", fmt.Errorf("use 和 preset 只能选一个")
	}
	v, src := s.quickParams(abs, strings.TrimSpace(req.Preset))
	if req.Preset != "" && src != "preset" {
		return "", "", fmt.Errorf("这个模型没有名为 %q 的参数预设", req.Preset)
	}
	req.Params = v
	// 快速加载不改动用户已保存的参数。
	req.Persist = false
	return src, abs, nil
}

// handleBatch 批量加载或批量卸载。
// 加载按顺序一个个来：并发起进程会同时抢显存，反而更容易失败。
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string   `json:"action"` // load / stop
		Paths  []string `json:"paths"`
		Use    string   `json:"use"` // load 时可选 quick
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if len(body.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "没有选中任何模型")
		return
	}
	if len(body.Paths) > 32 {
		writeErr(w, http.StatusBadRequest, "一次最多处理 32 个模型")
		return
	}
	type result struct {
		Path  string `json:"path"`
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
		Model string `json:"model,omitempty"`
		Port  int    `json:"port,omitempty"`
	}
	results := make([]result, 0, len(body.Paths))

	switch body.Action {
	case "load":
		for _, p := range body.Paths {
			if model.IsProjector(p) {
				results = append(results, result{Path: p, Error: "这是视觉投影文件，不能单独启动"})
				continue
			}
			req := engine.LoadRequest{ModelPath: p}
			if body.Use == "quick" {
				req.Use = "quick"
			}
			if _, _, err := s.resolveParams(&req); err != nil {
				results = append(results, result{Path: p, Error: err.Error()})
				continue
			}
			inst, err := s.mgr.Load(req)
			if err != nil {
				results = append(results, result{Path: p, Error: err.Error()})
				continue
			}
			_ = s.recent.Mark(req.ModelPath)
			results = append(results, result{Path: p, OK: true, Model: inst.ModelName, Port: inst.Port})
		}
	case "stop":
		for _, p := range body.Paths {
			key := model.Key(p)
			// 同一个文件可能有几份实例（不同运行时/参数），这里一次全停。
			var ids []string
			var name string
			for _, inst := range s.mgr.Snapshot() {
				if model.Key(inst.ModelPath) == key {
					ids = append(ids, inst.ID)
					if name == "" {
						name = inst.ModelName
					}
				}
			}
			if len(ids) == 0 {
				results = append(results, result{Path: p, Error: "这个模型没有在运行的实例"})
				continue
			}
			var firstErr error
			for _, id := range ids {
				if err := s.mgr.Remove(id); err != nil && firstErr == nil {
					firstErr = err
				}
			}
			if firstErr != nil {
				results = append(results, result{Path: p, Error: firstErr.Error()})
				continue
			}
			results = append(results, result{Path: p, OK: true, Model: name})
		}
	default:
		writeErr(w, http.StatusBadRequest, "action 只能是 load 或 stop")
		return
	}

	okN := 0
	for _, it := range results {
		if it.OK {
			okN++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results, "ok": okN, "failed": len(results) - okN,
	})
}

func (s *Server) handleRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.Remove(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if n <= 0 {
		n = 200
	}
	if n > 2000 {
		n = 2000
	}
	lines, err := s.mgr.Logs(id, n)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": id, "lines": lines})
}

// handleHubSources 列出全部模型库来源与容器，带各自的加载状态。
// 界面上的导航项（有没有「模型仓库」这一页）、来源下拉、以及出问题时的排查，
// 都用这一个接口。
func (s *Server) handleHubSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"containers": s.hubs.Containers(),
		"sources":    s.hubs.List(),
		"default":    s.hubs.DefaultID(),
	})
}

func (s *Server) handleHubDetail(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名，例如 Qwen/Qwen2.5-0.5B-Instruct-GGUF")
		return
	}
	src, err := s.hubSource(r)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	d, err := sourceDetail(ctx, src, repo)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	// 同族的其他仓库顺手带上：取不到就只影响「其他版本」这一块，详情照常返回。
	if det, ok := src.(hub.Detailer); ok {
		sibCtx, sibCancel := context.WithTimeout(r.Context(), 12*time.Second)
		if _, list, e := det.Siblings(sibCtx, repo); e == nil {
			d.Siblings = list
		}
		sibCancel()
	}
	writeJSON(w, http.StatusOK, d)
}

// sourceDetail 取仓库详情。来源不带详情能力时，用文件列表拼一个最小详情，
// 界面照样能列出文件并下载，而不是整块变空。
func sourceDetail(ctx context.Context, src hub.Source, repo string) (*hub.Detail, error) {
	if det, ok := src.(hub.Detailer); ok {
		d, err := det.Detail(ctx, repo)
		if err == nil {
			return d, nil
		}
		if !errors.Is(err, hub.ErrUnsupported) {
			return nil, err
		}
	}
	files, err := src.Files(ctx, repo)
	if err != nil {
		return nil, err
	}
	d := &hub.Detail{Repo: repo, DisplayName: repo, Format: "GGUF"}
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		d.DisplayName = repo[i+1:]
	}
	q := hub.Quant{Name: "全部文件"}
	for _, f := range files {
		q.Files = append(q.Files, hub.QFile{Name: f.Name, Size: f.Size})
		q.Size += f.Size
	}
	d.Quants = []hub.Quant{q}
	return d, nil
}

func (s *Server) handleHubSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "请输入检索关键词")
		return
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	src, err := s.hubSource(r)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, total, err := src.Search(ctx, q, size, page)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models": models, "query": q, "total": total, "page": page, "source": src.ID(),
	})
}

// handleHubSiblings 找同一模型的其他仓库版本：点进原始权重仓库时，
// 直接把能加载的 GGUF 版本递到用户面前，而不是让他自己回搜索框改词。
func (s *Server) handleHubSiblings(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	src, err := s.hubSource(r)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	det, ok := src.(hub.Detailer)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "base": repo, "models": []hub.Sibling{}})
		return
	}
	base, list, err := det.Siblings(ctx, repo)
	if errors.Is(err, hub.ErrUnsupported) {
		writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "base": repo, "models": []hub.Sibling{}})
		return
	}
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "base": base, "models": list})
}

// handleHubLogo 返回发布方（组织/用户）的商标地址，检索列表左侧优先显示它。
// 取不到不算错误：界面退回显示名字首字母。
func (s *Server) handleHubLogo(w http.ResponseWriter, r *http.Request) {
	owner := strings.TrimSpace(r.URL.Query().Get("owner"))
	if owner == "" {
		writeErr(w, http.StatusBadRequest, "请指定发布方")
		return
	}
	s.logoMu.Lock()
	if s.logos == nil {
		s.logos = map[string]string{}
	}
	v, ok := s.logos[owner]
	s.logoMu.Unlock()
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"owner": owner, "logo": v})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	logo := ""
	if src, err := s.hubSource(r); err == nil {
		if det, ok := src.(hub.Detailer); ok {
			if got, e := det.OrgAvatar(ctx, owner); e == nil {
				logo = got
			}
		}
	}
	s.logoMu.Lock()
	s.logos[owner] = logo
	s.logoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"owner": owner, "logo": logo})
}

func (s *Server) handleHubFiles(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	src, err := s.hubSource(r)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	files, err := src.Files(ctx, repo)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "files": files, "source": src.ID()})
}

func (s *Server) handleDownloadStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
		Repo   string `json:"repo"`
		File   string `json:"file"`
		Dir    string `json:"dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	s.mu.Lock()
	dirs := append([]string(nil), s.cfg.ModelDirs...)
	preferred := s.cfg.DownloadDir
	s.mu.Unlock()
	if body.Dir == "" {
		// 优先用设置里指定的下载位置；没填就落到第一个模型目录。
		if preferred != "" {
			body.Dir = preferred
		} else if len(dirs) > 0 {
			body.Dir = dirs[0]
		} else {
			writeErr(w, http.StatusBadRequest, "请先在设置里配置模型目录或下载位置")
			return
		}
	}
	dir, err := filepath.Abs(body.Dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "下载目录非法")
		return
	}
	if !safeUnder(dir, dirs) {
		writeErr(w, http.StatusBadRequest, "下载目录必须是已配置的模型目录及其子目录")
		return
	}
	name := filepath.Base(body.File)
	repo := strings.Trim(strings.TrimSpace(body.Repo), "/")
	if repo == "" || name == "" || name == "." || name == ".." {
		writeErr(w, http.StatusBadRequest, "仓库名和文件名不能为空")
		return
	}
	if strings.ContainsAny(repo, `\:`) || strings.Contains(repo, "..") {
		writeErr(w, http.StatusBadRequest, "非法的仓库名")
		return
	}
	dest := filepath.Join(dir, filepath.FromSlash(repo), name)
	// repo 是远端字符串，可能带 .. 段；落盘路径必须仍在这个模型目录里。
	if !safeUnder(dest, []string{dir}) {
		writeErr(w, http.StatusBadRequest, "非法的仓库名，下载路径超出了目标目录")
		return
	}
	src, err := s.hubs.Get(strings.TrimSpace(body.Source))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.dl.Start(src, repo, body.File, dest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.dl.List()})
}

func (s *Server) handleDownloadCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.dl.Cancel(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDownloadClean(w http.ResponseWriter, r *http.Request) {
	s.dl.Clean()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": s.dl.List()})
}

// handleDownloadDelete 删掉一条下载任务，并把这次下载落下的文件一起清走。
// 只动这条任务自己的目标文件与同基线的分片，不碰同目录下别的模型。
// 先删文件再摘记录：文件删不掉时任务还在列表里，用户可以重试或先取消。
func (s *Server) handleDownloadDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.dl.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "任务不存在，可能已被清理")
		return
	}
	if job.State == "running" {
		writeErr(w, http.StatusBadRequest, "任务还在下载，先取消再删")
		return
	}
	s.mu.Lock()
	roots := append([]string(nil), s.cfg.ModelDirs...)
	if s.cfg.DownloadDir != "" {
		roots = append(roots, s.cfg.DownloadDir)
	}
	s.mu.Unlock()
	removed, err := removeDownloadFile(job.Dest, roots)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.dl.Remove(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed, "jobs": s.dl.List()})
}

// shardPattern 匹配 llama.cpp 的分片后缀，例如 -00001-of-00003.gguf。
var shardPattern = regexp.MustCompile(`-\d{5}-of-\d{5}(\.gguf)$`)

func shardBase(name string) string {
	return shardPattern.ReplaceAllString(name, "$1")
}

// removeDownloadFile 删除目标文件及同目录、同基线的分片；目录空了顺手删掉。
// roots 是允许删除的范围（模型目录 + 下载位置），范围外一律拒绝。
func removeDownloadFile(dest string, roots []string) (int, error) {
	if strings.TrimSpace(dest) == "" {
		return 0, fmt.Errorf("这条任务没有记录落盘路径")
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return 0, fmt.Errorf("路径非法")
	}
	if !safeUnder(abs, roots) {
		return 0, fmt.Errorf("文件不在模型目录内，已拒绝删除")
	}
	dir := filepath.Dir(abs)
	base := shardBase(filepath.Base(abs))
	names := []string{filepath.Base(abs)}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			if shardBase(e.Name()) == base {
				names = append(names, e.Name())
			}
		}
	}
	removed := 0
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return removed, fmt.Errorf("删除 %s 失败：%v", n, err)
		}
		removed++
	}
	// 仓库目录空了就往上逐级删，直到碰到模型根目录为止；非空时 os.Remove 失败，停手即可。
	for d := dir; !isRootDir(d, roots); {
		if err := os.Remove(d); err != nil {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return removed, nil
}

// isRootDir 报告 dir 是否就是某个允许范围的根，根目录本身不能删。
func isRootDir(dir string, roots []string) bool {
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		if abs, err := filepath.Abs(r); err == nil && pathutil.Equal(abs, dir) {
			return true
		}
	}
	return false
}

// ---------- 配置导出 ----------

// ExportSchema 是导出文件里 config 段的结构版本。字段改名、删除或语义变化时 +1；
// 只新增可选字段不用动，导入端可以忽略不认识的字段。
const ExportSchema = 1

// exportMeta 说明这份配置产自哪个产品、哪个构建，供导入时判断能不能直接套用。
type exportMeta struct {
	Product      string `json:"product"`
	ProductID    string `json:"product_id"`
	Role         string `json:"role"`
	Version      string `json:"version"`
	Commit       string `json:"commit"`
	BuiltAt      string `json:"built_at"`
	ExportedAt   string `json:"exported_at"`
	ConfigSchema int    `json:"config_schema"`
	Listen       string `json:"listen,omitempty"`
}

// exportDoc 是导出文件的整体结构：_export 是自述信息，config 是原样配置。
type exportDoc struct {
	Export exportMeta    `json:"_export"`
	Config config.Config `json:"config"`
}

// handleExportConfig 把当前配置连同一段产品元信息打成文件下载。
func (s *Server) handleExportConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	now := time.Now()
	doc := exportDoc{
		Export: exportMeta{
			Product:      "UnionStudio Engine",
			ProductID:    "unionstudio-engine",
			Role:         "engine",
			Version:      s.version,
			Commit:       s.commit,
			BuiltAt:      s.builtAt,
			ExportedAt:   now.UTC().Format(time.RFC3339),
			ConfigSchema: ExportSchema,
			Listen:       s.publicAddr(cfg.Listen),
		},
		Config: cfg,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "导出配置失败: "+err.Error())
		return
	}
	name := fmt.Sprintf("unionstudio-engine-%s-config-%s.json", fileSafe(s.version), now.Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(raw, '\n'))
}

// fileSafe 把版本号里可能出现的非文件名安全字符去掉，避免跨平台写不出文件。
func fileSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "dev"
	}
	return b.String()
}

// ---------- 配置导入 ----------

// importDoc 接受两种形状：带 _export 的导出文件，或者一份裸配置。
// 裸配置没有版本信息，导入时也就不做产品/结构校验。
type importDoc struct {
	Export *exportMeta    `json:"_export"`
	Config *config.Config `json:"config"`
}

// configChange 是导入预览里的一行差异，前端按字段名换成人话显示。
type configChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// handleImportConfig 导入一份配置。?dry=1 只做校验并返回差异，不动磁盘；
// 不带 dry 才真正落盘。界面先 dry 让用户看清单，确认后再来一次。
func (s *Server) handleImportConfig(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取请求体失败")
		return
	}
	var doc importDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		writeErr(w, http.StatusBadRequest, "文件不是合法 JSON")
		return
	}
	in := doc.Config
	if in == nil {
		var plain config.Config
		if err := json.Unmarshal(raw, &plain); err != nil {
			writeErr(w, http.StatusBadRequest, "文件里既没有 config 段，也不是一份配置")
			return
		}
		in = &plain
	}

	warns := []string{}
	if doc.Export != nil {
		if pid := strings.TrimSpace(doc.Export.ProductID); pid != "" && pid != "unionstudio-engine" {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf(
				"这份配置来自 %s（%s），不是 USE 的配置，不能导入", doc.Export.Product, pid))
			return
		}
		if doc.Export.ConfigSchema > ExportSchema {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf(
				"配置结构版本 %d 高于当前支持的 %d，请先升级 USE", doc.Export.ConfigSchema, ExportSchema))
			return
		}
		if doc.Export.ConfigSchema < ExportSchema {
			warns = append(warns, fmt.Sprintf("这份配置按结构版本 %d 导出，当前是 %d，缺的字段会取默认值",
				doc.Export.ConfigSchema, ExportSchema))
		}
		if doc.Export.Version != "" && doc.Export.Version != s.version {
			warns = append(warns, fmt.Sprintf("导出它的版本是 %s，当前是 %s", doc.Export.Version, s.version))
		}
	}

	s.mu.Lock()
	cur := s.cfg
	s.mu.Unlock()
	// 旧版本导出时会把令牌写成 *** 占位，遇到这种值沿用本机令牌；
	// 空值同理，不能因为文件里没写就把本机的清掉。
	if strings.Contains(in.ModelScopeToken, "***") || strings.TrimSpace(in.ModelScopeToken) == "" {
		in.ModelScopeToken = cur.ModelScopeToken
	}

	changes := diffConfig(cur, *in)
	meta := map[string]any{
		"version":       s.version,
		"commit":        s.commit,
		"built_at":      s.builtAt,
		"export_schema": ExportSchema,
	}
	if doc.Export != nil {
		meta["from_product"] = doc.Export.Product
		meta["from_version"] = doc.Export.Version
		meta["from_built_at"] = doc.Export.BuiltAt
		meta["exported_at"] = doc.Export.ExportedAt
	}
	if r.URL.Query().Get("dry") != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "dry": true, "meta": meta, "changes": changes, "warnings": warns,
		})
		return
	}

	resp, err := s.applyConfig(*in)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errConfigInvalid) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, err.Error())
		return
	}
	resp["meta"] = meta
	resp["changes"] = changes
	resp["warnings"] = warns
	writeJSON(w, http.StatusOK, resp)
}

// diffConfig 只报界面上看得到的几项；逐字段全量对比只会把清单撑满。
func diffConfig(a, b config.Config) []configChange {
	out := []configChange{}
	add := func(field, from, to string) {
		if from != to {
			out = append(out, configChange{Field: field, From: from, To: to})
		}
	}
	add("listen", a.Listen, b.Listen)
	add("llama_server", a.LlamaServer, b.LlamaServer)
	add("model_dirs", strings.Join(a.ModelDirs, "\n"), strings.Join(b.ModelDirs, "\n"))
	add("runtime_dirs", strings.Join(a.RuntimeDirs, "\n"), strings.Join(b.RuntimeDirs, "\n"))
	add("max_instances", strconv.Itoa(a.MaxInstances), strconv.Itoa(b.MaxInstances))
	add("load_timeout_sec", strconv.Itoa(a.LoadTimeoutSec), strconv.Itoa(b.LoadTimeoutSec))
	tokA, tokB := "无", "无"
	if a.ModelScopeToken != "" {
		tokA = "已设置"
	}
	if b.ModelScopeToken != "" {
		tokB = "已设置"
	}
	add("modelscope_token", tokA, tokB)
	return out
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	cfg.ModelScopeToken = maskToken(cfg.ModelScopeToken)
	// 插件凭据同样不该出现在页面源码里。
	//
	// 这里必须换成自己的切片：cfg 只是结构体拷贝，HubPlugins 仍指向同一块底层数组，
	// 就地改会把打码值写回 s.cfg，之后任何一次保存都会把 "abc***34" 当成令牌落盘，
	// 真正的凭据也就丢了。
	plugins := make([]config.HubPlugin, len(cfg.HubPlugins))
	copy(plugins, cfg.HubPlugins)
	for i := range plugins {
		if len(plugins[i].Config) == 0 {
			continue
		}
		masked := make(map[string]string, len(plugins[i].Config))
		for k, v := range plugins[i].Config {
			if isSecretField(k) && v != "" {
				masked[k] = maskToken(v)
				continue
			}
			masked[k] = v
		}
		plugins[i].Config = masked
	}
	cfg.HubPlugins = plugins
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handlePostConfig(w http.ResponseWriter, r *http.Request) {
	var in config.Config
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	resp, err := s.applyConfigKeep(in, r.URL.Query().Get("plugins") == "keep")
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errConfigInvalid) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// errConfigInvalid 标记「配置本身不合法」，调用方据此回 400 而不是 500。
var errConfigInvalid = errors.New("配置不合法")

// applyConfig 是唯一的落盘入口：保存设置和导入配置都走这里，
// 免得两条路径各写一遍，早晚有一边忘了重建 hub 客户端或漏了探测。
func (s *Server) applyConfig(in config.Config) (map[string]any, error) {
	return s.applyConfigKeep(in, false)
}

// applyConfigKeep 是落盘主流程。keepPlugins=true 表示这次保存与插件无关：
// 设置页只改监听地址、目录这些字段时不该顺带把插件列表覆盖成页面里的旧快照，
// 否则刚装好的插件会被上一次载入的配置顶掉。
func (s *Server) applyConfigKeep(in config.Config, keepPlugins bool) (map[string]any, error) {
	s.mu.Lock()
	token := s.cfg.ModelScopeToken
	oldListen := s.cfg.Listen
	oldPlugins := append([]config.HubPlugin(nil), s.cfg.HubPlugins...)
	oldDefault := s.cfg.HubDefault
	seeded := s.cfg.HubSeeded
	coreSeeded := s.cfg.HubCoreSeeded
	s.mu.Unlock()
	if keepPlugins {
		in.HubPlugins = oldPlugins
		in.HubDefault = oldDefault
	}
	// hub_seeded / hub_core_seeded 是内部状态，只由首次运行写入。保存设置或导入配置
	// 都不该把它们重置，否则用户删掉的默认插件（来源或容器）会在下次启动时又冒出来。
	in.HubSeeded = seeded
	in.HubCoreSeeded = coreSeeded
	// 前端拿到的是打码 token，原样回传时保留旧值。
	if strings.Contains(in.ModelScopeToken, "***") {
		in.ModelScopeToken = token
	}
	// 插件凭据同理：按插件 id 找回原值，用户没动就还是那把钥匙。
	// 令牌框留空或回传打码值也算「没动」——否则改个别的参数就把私有仓库的钥匙弄丢了。
	//
	// in.HubPlugins 可能和 s.cfg 共用底层数组与 map（安装、停用都是拷结构体后直接改），
	// 下面要就地改写凭据，先换成自己的副本，免得把手里的内存状态改脏。
	plugins := make([]config.HubPlugin, len(in.HubPlugins))
	copy(plugins, in.HubPlugins)
	for i := range plugins {
		if plugins[i].Config == nil {
			continue
		}
		m := make(map[string]string, len(plugins[i].Config))
		for k, v := range plugins[i].Config {
			m[k] = v
		}
		plugins[i].Config = m
	}
	in.HubPlugins = plugins
	for i := range in.HubPlugins {
		p := &in.HubPlugins[i]
		if p.Config == nil {
			p.Config = map[string]string{}
		}
		var old map[string]string
		for _, o := range oldPlugins {
			if o.ID == p.ID {
				old = o.Config
				break
			}
		}
		for k, v := range p.Config {
			if !isSecretField(k) {
				continue
			}
			if v != "" && !strings.Contains(v, "***") {
				continue
			}
			if ov, ok := old[k]; ok && ov != "" {
				p.Config[k] = ov
			} else {
				delete(p.Config, k)
			}
		}
	}
	// 用户显式填了运行时路径，就必须落在已添加的运行时搜索目录里。
	// 早先这里是「自动把所在目录补进搜索目录」，结果是用户删掉目录、点保存，
	// 目录又自己回来了，看着像程序擅自加东西——现在改成明确报错让他自己加。
	if in.LlamaServer != "" {
		if !engine.LooksLikeServer(in.LlamaServer) {
			return nil, fmt.Errorf("%w: 运行时路径必须指向 llama-server 的可执行文件", errConfigInvalid)
		}
		if !engine.Authorized(in.LlamaServer, in.RuntimeDirs) {
			return nil, fmt.Errorf("%w: 该路径不在已添加的运行时搜索目录里，请先在运行时页把 %s 加进去",
				errConfigInvalid, filepath.Dir(in.LlamaServer))
		}
	}

	if err := in.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", errConfigInvalid, err)
	}
	// 先落盘，成功了再替换内存配置：反过来的话，磁盘写失败会留下
	// “界面显示已保存、重启后变回去”的状态。
	if err := config.Save(s.cfgPath, in); err != nil {
		return nil, fmt.Errorf("保存配置失败: %w", err)
	}
	// 归一化是在 Save 里做的，按值传不会回写到 in。读回来一次，
	// 让内存配置、返回体和磁盘上的内容保持一致（否则空档位会原样回给前端）。
	if saved, err := config.Load(s.cfgPath); err == nil {
		in = saved
	}
	s.mu.Lock()
	s.cfg = in
	s.mu.Unlock()

	s.mgr.SetLimits(in.MaxInstances, time.Duration(in.LoadTimeoutSec)*time.Second)
	s.mgr.SetCapacityLevel(engine.ParseLevel(in.CapacityLevel))
	if in.LlamaServer != "" {
		// Probe 会在后台真起一次 llama-server --version，本机实测 3~8 秒
		// （CUDA 初始化占大头）。保存设置不该陪着等，最多等 2.5 秒，
		// 来不及就让它在后台探完再补上——路径已经落盘，下次启动照样生效。
		probed := make(chan engine.Runtime, 1)
		go func(p string) { probed <- engine.Probe(p) }(in.LlamaServer)
		select {
		case rt := <-probed:
			if rt.OK {
				s.mgr.SetRuntime(rt)
			}
		case <-time.After(2500 * time.Millisecond):
			go func() {
				if rt := <-probed; rt.OK {
					s.mgr.SetRuntime(rt)
				}
			}()
		}
	}
	// 只换底层来源，不重建下载队列：重建会把正在跑和排队的任务从列表里抹掉，
	// 用户既看不到进度也没法取消。
	// 容器与来源一起换：删掉/停用容器后导航必须立刻消失，不能等重启。
	srcs, containers := buildSources(in, filepath.Dir(s.cfgPath), s.dl)
	s.hubs.Replace(srcs, containers, in.HubDefault)
	// 下载位置跟着配置走：插件下一次 enqueue 就落到新目录，不用重启。
	s.dl.SetRootDir(downloadRoot(in))
	// 配置变了（尤其是路径），缓存的探测结果不可信，这里重新探测一次。
	// 配置本身在上面已经落盘，探测只更新 runtime-cache.json。
	s.DetectRuntimes(true)
	resp := map[string]any{"ok": true, "config": in}
	if oldListen != in.Listen {
		resp["notice"] = "监听地址已修改，需要重启 USE 才能生效"
	}
	return resp, nil
}

func (s *Server) saveConfig() error {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	return config.Save(s.cfgPath, cfg)
}

// hubSource 按查询参数 source 取来源；没给就用默认来源。
// 已加载但 probe 失败的插件在这里也照常返回，让用户看到真实报错而不是「不存在」。
func (s *Server) hubSource(r *http.Request) (hub.Source, error) {
	return s.hubs.Get(strings.TrimSpace(r.URL.Query().Get("source")))
}

func safeUnder(dir string, roots []string) bool {
	for _, root := range roots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if pathutil.IsUnder(dir, r) {
			return true
		}
	}
	return false
}

func maskToken(t string) string {
	if t == "" {
		return ""
	}
	if len(t) <= 6 {
		return "***"
	}
	return t[:3] + "***" + t[len(t)-2:]
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 本地接口的结果随磁盘和网络变化，不能被浏览器按启发式缓存住，
	// 否则同一仓库第二次打开会拿到上一次的旧答案。
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// writeHubErr 把模型库的失败分成三类：来源不存在（配置问题，400）、
// 离线（连不上社区）、接口失败。前端按 code 给不同提示。
func writeHubErr(w http.ResponseWriter, err error) {
	code := "hub_failed"
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, hub.ErrSourceNotFound):
		code, status = "source_not_found", http.StatusBadRequest
	case errors.Is(err, hub.ErrOffline):
		code = "offline"
	}
	writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
}

// SetPublicListen 告诉引擎「界面上的地址是谁」：内核装配时把 admin_listen 传进来。
func (s *Server) SetPublicListen(addr string) {
	s.mu.Lock()
	s.publicListen = strings.TrimSpace(addr)
	s.mu.Unlock()
}

// publicAddr 优先用内核给的地址，没给（老形态）才用引擎配置里的 listen。
func (s *Server) publicAddr(fallback string) string {
	s.mu.Lock()
	v := s.publicListen
	s.mu.Unlock()
	if v != "" {
		return v
	}
	return fallback
}
