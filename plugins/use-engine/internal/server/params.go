package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/engine"
	"unionstudio-plugin/plugins/use-engine/internal/model"
)

// modelParams 是一个模型名下的参数：default 是点「加载」时的默认套，
// presets 是用户命名的多套方案（长上下文、省显存、对话、视觉……）。
type modelParams struct {
	Default *engine.Params           `json:"default,omitempty"`
	Presets map[string]engine.Params `json:"presets,omitempty"`
}

func (m modelParams) empty() bool { return m.Default == nil && len(m.Presets) == 0 }

// paramsDoc 是 params.json 的磁盘结构（version 2）。
// version 1 是「路径 → 一套参数」的扁平结构，读取时自动升级，写回时升级为 2。
type paramsDoc struct {
	Version int                        `json:"version"`
	Models  map[string]json.RawMessage `json:"models"`
}

// paramsStore 负责按模型保存参数，文件与 config.json 同目录。
type paramsStore struct {
	mu   sync.Mutex
	path string
}

func newParamsStore(cfgPath string) *paramsStore {
	return &paramsStore{path: filepath.Join(filepath.Dir(cfgPath), "params.json")}
}

// keyOf 把路径归一成索引键，和 model.Key 同一口径。
func keyOf(p string) string { return model.Key(p) }

func (s *paramsStore) read() map[string]modelParams {
	out := map[string]modelParams{}
	b, err := os.ReadFile(s.path)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return out
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	var doc paramsDoc
	if err := json.Unmarshal(b, &doc); err != nil || doc.Models == nil {
		return out
	}
	for k, raw := range doc.Models {
		if mp := decodeModelParams(raw); !mp.empty() {
			out[k] = mp
		}
	}
	return out
}

// decodeModelParams 兼容两种写法：v2 的 {default, presets} 和 v1 的一整套参数。
func decodeModelParams(raw json.RawMessage) modelParams {
	var mp modelParams
	if bytes.Contains(raw, []byte(`"presets"`)) || bytes.Contains(raw, []byte(`"default"`)) {
		_ = json.Unmarshal(raw, &mp)
		return mp
	}
	var flat engine.Params
	if err := json.Unmarshal(raw, &flat); err == nil {
		mp.Default = &flat
	}
	return mp
}

func (s *paramsStore) write(all map[string]modelParams) error {
	doc := paramsDoc{Version: 2, Models: map[string]json.RawMessage{}}
	for k, v := range all {
		if v.empty() {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		doc.Models[k] = json.RawMessage(b)
	}
	b, err := json.MarshalIndent(doc, "", "  ")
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

// Get 取某个模型的默认参数（点「加载」时用的那套）。
func (s *paramsStore) Get(p string) (engine.Params, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mp, ok := s.read()[keyOf(p)]
	if !ok || mp.Default == nil {
		return engine.Params{}, false
	}
	return *mp.Default, true
}

// Put 写入默认参数。
func (s *paramsStore) Put(p string, v engine.Params) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.read()
	k := keyOf(p)
	mp := all[k]
	mp.Default = &v
	all[k] = mp
	return s.write(all)
}

// Delete 删掉默认参数（命名预设保留）。
func (s *paramsStore) Delete(p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.read()
	k := keyOf(p)
	mp := all[k]
	mp.Default = nil
	if mp.empty() {
		delete(all, k)
	} else {
		all[k] = mp
	}
	return s.write(all)
}

// Preset 取一套命名预设。
func (s *paramsStore) Preset(p, name string) (engine.Params, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mp, ok := s.read()[keyOf(p)]
	if !ok {
		return engine.Params{}, false
	}
	v, ok := mp.Presets[name]
	return v, ok
}

// PutPreset 保存一套命名预设；名字为空视同写默认参数。
func (s *paramsStore) PutPreset(p, name string, v engine.Params) error {
	if strings.TrimSpace(name) == "" {
		return s.Put(p, v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.read()
	k := keyOf(p)
	mp := all[k]
	if mp.Presets == nil {
		mp.Presets = map[string]engine.Params{}
	}
	mp.Presets[strings.TrimSpace(name)] = v
	all[k] = mp
	return s.write(all)
}

// DeletePreset 删掉一套命名预设。
func (s *paramsStore) DeletePreset(p, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.read()
	k := keyOf(p)
	mp := all[k]
	delete(mp.Presets, strings.TrimSpace(name))
	if mp.empty() {
		delete(all, k)
	} else {
		all[k] = mp
	}
	return s.write(all)
}

// List 返回某模型全部已保存参数的概览：是否有默认套、有哪些命名预设。
func (s *paramsStore) List(p string) (bool, []string, map[string]engine.Params) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mp, ok := s.read()[keyOf(p)]
	if !ok {
		return false, nil, nil
	}
	names := make([]string, 0, len(mp.Presets))
	for n := range mp.Presets {
		names = append(names, n)
	}
	// 预设顺序要稳定，否则界面上每次刷新都换位置。
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j] < names[j-1]; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	return mp.Default != nil, names, mp.Presets
}

// Count 返回已保存参数的模型数，用于界面提示。
func (s *paramsStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.read())
}

// 硬件探测要起子进程，缓存一分钟，避免每次打开对话框都跑一次。
var hwCache struct {
	mu         sync.Mutex
	at         time.Time
	v          engine.Hardware
	refreshing bool
}

// cachedHardware 返回硬件快照，最多旧一分钟。
//
// 过期时如果有旧值，就先给旧值、后台再探一次。nvidia-smi 本身通常一两百毫秒，
// 但面板两秒一轮询，一旦碰上探测变慢（驱动忙、GPU 正在初始化/重置），同步等
// 会把整条轮询拖成十几秒，看上去就像"面板卡死"。只有完全没探测过（首屏）才同步等。
func cachedHardware() engine.Hardware {
	hwCache.mu.Lock()
	defer hwCache.mu.Unlock()
	if time.Since(hwCache.at) < time.Minute {
		return hwCache.v
	}
	if hwCache.v.VRAMTotalMB > 0 {
		if !hwCache.refreshing {
			hwCache.refreshing = true
			go func() {
				v := engine.ProbeHardware()
				hwCache.mu.Lock()
				hwCache.v = v
				hwCache.at = time.Now()
				hwCache.refreshing = false
				hwCache.mu.Unlock()
			}()
		}
		return hwCache.v
	}
	hwCache.v = engine.ProbeHardware()
	hwCache.at = time.Now()
	return hwCache.v
}
