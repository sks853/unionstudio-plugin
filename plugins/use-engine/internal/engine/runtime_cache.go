package engine

import (
	"encoding/json"
	"os"
	"path/filepath"

	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
)

// 探测一个 backend 要真的把 llama-server 起起来跑 --version。机器上装了十几个
// backend 时，每次开程序都这么干既慢、又会在进程列表里闪过一堆 llama-server。
// 所以把结果落到 runtime-cache.json：启动时只对缓存做一次文件校验，不启动任何子进程；
// 只有用户点“重新检测”、或 exe 被替换过，才重新探测。

// cacheVersion 变化即视为旧缓存，用于在候选来源调整后一次性作废旧结果。
const cacheVersion = 4

type probeCache struct {
	Version     int         `json:"version"`
	ProbedAt    int64       `json:"probed_at"`
	RuntimeDirs []string    `json:"runtime_dirs,omitempty"`
	Items       []cacheItem `json:"items"`
}

type cacheItem struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
	Backend string `json:"backend"`
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Err     string `json:"err,omitempty"`
}

const cacheFileName = "runtime-cache.json"

// DetectCached 优先复用上次探测结果；force 为 true 时强制重新探测并刷新缓存。
// runtimeDirs 参与失效判断：用户增删搜索目录后缓存立刻作废。
func DetectCached(dir, configured string, runtimeDirs []string, force bool) []Runtime {
	cachePath := filepath.Join(dir, cacheFileName)
	if !force {
		if list, ok := readCache(cachePath, configured, runtimeDirs); ok {
			return list
		}
	}
	list := Detect(configured, runtimeDirs)
	writeCache(cachePath, runtimeDirs, list)
	return list
}

func readCache(path, configured string, runtimeDirs []string) ([]Runtime, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var c probeCache
	if err := json.Unmarshal(raw, &c); err != nil || c.Version != cacheVersion || len(c.Items) == 0 {
		return nil, false
	}
	// 搜索目录改过，缓存里的候选集就不可信了。
	if !sameSet(c.RuntimeDirs, runtimeDirs) {
		return nil, false
	}
	// 配置里指定的运行时如果在缓存里没有，说明配置改过，缓存过期。
	if configured != "" {
		found := false
		for _, it := range c.Items {
			if samePath(it.Path, configured) {
				found = true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	out := make([]Runtime, 0, len(c.Items))
	okCount := 0
	for _, it := range c.Items {
		// 缓存里的条目也必须能追溯到授权来源，防止旧版本留下的第三方路径复活。
		if !Authorized(it.Path, runtimeDirs) {
			continue
		}
		st, err := os.Stat(it.Path)
		// 文件被删、被替换（大小或时间变了）都认为缓存不可信。
		if err != nil || st.IsDir() || st.Size() != it.Size || st.ModTime().Unix() != it.Mtime {
			return nil, false
		}
		rt := Runtime{
			Path:    it.Path,
			Name:    filepath.Base(filepath.Dir(it.Path)),
			Backend: it.Backend,
			Version: it.Version,
			OK:      it.OK,
			Err:     it.Err,
		}
		rt.Backend, rt.Score = classify(filepath.Dir(it.Path))
		if it.Version != "" {
			rt.Score += minorOf(it.Version)
		}
		if rt.OK {
			okCount++
		}
		out = append(out, rt)
	}
	if okCount == 0 {
		return nil, false
	}
	sortRuntimes(out)
	return out, true
}

func writeCache(path string, runtimeDirs []string, list []Runtime) {
	c := probeCache{Version: cacheVersion, ProbedAt: 0, RuntimeDirs: runtimeDirs, Items: make([]cacheItem, 0, len(list))}
	for _, rt := range list {
		it := cacheItem{Path: rt.Path, Backend: rt.Backend, Version: rt.Version, OK: rt.OK, Err: rt.Err}
		if st, err := os.Stat(rt.Path); err == nil {
			it.Size = st.Size()
			it.Mtime = st.ModTime().Unix()
		}
		c.Items = append(c.Items, it)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// sameSet 按顺序比较两组目录，路径做了规范化。
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !samePath(a[i], b[i]) {
			return false
		}
	}
	return true
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return pathutil.Equal(a, b)
	}
	return pathutil.Equal(aa, bb)
}
