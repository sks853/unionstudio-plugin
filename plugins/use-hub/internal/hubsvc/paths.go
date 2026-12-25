package hubsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/pathutil"
)

// modelsCallTarget 是当前承载「本地模型域」的插件 id。
//
// USE 现阶段模型目录、扫描与运行时仍合并在 use-engine 单进程内；契约里的
// use-models 是未来按域再拆后的目标 id。等那一刀落地，这里改为
// usecontract.ModelsID（或改由组装 values 注入），调用方与下载逻辑不用动。
const modelsCallTarget = "use-engine"

// 目录/落盘校验的用户可见错误，文案与 USE 0.9.5 单体保持一致。
var (
	errNoModelDir   = errors.New("请先在本地模型页配置模型目录或下载位置")
	errDirOutside   = errors.New("下载目录必须是已配置的模型目录及其子目录")
	errEmptyRepoFile = errors.New("仓库名和文件名不能为空")
	errBadRepoName  = errors.New("非法的仓库名")
	errNoHostChannel = errors.New("宿主调用通道尚未就绪")
)

// PathsProvider 向模型域查询下载/模型目录。测试可注入假实现，
// 生产实现经宿主 plugin.call 调 use-engine 的 models.paths。
type PathsProvider interface {
	ModelsPaths(ctx context.Context) (usecontract.Paths, error)
}

// pathsFunc 让普通函数成为 PathsProvider。
type pathsFunc func(context.Context) (usecontract.Paths, error)

func (f pathsFunc) ModelsPaths(ctx context.Context) (usecontract.Paths, error) {
	return f(ctx)
}

// BindHost 由 sdk 常驻回调注入宿主通道。HTTP 服务启动早于首次 plugin.call，
// 因此 host 延迟到第一帧回调时绑定；并发读写下用读写锁保护。
func (s *Service) BindHost(host *sdk.Host) {
	s.hostMu.Lock()
	s.host = host
	s.hostMu.Unlock()
}

// hostModelsPaths 是默认目录查询实现：经宿主 plugin.call 调当前承载模型域的
// use-engine。测试可通过 SetPathsProvider 注入假实现覆盖它。
func (s *Service) hostModelsPaths(_ context.Context) (usecontract.Paths, error) {
	s.hostMu.RLock()
	host := s.host
	s.hostMu.RUnlock()
	if host == nil {
		return usecontract.Paths{}, errNoHostChannel
	}
	// sdk.Host.Call 自带 30s 超时，不接受外部 ctx；目录查询是毫秒级控制面调用。
	raw, err := host.Call("plugin.call", map[string]any{
		"id": modelsCallTarget,
		"op": usecontract.OpModelsPaths,
	})
	if err != nil {
		return usecontract.Paths{}, err
	}
	return decodePaths(raw)
}

// decodePaths 从 plugin.call 的返回帧里解出 Paths。
//
// 宿主各层可能把目标插件的 Response 原样返回，也可能再包一层 data/result；
// 这里兼容「直接 Paths」「{data: Paths}」「{result: {data: Paths}}」三种形态。
// 用户未配置任何目录时返回的是空 Paths（model_dirs 为 null），这不是错误。
func decodePaths(raw json.RawMessage) (usecontract.Paths, error) {
	var p usecontract.Paths
	if err := json.Unmarshal(raw, &p); err == nil && jsonHasKey(raw, "model_dirs") {
		return p, nil
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return usecontract.Paths{}, fmt.Errorf("models.paths 返回无法解析: %w", err)
	}
	for _, cand := range []json.RawMessage{env.Data, env.Result} {
		if len(cand) == 0 {
			continue
		}
		if err := json.Unmarshal(cand, &p); err == nil && jsonHasKey(cand, "model_dirs") {
			return p, nil
		}
		var inner struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(cand, &inner); err == nil && len(inner.Data) > 0 {
			if err := json.Unmarshal(inner.Data, &p); err == nil && jsonHasKey(inner.Data, "model_dirs") {
				return p, nil
			}
		}
	}
	return usecontract.Paths{}, errors.New("models.paths 返回缺少目录字段")
}

// jsonHasKey 报告一段 JSON 对象里是否存在指定顶层键（值可以是 null）。
func jsonHasKey(raw json.RawMessage, key string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	_, ok := m[key]
	return ok
}

// modelRoots 返回下载落盘允许校验的模型根：模型目录 + 显式下载目录。
// 下载目录按 USE 约束本就必须是某个模型目录的子目录，两者都放入可避免
// 配置只填了下载目录时误拒。
func modelRoots(p usecontract.Paths) []string {
	roots := make([]string, 0, len(p.ModelDirs)+1)
	for _, d := range p.ModelDirs {
		if strings.TrimSpace(d) != "" {
			roots = append(roots, d)
		}
	}
	if strings.TrimSpace(p.DownloadDir) != "" {
		roots = append(roots, p.DownloadDir)
	}
	return roots
}

// deleteRoots 返回删除下载文件时允许回收的根：模型/下载目录，外加 hub 自己的
// 下载沙箱（模型域不可达降级、或插件自身发起的下载都落在沙箱里）。
func deleteRoots(p usecontract.Paths, sandbox string) []string {
	roots := modelRoots(p)
	if strings.TrimSpace(sandbox) != "" {
		roots = append(roots, sandbox)
	}
	return roots
}

// planDownload 决定一次下载的落盘目录与路径校验根。
//
//   - reachable=true（模型域在线）：显式 dir > 下载目录 > 第一个模型目录；
//     一个目录都没有时返回 errNoModelDir，引导用户先配置，而不是静默下到
//     hub 沙箱导致文件扫描不到。显式/配置目录都必须位于模型根之内。
//   - reachable=false（模型插件未安装/调用失败）：按 usecontract 约定降级到
//     hub 自身下载沙箱，不把仓库下载与模型域硬绑定。
func planDownload(explicitDir string, p usecontract.Paths, sandbox string, reachable bool) (string, []string, error) {
	sandbox = strings.TrimSpace(sandbox)
	if !reachable {
		if sandbox == "" {
			return "", nil, errNoModelDir
		}
		abs, err := filepath.Abs(sandbox)
		if err != nil {
			return "", nil, errors.New("下载目录非法")
		}
		return abs, []string{abs}, nil
	}

	roots := modelRoots(p)
	chosen := strings.TrimSpace(explicitDir)
	if chosen == "" {
		chosen = hub.ResolveDownloadDir(p.DownloadDir, p.ModelDirs, "")
	}
	if chosen == "" {
		return "", deleteRoots(p, sandbox), errNoModelDir
	}
	abs, err := filepath.Abs(chosen)
	if err != nil {
		return "", roots, errors.New("下载目录非法")
	}
	if !withinAny(abs, roots) {
		return "", roots, errDirOutside
	}
	return abs, deleteRoots(p, sandbox), nil
}

// joinDest 复刻单体的仓库名/文件名安全拼接：repo 是远端标识（可能带 "/" 分段），
// 但不允许反斜杠、盘符冒号或 ".." 逃逸；最终文件必须仍在 dir 内。
func joinDest(dir, repo, file string) (string, error) {
	name := filepath.Base(strings.TrimSpace(file))
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" || name == "" || name == "." || name == ".." {
		return "", errEmptyRepoFile
	}
	if strings.ContainsAny(repo, `\:`) || strings.Contains(repo, "..") {
		return "", errBadRepoName
	}
	dest := filepath.Join(dir, filepath.FromSlash(repo), name)
	if !pathutil.IsUnder(dest, dir) {
		return "", errBadRepoName
	}
	return dest, nil
}

func withinAny(path string, roots []string) bool {
	for _, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if pathutil.IsUnder(path, abs) {
			return true
		}
	}
	return false
}
