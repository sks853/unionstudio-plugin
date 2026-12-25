// Package hubsvc 是独立 use-hub 插件的应用层：装配模型仓库域的下载队列、
// HTTP 接口与宿主 plugin.call 操作。
//
// 物理拆分期间，仓库协议、来源子进程与下载实现仍复用 plugins/internal/hub，
// 不复制一份；来源检索、插件安装与下载控制接口将在后续提交从 use-engine 迁入。
// 本包先落地不依赖模型目录权威的只读能力（健康检查、下载任务摘要 hub.jobs）。
package hubsvc

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"unionstudio/platform/plugin"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/hub"
)

// recentJobs 是摘要里最多带回的最近任务条数。
const recentJobs = 20

// Service 持有 use-hub 进程的域状态。
type Service struct {
	root string
	dl   *hub.Downloads
}

// New 在 root（通常是 US_DATA_DIR/downloads）下建立下载队列。
// 模型目录/下载目录权威未来由 use-models 的 models.paths 提供；在那之前
// 独立进程只写自己的数据目录，不与 use-engine 的模型目录交叉。
func New(root string) (*Service, error) {
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	dl := hub.NewDownloads(2)
	dl.SetRootDir(root)
	return &Service{root: root, dl: dl}, nil
}

// RootDir 返回下载沙箱根目录。
func (s *Service) RootDir() string { return s.root }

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
