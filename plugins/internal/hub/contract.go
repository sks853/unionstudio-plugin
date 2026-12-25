// 本文件放 hub 域对外（跨插件/跨进程）的只读视图与目录策略，
// 字段与 pkg/usecontract 的进程间契约对齐。独立 use-hub 进程与拆分过渡期的
// use-engine 都从这里取同一套结果，避免两边各算一份计数/进度。
package hub

import (
	"sort"
	"strings"

	"unionstudio-plugin/pkg/usecontract"
)

// ResolveDownloadDir 决定下载落盘根目录：
// 显式下载目录优先；否则回退第一个模型目录；再否则用调用方给的 fallback
// （独立 hub 进程通常是自己数据目录下的 downloads）；都没有则返回空串。
//
// 这是 hub→models 之间唯一的目录耦合：下载目录必须落在某个模型目录内，
// 文件才会被模型扫描收录。模型目录权威未来由 use-models 的 models.paths 提供。
func ResolveDownloadDir(downloadDir string, modelDirs []string, fallback string) string {
	if d := strings.TrimSpace(downloadDir); d != "" {
		return d
	}
	for _, d := range modelDirs {
		if d = strings.TrimSpace(d); d != "" {
			return d
		}
	}
	return strings.TrimSpace(fallback)
}

// JobProgress 把任务的字节进度换算成 0–100 的整数百分比。
// 已完成但缺少总大小（部分来源不返回 Content-Length）时按 100 处理。
func JobProgress(j Job) int {
	switch j.State {
	case "done":
		return 100
	case "canceled", "failed":
		// 终态但未完成：保留已有进度，不伪装成 100。
	}
	if j.Total > 0 {
		p := int(j.Done * 100 / j.Total)
		if p < 0 {
			return 0
		}
		if p > 100 {
			return 100
		}
		return p
	}
	return 0
}

// SummarizeJobs 把下载队列快照聚合成面板/跨插件调用需要的摘要。
// recent>0 时只保留按开始时间倒序的前 N 条；计数始终覆盖全部任务。
func SummarizeJobs(jobs []Job, recent int) usecontract.JobsResult {
	out := usecontract.JobsResult{
		Recent: make([]usecontract.JobSummary, 0),
	}
	for _, j := range jobs {
		switch j.State {
		case "running":
			out.Active++
		case "done":
			out.Done++
		case "failed":
			out.Failed++
		}
	}

	ordered := append([]Job(nil), jobs...)
	sort.SliceStable(ordered, func(i, k int) bool {
		return ordered[i].StartedAt > ordered[k].StartedAt
	})
	if recent > 0 && len(ordered) > recent {
		ordered = ordered[:recent]
	}
	for _, j := range ordered {
		out.Recent = append(out.Recent, usecontract.JobSummary{
			ID:       j.ID,
			Repo:     j.Repo,
			File:     j.File,
			State:    j.State,
			Progress: JobProgress(j),
		})
	}
	return out
}
