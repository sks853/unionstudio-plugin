package server

import (
	"net/http"
	"path/filepath"

	"unionstudio-plugin/plugins/internal/hubapi"
	"unionstudio-plugin/plugins/use-engine/internal/config"
)

// 页面归插件：容器在包里带 page.html，宿主只提供挂载点和接口。
// 解析顺序、视图文件名白名单与响应头统一在 hubapi.ContainerPage /
// hubapi.PluginView 中实现，与独立 use-hub 进程共用，避免两处行为漂移。

// hubSnapshot 在锁内复制插件列表并返回配置目录，供只读 hub 处理器使用。
func (s *Server) hubSnapshot() (string, []config.HubPlugin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfgDir := filepath.Dir(s.cfgPath)
	plugins := append([]config.HubPlugin(nil), s.cfg.HubPlugins...)
	return cfgDir, plugins
}

// handleHubPage 把容器自带的页面交给界面；无可用容器/页面时由共享层回 404。
func (s *Server) handleHubPage(w http.ResponseWriter, r *http.Request) {
	cfgDir, plugins := s.hubSnapshot()
	hubapi.ServeContainerPage(w, r, cfgDir, plugins)
}

// handleHubView 把来源插件自带的结果视图交给容器页面（仅白名单脚本名）。
func (s *Server) handleHubView(w http.ResponseWriter, r *http.Request) {
	cfgDir, plugins := s.hubSnapshot()
	hubapi.ServePluginView(w, r, cfgDir, plugins)
}
