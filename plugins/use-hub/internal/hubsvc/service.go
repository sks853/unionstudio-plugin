// Package hubsvc 是独立 use-hub 插件的应用层：装配模型仓库域的下载队列、
// HTTP 接口与宿主 plugin.call 操作。
//
// 物理拆分期间，仓库协议、来源子进程、下载实现与只读 HTTP 接口都复用
// plugins/internal/hub 与 plugins/internal/hubapi，不复制一份；插件安装配置、
// 下载控制等写接口将在后续提交迁入。本包另提供健康检查与 hub.jobs 契约。
package hubsvc

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"unionstudio/platform/plugin"
	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubapi"
	"unionstudio-plugin/plugins/internal/hubcfg"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
)

// recentJobs 是摘要里最多带回的最近任务条数。
const recentJobs = 20

// Service 持有 use-hub 进程的域状态。
type Service struct {
	root   string
	cfgDir string
	dl     *hub.Downloads
	hubs   *hub.Registry
	api    *hubapi.Handlers

	// writeMu 串行化插件配置变更：改 Settings、落盘、重建来源注册表是一个临界区，
	// 避免两个写请求互相覆盖文件或用旧列表替换新注册表。
	writeMu  sync.Mutex
	settings *hubstore.Settings

	// paths 是模型/下载目录权威来源（经 plugin.call 调 use-engine）。
	// 默认为绑定宿主后的 plugin.call 实现；测试可经 SetPathsProvider 替换。
	paths PathsProvider
	// rescan 在下载成功落盘后通知模型域增量扫描；测试可经 SetRescanFunc 替换。
	rescan RescanFunc
	hostMu sync.RWMutex
	host   *sdk.Host
}

// New 建立下载队列、来源注册表，并按 st（hub.json）完成首次装配。
// downloadsDir 通常是 US_DATA_DIR/downloads，cfgDir 是 hub.json 与 plugins/ 所在目录。
// 模型目录/下载目录权威未来由 use-models 的 models.paths 提供；在那之前
// 独立进程只写自己的数据目录，不与 use-engine 的模型目录交叉。
func New(downloadsDir, cfgDir string, st *hubstore.Settings) (*Service, error) {
	downloadsDir = filepath.Clean(downloadsDir)
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		return nil, err
	}
	if st == nil {
		st = &hubstore.Settings{Plugins: []hubcfg.Plugin{}}
	}
	dl := hub.NewDownloads(2)
	dl.SetRootDir(downloadsDir)
	reg := hub.NewRegistry()
	s := &Service{
		root:     downloadsDir,
		cfgDir:   filepath.Clean(cfgDir),
		dl:       dl,
		hubs:     reg,
		api:      hubapi.New(reg),
		settings: st,
	}
	s.paths = pathsFunc(s.hostModelsPaths)
	s.rescan = s.hostModelsRescan
	// 下载成功落盘后跨插件通知模型域重扫；通知本身在回调内异步执行。
	dl.SetOnFinish(s.handleJobFinished)
	s.reloadLocked()
	return s, nil
}

// RootDir 返回下载沙箱根目录。
func (s *Service) RootDir() string { return s.root }

// SetPathsProvider 注入模型目录查询实现（生产为宿主 plugin.call 客户端）。
// 构造后、HTTP 开始服务前调用一次即可。
func (s *Service) SetPathsProvider(p PathsProvider) { s.paths = p }

// reloadLocked 按当前设置重建容器与来源并整体替换注册表。
// 调用方必须持有 writeMu（或处于构造期，尚无并发）。
func (s *Service) reloadLocked() {
	srcs, containers := hub.BuildSources(s.settings.Plugins, s.cfgDir, s.dl)
	s.hubs.Replace(srcs, containers, s.settings.Default)
}

// saveAndReloadLocked 在调用方已于写锁内改好 s.settings（Plugins/Default 等）后，
// 统一落盘并热替换来源注册表。调用方应先完成校验（见 commitLocked）。
// Save 内部会归一化，随后按归一化结果重建。调用方必须持有 writeMu。
func (s *Service) saveAndReloadLocked() error {
	if err := s.settings.Save(s.cfgDir); err != nil {
		return statusError{code: http.StatusInternalServerError, msg: "保存配置失败: " + err.Error()}
	}
	s.reloadLocked()
	return nil
}

// statusError 让 HTTP 层区分参数错误（400）与服务器错误（500）。
type statusError struct {
	code int
	msg  string
}

func (e statusError) Error() string { return e.msg }

// Jobs 返回下载任务聚合摘要（hub.jobs 的载荷）。
func (s *Service) Jobs() usecontract.JobsResult {
	return hub.SummarizeJobs(s.dl.List(), recentJobs)
}

// Handler 暴露 hub 域自己的 HTTP 接口，供内核 /plugin/use-hub/ 反代与本地探活。
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/hub/jobs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Jobs())
	})
	// 只读仓库接口与 use-engine 共用 hubapi，路径与响应结构保持一致。
	mux.HandleFunc("GET /api/hub/sources", s.api.Sources)
	mux.HandleFunc("GET /api/hub/search", s.api.Search)
	mux.HandleFunc("GET /api/hub/detail", s.api.Detail)
	mux.HandleFunc("GET /api/hub/siblings", s.api.Siblings)
	mux.HandleFunc("GET /api/hub/files", s.api.Files)
	mux.HandleFunc("GET /api/hub/logo", s.api.Logo)

	// 容器页面与来源视图静态资源（需读取插件目录，走本进程快照）。
	mux.HandleFunc("GET /api/hub/page", s.handleHubPage)
	mux.HandleFunc("GET /api/hub/view/{id}/{name}", s.handleHubView)

	// 下载队列：发起、列表、取消、删除与清空。落盘目录经 models.paths 取模型域权威。
	mux.HandleFunc("GET /api/hub/download-target", s.handleDownloadTarget)
	mux.HandleFunc("GET /api/hub/downloads", s.handleDownloads)
	mux.HandleFunc("POST /api/hub/downloads", s.handleDownloadStart)
	mux.HandleFunc("POST /api/hub/downloads/{id}/cancel", s.handleDownloadCancel)
	mux.HandleFunc("POST /api/hub/downloads/{id}/delete", s.handleDownloadDelete)
	mux.HandleFunc("DELETE /api/hub/downloads", s.handleDownloadClean)

	// 插件列表与配置/启停/删除写接口，路径与单体 use-engine 保持一致，
	// 便于前端在网关切换反代目标时不改调用地址。
	mux.HandleFunc("GET /api/hub/plugins", s.handlePluginsList)
	mux.HandleFunc("POST /api/hub/plugins/install", s.handlePluginInstall)
	mux.HandleFunc("POST /api/hub/plugins/{id}/config", s.handlePluginConfig)
	mux.HandleFunc("POST /api/hub/plugins/{id}/toggle", s.handlePluginToggle)
	mux.HandleFunc("POST /api/hub/plugins/{id}/op", s.handlePluginOp)
	mux.HandleFunc("DELETE /api/hub/plugins/{id}", s.handlePluginRemove)
	return mux
}

// Describe 应答平台级 describe 帧。
func (s *Service) Describe(version string) plugin.Response {
	return plugin.Response{
		OK:           true,
		Name:         "模型仓库",
		Version:      version,
		Capabilities: []string{"model-hub"},
	}
}

// HandleOp 响应宿主 plugin.call 转发来的业务操作。
func (s *Service) HandleOp(req plugin.Request) plugin.Response {
	switch req.Op {
	case usecontract.OpHubJobs:
		raw, err := json.Marshal(s.Jobs())
		if err != nil {
			return plugin.Response{OK: false, Error: "任务摘要序列化失败: " + err.Error()}
		}
		return plugin.Response{OK: true, Data: raw}
	default:
		return plugin.Response{OK: false, Error: "不支持的操作: " + req.Op}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
