// Package hubapi 承载模型仓库域可被多个进程复用的 HTTP 接口。
//
// 物理拆分期间，单体 use-engine 与独立 use-hub 插件共用这一份来源检索逻辑，
// 避免同一套参数解析、超时与错误码映射在两处漂移。本包只依赖 hub 运行时
// 注册表与来源接口；下载控制、插件安装配置等仍与模型目录/配置持久化耦合的
// 写接口在后续提交迁入。
package hubapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"unionstudio-plugin/plugins/internal/hub"
)

// Handlers 持有只读仓库接口的共享状态：来源注册表与发布方 logo 缓存。
type Handlers struct {
	reg *hub.Registry

	logoMu sync.Mutex
	logos  map[string]string
}

// New 创建一组绑定到 reg 的 hub 只读处理器。reg 内部整体替换来源时，
// 处理器持有的注册表指针不变，能立刻看到新列表。
func New(reg *hub.Registry) *Handlers {
	return &Handlers{reg: reg}
}

// SourcesView 是 GET /api/hub/sources 的载荷，字段与 USE 0.9.5 保持一致。
type SourcesView struct {
	Containers []hub.ContainerInfo `json:"containers"`
	Sources    []hub.SourceInfo    `json:"sources"`
	Default    string              `json:"default"`
}

// Sources 列出全部模型库来源与容器及各自加载状态。导航项、来源下拉与排障都用它。
func (h *Handlers) Sources(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, SourcesView{
		Containers: h.reg.Containers(),
		Sources:    h.reg.List(),
		Default:    h.reg.DefaultID(),
	})
}

// Search 代理当前来源的检索。
func (h *Handlers) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "请输入检索关键词")
		return
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	src, err := h.source(r)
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

// Detail 返回仓库详情，并顺手附上同族文件列表（取不到只影响附属区块）。
func (h *Handlers) Detail(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名，例如 Qwen/Qwen2.5-0.5B-Instruct-GGUF")
		return
	}
	src, err := h.source(r)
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

// Siblings 找同一模型的其他仓库版本：点进原始权重仓库时直接递上可加载的 GGUF 版本。
func (h *Handlers) Siblings(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	src, err := h.source(r)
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

// Logo 返回发布方商标地址并按 owner 缓存；取不到不算错误，界面退回首字母。
func (h *Handlers) Logo(w http.ResponseWriter, r *http.Request) {
	owner := strings.TrimSpace(r.URL.Query().Get("owner"))
	if owner == "" {
		writeErr(w, http.StatusBadRequest, "请指定发布方")
		return
	}
	h.logoMu.Lock()
	if h.logos == nil {
		h.logos = map[string]string{}
	}
	v, ok := h.logos[owner]
	h.logoMu.Unlock()
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"owner": owner, "logo": v})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	logo := ""
	if src, err := h.source(r); err == nil {
		if det, ok := src.(hub.Detailer); ok {
			if got, e := det.OrgAvatar(ctx, owner); e == nil {
				logo = got
			}
		}
	}
	h.logoMu.Lock()
	h.logos[owner] = logo
	h.logoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"owner": owner, "logo": logo})
}

// Files 列出仓库文件。
func (h *Handlers) Files(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "请指定仓库名")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	src, err := h.source(r)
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

// source 按查询参数 source 取来源；没给就用注册表默认来源。
// probe 失败但已加载的插件也照常返回，让用户看到真实报错而不是「不存在」。
func (h *Handlers) source(r *http.Request) (hub.Source, error) {
	return h.reg.Get(strings.TrimSpace(r.URL.Query().Get("source")))
}

// sourceDetail 取仓库详情；来源没有详情能力时用文件列表拼一个最小详情，
// 界面照样能列文件并下载，而不是整块变空。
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

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 本地结果随磁盘和网络变化，不能被浏览器启发式缓存，否则同一仓库第二次
	// 打开会拿到上一次的旧答案。
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// writeHubErr 把模型库失败分成来源不存在（配置问题，400）、离线与接口失败，
// 前端按 code 给不同提示。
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
