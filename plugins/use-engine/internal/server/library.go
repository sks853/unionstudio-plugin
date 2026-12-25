package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/model"
)

// favDoc 是 favorites.json 的磁盘结构。收藏放后端而不是浏览器 localStorage：
// 换浏览器、换机器都得一致，而且服务端筛「只看收藏」时不用把几百条路径塞进 URL。
type favDoc struct {
	Version int      `json:"version"`
	Paths   []string `json:"paths"`
}

type favStore struct {
	mu   sync.Mutex
	path string
}

func newFavStore(cfgPath string) *favStore {
	return &favStore{path: filepath.Join(filepath.Dir(cfgPath), "favorites.json")}
}

func (s *favStore) read() []string {
	b, err := os.ReadFile(s.path)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	var doc favDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil
	}
	out := make([]string, 0, len(doc.Paths))
	seen := map[string]bool{}
	for _, p := range doc.Paths {
		k := model.Key(p)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

func (s *favStore) write(paths []string) error {
	if paths == nil {
		paths = []string{}
	}
	b, err := json.MarshalIndent(favDoc{Version: 1, Paths: paths}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Paths 返回收藏的模型路径（保留用户添加时的原始写法）。
func (s *favStore) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Set 打开或关闭某个模型的收藏，返回最新的完整列表。
func (s *favStore) Set(p string, on bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.read()
	k := model.Key(p)
	out := make([]string, 0, len(cur)+1)
	found := false
	for _, it := range cur {
		if model.Key(it) == k {
			found = true
			if on {
				out = append(out, p)
			}
			continue
		}
		out = append(out, it)
	}
	if on && !found && k != "" {
		out = append(out, p)
	}
	if err := s.write(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Keys 返回归一化后的键集合，服务端筛选用。
func (s *favStore) Keys() map[string]bool {
	out := map[string]bool{}
	for _, p := range s.Paths() {
		out[model.Key(p)] = true
	}
	return out
}

// recentDoc 是 recent.json：模型键 → 最后一次加载成功的时间戳（秒）。
// 放后端是为了「按最近使用排序」在任意设备上都成立。
type recentDoc struct {
	Version int              `json:"version"`
	Models  map[string]int64 `json:"models"`
}

type recentStore struct {
	mu   sync.Mutex
	path string
}

func newRecentStore(cfgPath string) *recentStore {
	return &recentStore{path: filepath.Join(filepath.Dir(cfgPath), "recent.json")}
}

// All 返回「模型路径 → 最近加载时间」的映射，文件缺失或损坏时返回空表。
func (s *recentStore) All() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int64{}
	b, err := os.ReadFile(s.path)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return out
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	var doc recentDoc
	if err := json.Unmarshal(b, &doc); err != nil || doc.Models == nil {
		return out
	}
	for k, v := range doc.Models {
		out[k] = v
	}
	return out
}

// Mark 记下某个模型刚被加载。写盘失败不影响加载本身，所以只返回错误给调用方记日志。
func (s *recentStore) Mark(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := map[string]int64{}
	if b, err := os.ReadFile(s.path); err == nil && len(bytes.TrimSpace(b)) > 0 {
		var doc recentDoc
		if json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &doc) == nil && doc.Models != nil {
			all = doc.Models
		}
	}
	all[model.Key(p)] = time.Now().Unix()
	// 只保留最近 500 条，避免文件无限长。
	if len(all) > 500 {
		type kv struct {
			k string
			v int64
		}
		list := make([]kv, 0, len(all))
		for k, v := range all {
			list = append(list, kv{k, v})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].v > list[j].v })
		all = map[string]int64{}
		for _, it := range list[:500] {
			all[it.k] = it.v
		}
	}
	b, err := json.MarshalIndent(recentDoc{Version: 1, Models: all}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
