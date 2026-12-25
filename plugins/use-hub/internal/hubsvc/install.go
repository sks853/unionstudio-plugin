package hubsvc

import (
	"io"
	"net/http"
	"os"
	"path/filepath"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubapi"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

// 插件 zip 安装：流式接收 multipart 包，逐包解包到 plugins/，全部落盘成功后
// 再在写锁内登记配置并热替换。行为对齐单体 use-engine：单包失败只进 failed，
// 不影响同批其它包；解包不可逆，配置落盘失败时已解压文件保留（与旧实现一致）。

// maxUploadBody 是整个 multipart 请求体上限；单文件拷贝另设 512MB 上限（沿用旧值）。
const (
	maxUploadBody = 600 << 20
	maxUploadFile = 512 << 20
)

type installedPack struct {
	meta    hubcfg.InstallMeta
	relDir  string
	version string
}

// handlePluginInstall 接收一个或多个 .zip 插件包（字段名 file）。
func (s *Service) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请以 multipart/form-data 上传插件包")
		return
	}

	cfgDir := s.cfgDir
	root := hubapi.PluginsRoot(cfgDir)
	upDir := filepath.Join(root, ".upload")
	if err := os.MkdirAll(upDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, "无法创建上传目录："+err.Error())
		return
	}
	defer os.RemoveAll(upDir)

	var done []installedPack
	failed := []map[string]string{}
	parts := 0

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "读取上传内容失败")
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		parts++
		name := filepath.Base(part.FileName())
		zipPath := filepath.Join(upDir, "pack.zip")

		f, err := os.Create(zipPath)
		if err != nil {
			_ = part.Close()
			failed = append(failed, map[string]string{"name": name, "error": "无法写入临时文件"})
			continue
		}
		_, cpErr := io.Copy(f, io.LimitReader(part, maxUploadFile))
		_ = f.Close()
		_ = part.Close()
		if cpErr != nil {
			failed = append(failed, map[string]string{"name": name, "error": "上传中断"})
			continue
		}

		m, dir, err := hub.InstallZip(zipPath, root)
		_ = os.Remove(zipPath)
		if err != nil {
			failed = append(failed, map[string]string{"name": name, "error": err.Error()})
			continue
		}

		rel, relErr := filepath.Rel(cfgDir, dir)
		if relErr != nil {
			rel = dir
		} else {
			rel = filepath.ToSlash(rel)
		}
		done = append(done, installedPack{
			meta: hubcfg.InstallMeta{
				ID:         m.ID,
				Name:       m.Name,
				Kind:       m.Kind,
				Entry:      m.Entry,
				Version:    m.Version,
				TimeoutSec: m.TimeoutSec,
			},
			relDir:  rel,
			version: m.Version,
		})
	}

	if parts == 0 {
		writeErr(w, http.StatusBadRequest, "没有收到插件包")
		return
	}

	if len(done) > 0 {
		s.writeMu.Lock()
		// 基于锁内最新列表改，避免覆盖安装解包期间其它配置写。
		next := clonePlugins(s.settings.Plugins)
		metas := make([]hubcfg.InstallMeta, 0, len(done))
		for _, d := range done {
			hubcfg.ApplyInstall(&next, d.meta, d.relDir)
			metas = append(metas, d.meta)
		}
		newDefault := hubcfg.EnsureDefaultSource(s.settings.Default, metas, next)

		if err := hubcfg.ValidatePlugins(next); err != nil {
			s.writeMu.Unlock()
			writePersistErr(w, statusError{code: http.StatusBadRequest, msg: err.Error()})
			return
		}
		s.settings.Plugins = next
		s.settings.Default = newDefault
		if err := s.saveAndReloadLocked(); err != nil {
			s.writeMu.Unlock()
			writePersistErr(w, err)
			return
		}
		s.writeMu.Unlock()
	}

	installed := make([]map[string]string, 0, len(done))
	for _, d := range done {
		installed = append(installed, map[string]string{
			"id": d.meta.ID, "name": d.meta.Name, "version": d.version,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": installed,
		"failed":    failed,
	})
}
