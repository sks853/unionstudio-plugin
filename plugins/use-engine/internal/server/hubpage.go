package server

import (
	"net/http"
	"path/filepath"
	"strings"

	"unionstudio-plugin/plugins/use-engine/internal/hub"
)

// 页面归插件：容器在包里带 page.html，宿主只提供挂载点和接口。
//
// 这样做的好处很直接：换一个容器插件，仓库页的版式就跟着换，平台不用改一行代码；
// 容器想改搜索框、改结果卡片、加个自己的按钮，都在自己的包里完成。
// 平台仍然只管数据面：/api/hub/search、/api/hub/files 这些接口不变，
// 页面从哪个容器来，数据就从哪个来源来。

// containerDir 找容器插件在磁盘上的目录。id 为空时取第一个容器。
// 找不到就返回空串，调用方按「没有页面」处理，退回平台缺省布局。
func (s *Server) containerDir(id string) (string, string, bool) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	cfgDir := filepath.Dir(s.cfgPath)
	for _, p := range cfg.HubPlugins {
		if id != "" && p.ID != id {
			continue
		}
		if p.Disabled {
			continue
		}
		dir := packDir(p, cfgDir)
		if dir == "" {
			continue
		}
		m, err := hub.ReadManifest(dir)
		if err != nil || m.Kind != hub.KindRepoContainer {
			continue
		}
		return p.ID, dir, true
	}
	return "", "", false
}

// handleHubPage 把容器自带的页面交给界面。
// 容器没有页面时返回 404 与一句原因，界面据此用平台缺省布局。
func (s *Server) handleHubPage(w http.ResponseWriter, r *http.Request) {
	id, dir, ok := s.containerDir(strings.TrimSpace(r.URL.Query().Get("container")))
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

// handleHubView 把来源插件自带的结果视图交给容器页面。
// 只放行 view.js 这一个名字：视图是脚本，路径必须由宿主决定。
func (s *Server) handleHubView(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	name := strings.TrimSpace(r.PathValue("name"))
	dir := s.dirOfPluginID(id)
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

// pluginDir 按插件 id 找目录；停用的插件也返回目录，视图只是页面的一部分，
// 停用与否由 /api/hub/sources 的回答决定，权限判断不放在这里。
func (s *Server) dirOfPluginID(id string) string {
	if id == "" {
		return ""
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	cfgDir := filepath.Dir(s.cfgPath)
	for _, p := range cfg.HubPlugins {
		if p.ID == id {
			return packDir(p, cfgDir)
		}
	}
	return ""
}



