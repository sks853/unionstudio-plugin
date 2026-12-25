package hubsvc

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubcfg"
	"unionstudio-plugin/plugins/internal/pathutil"
)

// 本文件承载仓库插件的配置合并、启停与删除写接口，行为对齐单体 use-engine：
// 配置逐键合并（空值/打码值视为未改）、删除先落盘再清理受沙箱保护的程序目录。
// 安装上传与下载控制因分别依赖 zip 解包与模型目录契约，在后续切片迁入。

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func writePersistErr(w http.ResponseWriter, err error) {
	var se statusError
	if errors.As(err, &se) {
		writeErr(w, se.code, se.msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

// clonePlugins 返回可在其上试改的插件列表副本。Config map 不深拷贝：
// 配置合并走 hubcfg.MergeConfig 生成新 map，启停/删除不写 map，因此共享只读 map 安全。
func clonePlugins(ps []hubcfg.Plugin) []hubcfg.Plugin {
	return append([]hubcfg.Plugin(nil), ps...)
}

// commitLocked 校验候选列表，通过后提交到内存设置、落盘并热替换来源注册表。
// 校验或落盘失败时不改变当前运行态（调用方在副本上修改后传入）。
// 调用方必须持有 writeMu。
func (s *Service) commitLocked(next []hubcfg.Plugin) error {
	if err := hubcfg.ValidatePlugins(next); err != nil {
		return statusError{code: http.StatusBadRequest, msg: err.Error()}
	}
	s.settings.Plugins = next
	if err := s.settings.Save(s.cfgDir); err != nil {
		return statusError{code: http.StatusInternalServerError, msg: "保存配置失败: " + err.Error()}
	}
	s.reloadLocked()
	return nil
}

type pluginConfigRequest struct {
	Config map[string]string `json:"config"`
}

// handlePluginConfig 合并某个插件的参数（密钥留空或回传打码值时保留原值）。
func (s *Service) handlePluginConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body pluginConfigRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	next := clonePlugins(s.settings.Plugins)
	idx := -1
	for i := range next {
		if next[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "插件不存在")
		return
	}
	next[idx].Config = hubcfg.MergeConfig(next[idx].Config, body.Config)
	if err := s.commitLocked(next); err != nil {
		writePersistErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type pluginToggleRequest struct {
	Disabled bool `json:"disabled"`
}

// handlePluginToggle 启用/停用插件。停用后来源注册表热替换，对应子进程不再被探测/调用。
func (s *Service) handlePluginToggle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body pluginToggleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	next := clonePlugins(s.settings.Plugins)
	if !hubcfg.SetDisabled(&next, id, body.Disabled) {
		writeErr(w, http.StatusNotFound, "插件不存在")
		return
	}
	if err := s.commitLocked(next); err != nil {
		writePersistErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePluginRemove 删除插件登记；若包目录位于本进程 plugins/ 沙箱内，再删除文件。
// 与旧实现一致：先让配置生效（落盘+热替换），再清理磁盘，目录删除失败只回提示不回滚登记。
func (s *Service) handlePluginRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	s.writeMu.Lock()
	next := clonePlugins(s.settings.Plugins)
	removed, ok := hubcfg.RemovePlugin(&next, id)
	if !ok {
		s.writeMu.Unlock()
		writeErr(w, http.StatusNotFound, "插件不存在")
		return
	}
	if err := s.commitLocked(next); err != nil {
		s.writeMu.Unlock()
		writePersistErr(w, err)
		return
	}
	s.writeMu.Unlock()

	notice := ""
	dir := hub.PackDir(removed, s.cfgDir)
	pluginsRoot := filepath.Join(s.cfgDir, "plugins")
	// 额外排除 plugins 根本身：畸形相对路径解析到根时不能整目录删除。
	if dir != "" && filepath.Clean(dir) != filepath.Clean(pluginsRoot) &&
		pathutil.IsUnder(dir, pluginsRoot) {
		if err := os.RemoveAll(dir); err != nil {
			notice = "插件配置已删除，但程序目录删除失败: " + err.Error()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "notice": notice})
}
