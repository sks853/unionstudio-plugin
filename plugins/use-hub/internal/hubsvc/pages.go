package hubsvc

import (
	"net/http"

	"unionstudio-plugin/plugins/internal/hubapi"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

// snapshotPlugins 在写锁内复制当前插件列表，供只读装配/静态资源处理器使用，
// 避免与配置写接口并发修改底层切片。
func (s *Service) snapshotPlugins() (string, []hubcfg.Plugin) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.cfgDir, append([]hubcfg.Plugin(nil), s.settings.Plugins...)
}

// handleHubPage 返回容器自带页面（无可用容器时由 hubapi 回 404）。
func (s *Service) handleHubPage(w http.ResponseWriter, r *http.Request) {
	cfgDir, plugins := s.snapshotPlugins()
	hubapi.ServeContainerPage(w, r, cfgDir, plugins)
}

// handleHubView 返回来源插件的视图脚本（仅白名单文件名）。
func (s *Service) handleHubView(w http.ResponseWriter, r *http.Request) {
	cfgDir, plugins := s.snapshotPlugins()
	hubapi.ServePluginView(w, r, cfgDir, plugins)
}
