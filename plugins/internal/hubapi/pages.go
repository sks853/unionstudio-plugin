package hubapi

import (
	"net/http"
	"strings"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

// 容器页面与来源视图的静态托管规则：页面归插件包所有，宿主只提供挂载点。
// use-hub 与单体 use-engine 共用本文件，保证 /api/hub/page 与
// /api/hub/view/{id}/{name} 的解析顺序、白名单与响应头完全一致。

// ResolveContainerDir 找容器插件包目录。wantID 为空时取第一个可用容器；
// 停用、无目录、清单缺失或类型不是容器的条目都跳过。找不到返回 ok=false。
func ResolveContainerDir(cfgDir string, plugins []hubcfg.Plugin, wantID string) (id, dir string, ok bool) {
	for _, p := range plugins {
		if wantID != "" && p.ID != wantID {
			continue
		}
		if p.Disabled {
			continue
		}
		packDir := hub.PackDir(p, cfgDir)
		if packDir == "" {
			continue
		}
		m, err := hub.ReadManifest(packDir)
		if err != nil || m.Kind != hub.KindRepoContainer {
			continue
		}
		return p.ID, packDir, true
	}
	return "", "", false
}

// ResolvePluginDir 按 id 解析插件包目录；停用条目也返回目录——视图只是页面的
// 一部分，是否可调用由来源注册表的 enabled/能力决定，静态资源不在这里设卡。
func ResolvePluginDir(cfgDir string, plugins []hubcfg.Plugin, id string) string {
	if id == "" {
		return ""
	}
	for _, p := range plugins {
		if p.ID == id {
			return hub.PackDir(p, cfgDir)
		}
	}
	return ""
}

// ServeContainerPage 输出容器自带的 page.html 文本（JSON 包裹）。
// 容器或页面缺失时回 404 与原因，前端据此退回平台缺省布局。
func ServeContainerPage(w http.ResponseWriter, r *http.Request, cfgDir string, plugins []hubcfg.Plugin) {
	want := strings.TrimSpace(r.URL.Query().Get("container"))
	id, dir, ok := ResolveContainerDir(cfgDir, plugins, want)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有可用的仓库容器")
		return
	}
	page, err := hub.ReadPage(dir)
	if err != nil {
		writeErr(w, http.StatusNotFound, "容器没有自带页面")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "page": page})
}

// ServePluginView 输出来源插件自带的结果视图脚本。hub.ReadView 内部只放行
// 约定的视图文件名（如 view.js），路径不能由调用方任意指定。
func ServePluginView(w http.ResponseWriter, r *http.Request, cfgDir string, plugins []hubcfg.Plugin) {
	id := strings.TrimSpace(r.PathValue("id"))
	name := strings.TrimSpace(r.PathValue("name"))
	dir := ResolvePluginDir(cfgDir, plugins, id)
	if dir == "" {
		writeErr(w, http.StatusNotFound, "插件不存在")
		return
	}
	b, err := hub.ReadView(dir, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "插件没有自带视图")
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}
