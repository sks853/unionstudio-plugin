package hubsvc

import (
	"net/http"

	"unionstudio-plugin/plugins/internal/hubapi"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

// handlePluginsList 返回插件卡片数据（清单元信息、脱敏配置、加载状态）。
// 装配规则与 use-engine 共用 hubapi.BuildPluginViews，保证字段与脱敏一致。
func (s *Service) handlePluginsList(w http.ResponseWriter, _ *http.Request) {
	s.writeMu.Lock()
	ps := append([]hubcfg.Plugin(nil), s.settings.Plugins...)
	cfgDir := s.cfgDir
	s.writeMu.Unlock()

	views := hubapi.BuildPluginViews(cfgDir, ps, s.hubs)
	writeJSON(w, http.StatusOK, map[string]any{
		"plugins": views,
		"root":    hubapi.PluginsRoot(cfgDir),
	})
}
