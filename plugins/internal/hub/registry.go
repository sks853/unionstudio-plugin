package hub

import (
	"fmt"
	"sort"
	"sync"
)

// Registry 保存在用的模型库来源，以及声明它们挂在哪儿的容器。
//
// 默认来源是「当前没指定 source 时用哪个」：按配置顺序排，配置保存时整体替换，
// 正在跑的下载任务持旧指针继续跑完。
//
// 容器不参与来源查找：它没有进程，只在界面上决定「有没有这一页」。
// 两者一起替换，是为了让一次配置变更（装/删/停用）同时生效，不出现
// 「导航已经没了、页面还在」这种半新半旧的状态。
type Registry struct {
	mu         sync.RWMutex
	order      []string
	byID       map[string]Source
	def        string
	containers []ContainerInfo
}

// NewRegistry 创建空注册表，随后用 Replace 填充。
func NewRegistry() *Registry {
	return &Registry{byID: map[string]Source{}}
}

// Replace 用一组新来源与容器整体替换；def 为空或不是可用来源时退回第一个来源。
func (r *Registry) Replace(srcs []Source, containers []ContainerInfo, def string) {
	order := make([]string, 0, len(srcs))
	byID := make(map[string]Source, len(srcs))
	for _, s := range srcs {
		if s == nil {
			continue
		}
		id := s.ID()
		if id == "" {
			continue
		}
		if _, dup := byID[id]; dup {
			continue
		}
		order = append(order, id)
		byID[id] = s
	}
	if _, ok := byID[def]; !ok {
		def = ""
		if len(order) > 0 {
			def = order[0]
		}
	}
	cts := make([]ContainerInfo, 0, len(containers))
	cts = append(cts, containers...)
	r.mu.Lock()
	r.order, r.byID, r.def, r.containers = order, byID, def, cts
	r.mu.Unlock()
}

// Containers 按配置顺序返回全部容器（含没加载的），没有容器时返回空切片。
func (r *Registry) Containers() []ContainerInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ContainerInfo, len(r.containers))
	copy(out, r.containers)
	return out
}

// Get 按 id 取来源；id 为空时取默认来源。
func (r *Registry) Get(id string) (Source, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if id == "" {
		id = r.def
	}
	s, ok := r.byID[id]
	if !ok {
		return nil, fmt.Errorf("%w：%s", ErrSourceNotFound, id)
	}
	return s, nil
}

// Default 返回默认来源，没有可用来源时返回 nil。
func (r *Registry) Default() Source {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byID[r.def]
}

// DefaultID 返回默认来源的 id。
func (r *Registry) DefaultID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.def
}

// List 按配置顺序返回全部来源的描述。
func (r *Registry) List() []SourceInfo {
	r.mu.RLock()
	order := append([]string(nil), r.order...)
	def := r.def
	byID := make(map[string]Source, len(r.byID))
	for k, v := range r.byID {
		byID[k] = v
	}
	r.mu.RUnlock()

	out := make([]SourceInfo, 0, len(order))
	for _, id := range order {
		s := byID[id]
		info := describe(s)
		info.ID = id
		out = append(out, info)
	}
	// 默认来源排第一，其余保持配置顺序，界面下拉不必再排序。
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := out[i].ID == def, out[j].ID == def
		if ai != aj {
			return ai
		}
		return false
	})
	return out
}

// describe 取来源的展示信息；插件自己知道得更多，没有 Info 的用固定描述。
func describe(s Source) SourceInfo {
	if p, ok := s.(interface{ Info() SourceInfo }); ok {
		return p.Info()
	}
	caps := []string{"search", "files", "resolve"}
	if _, ok := s.(Detailer); ok {
		caps = append(caps, "detail", "siblings", "logo")
	}
	return SourceInfo{
		ID:         s.ID(),
		Name:       s.Name(),
		Kind:       KindRepoSource,
		Container:  DefaultContainer,
		UIMode:     UIModeDeclarative,
		Enabled:    true,
		Loaded:     true,
		Capable:    caps,
		Offline:    s.Offline(),
		OfflineMsg: s.OfflineMsg(),
	}
}
