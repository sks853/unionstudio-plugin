package hubsvc

import (
	"context"
	"log"
	"strings"
	"time"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/hub"
)

// RescanFunc 在文件成功落盘后通知模型域扫描新模型；dest 是本次下载的绝对路径。
type RescanFunc func(ctx context.Context, dest string) error

// SetRescanFunc 替换下载完成通知实现（测试注入）；生产为经宿主 plugin.call
// 调 use-engine 的 models.rescan。传 nil 不覆盖默认实现。
func (s *Service) SetRescanFunc(f RescanFunc) {
	if f != nil {
		s.rescan = f
	}
}

// hostModelsRescan 经宿主 plugin.call 通知当前承载模型域的 use-engine 扫描。
func (s *Service) hostModelsRescan(_ context.Context, dest string) error {
	s.hostMu.RLock()
	host := s.host
	s.hostMu.RUnlock()
	if host == nil {
		return errNoHostChannel
	}
	// sdk.Host.Call 自带超时；这里仍保留 ctx 以匹配 RescanFunc 签名与未来直连实现。
	_, err := host.Call("plugin.call", map[string]any{
		"id":   modelsCallTarget,
		"op":   usecontract.OpModelsRescan,
		"args": usecontract.RescanRequest{Paths: []string{dest}, Reason: "hub-download-complete"},
	})
	return err
}

// handleJobFinished 是下载器终态回调。只有成功完成且带落盘路径的任务才通知；
// 通知在独立 goroutine 中执行，避免占用下载并发槽。通知失败不改变已完成的下载
// （用户切到模型页时前端仍会自行刷新），仅记录日志。
func (s *Service) handleJobFinished(j hub.Job) {
	if j.State != "done" || strings.TrimSpace(j.Dest) == "" || s.rescan == nil {
		return
	}
	dest := j.Dest
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.rescan(ctx, dest); err != nil {
			log.Printf("use-hub: 下载完成通知模型扫描失败 dest=%s: %v", dest, err)
		}
	}()
}
