package hubsvc

import (
	"net/http"

	"unionstudio-plugin/plugins/internal/hub"
)

// 下载队列的只读与控制接口。发起下载（start）因落盘根强依赖模型目录与
// models.paths 契约，在目录权威注入前不迁入；这里先提供列表、取消、清理与
// 删除记录，删除文件被限定在本进程下载沙箱根内。

func (s *Service) handleDownloads(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.dl.List()})
}

func (s *Service) handleDownloadCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.dl.Cancel(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Service) handleDownloadClean(w http.ResponseWriter, _ *http.Request) {
	s.dl.Clean()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": s.dl.List()})
}

// handleDownloadDelete 先删任务落盘文件（含同基线分片），成功后再摘队列记录；
// 文件删除失败时保留任务，用户可重试或先取消。
func (s *Service) handleDownloadDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.dl.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "任务不存在，可能已被清理")
		return
	}
	if job.State == "running" {
		writeErr(w, http.StatusBadRequest, "任务还在下载，先取消再删")
		return
	}
	// 独立 use-hub 进程当前只拥有自己的下载沙箱；未来 models.paths 注入模型目录后，
	// 这里与 use-engine 一样追加模型根作为允许删除范围。
	roots := []string{}
	if root := s.dl.RootDir(); root != "" {
		roots = append(roots, root)
	}
	removed, err := hub.RemoveJobFiles(job.Dest, roots)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.dl.Remove(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "removed": removed, "jobs": s.dl.List(),
	})
}
