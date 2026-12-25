package hubsvc

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/hub"
)

// modelsPaths 向模型域取目录权威；未注入 provider 或调用失败时返回错误，
// 由调用方决定是否降级到 hub 自身沙箱。
func (s *Service) modelsPaths(ctx context.Context) (usecontract.Paths, error) {
	if s.paths == nil {
		return usecontract.Paths{}, errNoHostChannel
	}
	return s.paths.ModelsPaths(ctx)
}

// handleDownloads 返回下载队列快照。
func (s *Service) handleDownloads(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.dl.List()})
}

// handleDownloadTarget 只读解析“下一次下载会落到哪个目录”，供仓库页在发起
// 下载前展示权威位置。它与 handleDownloadStart 走同一个 planDownload，避免
// 界面提示目录与实际落盘不一致。
//
// 模型域在线但未配置目录时返回 200 + configured=false（前端引导去本地模型页
// 配置），而不是把它当成接口故障；模型域不可达时按约定降级到本进程下载沙箱，
// 并以 sandbox=true 告知前端这是降级位置。
func (s *Service) handleDownloadTarget(w http.ResponseWriter, r *http.Request) {
	paths, err := s.modelsPaths(r.Context())
	reachable := err == nil
	resp := map[string]any{
		"reachable":    reachable,
		"configured":   false,
		"sandbox":      false,
		"dir":          "",
		"model_dirs":   paths.ModelDirs,
		"download_dir": paths.DownloadDir,
	}
	if !reachable {
		resp["reason"] = "models_unreachable"
	}
	dir, _, derr := planDownload("", paths, s.root, reachable)
	if derr != nil {
		resp["message"] = derr.Error()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp["configured"] = true
	resp["dir"] = dir
	if !reachable {
		resp["sandbox"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleDownloadStart 发起一次下载。落盘目录以模型域 models.paths 为权威：
// 优先请求显式目录/下载位置，其次第一个模型目录；模型域不可达时降级到本进程
// 下载沙箱。来源由 source 字段决定，魔塔与未来的其他社区走同一条队列。
func (s *Service) handleDownloadStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
		Repo   string `json:"repo"`
		File   string `json:"file"`
		Dir    string `json:"dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	paths, err := s.modelsPaths(r.Context())
	reachable := err == nil
	dir, _, err := planDownload(body.Dir, paths, s.root, reachable)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dest, err := joinDest(dir, body.Repo, body.File)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	src, err := s.hubs.Get(strings.TrimSpace(body.Source))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.dl.Start(src, body.Repo, body.File, dest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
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
// 文件删除失败时保留任务，用户可重试或先取消。允许删除范围是模型/下载目录
// （models.paths）加上 hub 自身下载沙箱。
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
	paths, _ := s.modelsPaths(r.Context())
	roots := deleteRoots(paths, s.root)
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
