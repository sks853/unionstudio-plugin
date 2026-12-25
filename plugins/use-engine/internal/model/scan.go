// Package model 扫描本地 GGUF 文件：解析头部元数据、识别分片与视觉投影、
// 合并重复文件并按条件筛选。
package model

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry 是模型库里的一个可加载模型（分片的后续分片会被折叠掉）。
type Entry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	Arch    string `json:"arch"`
	Quant   string `json:"quant"`
	Size    int64  `json:"size"`
	Ctx     int    `json:"ctx"`
	Blocks  int    `json:"blocks"`
	Shard   int    `json:"shard"`
	Shards  int    `json:"shards"`
	ModTime int64  `json:"mod_time"`
	Vision  bool   `json:"vision"`
	Err     string `json:"err,omitempty"`
	// Paths 是"同一份内容"的所有位置。同名的两个文件如果内容一致（大小相同、
	// 首尾采样哈希一致），就是同一份模型的副本，只算一个模型，这里列出它的
	// 全部目录；只有内容真的不同才在界面上报重名。
	Paths []string `json:"paths,omitempty"`
	// Conflict 记下"和它同名的另一个文件"。模型名只从文件名派生，两个目录里
	// 各放一份同名文件时，名字必然撞车：界面上要好认，加载时也要说清楚
	// 撞的是哪一份，不能含糊成"已经加载，直接用它"。
	Conflict     string `json:"conflict,omitempty"`
	ConflictDiff bool   `json:"conflict_diff,omitempty"` // 两份大小不同 → 内容必然不是同一份
}

type cacheKey struct {
	path  string
	size  int64
	mtime int64
}

var (
	cacheMu sync.RWMutex
	cache   = map[cacheKey]Entry{}
)

// Scan 扫描若干目录下的 GGUF 文件。分片模型只保留第一片，
// mmproj（视觉投影）不当作可加载模型。
func Scan(dirs []string) ([]Entry, error) {
	type found struct {
		path string
		size int64
		mod  int64
	}
	var files []found
	seen := map[string]bool{}
	// 目录本身也可能重叠：两个配置项经 junction / 符号链接指向同一个物理目录，
	// 或者一个是另一个的父目录。按真实路径记一遍，同一个物理目录只走一遍，
	// 否则同一批文件会被收两遍，模型库里出两条一模一样的记录。
	seenRoot := map[string]bool{}
	// 记下每个目录里有没有 mmproj：有就说明同目录的主模型能看图。
	projDirs := map[string]bool{}

	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		root, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			continue
		}
		realRoot := root
		if real, err := filepath.EvalSymlinks(root); err == nil {
			realRoot = real
		}
		if key := strings.ToLower(filepath.Clean(realRoot)); seenRoot[key] {
			continue
		} else {
			seenRoot[key] = true
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(p), ".gguf") {
				return nil
			}
			if IsProjector(p) {
				projDirs[strings.ToLower(filepath.Dir(p))] = true
				return nil
			}
			if IsMTP(p) {
				return nil
			}
			if cur, total := ParseShard(filepath.Base(p)); total > 1 && cur > 1 {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if seen[p] {
				return nil
			}
			seen[p] = true
			files = append(files, found{path: p, size: info.Size(), mod: info.ModTime().Unix()})
			if len(files) > 5000 {
				return filepath.SkipAll
			}
			return nil
		})
	}

	out := make([]Entry, len(files))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Add(1)
		go func(i int, f found) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = entryFor(f.path, f.size, f.mod)
		}(i, f)
	}
	wg.Wait()

	// 名字里没写 mmproj、但架构是投影网络的，也一并剔掉，免得模型库里
	// 多出一个点了就报错的卡片。
	kept := out[:0]
	for _, e := range out {
		if isProjectorArch(e.Arch) {
			continue
		}
		kept = append(kept, e)
	}
	out = kept

	// 同名又同内容 = 同一份模型的副本，合成一行，把各个目录列在 Paths 里。
	// 这一步必须在算 Vision 之前：合并会换主路径，Vision 得按新目录重新判断。
	out = mergeDuplicates(out)

	// Vision 依赖同目录的文件，不进缓存，每次扫描回填。
	for i := range out {
		out[i].Vision = projDirs[strings.ToLower(out[i].Dir)]
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Path < out[j].Path
	})

	// 同名分组：名字是唯一标识，撞名就意味着这几个文件里只有一个能加载。
	// 先把对家记下来，界面和报错才有话可说。
	byName := map[string][]int{}
	for i := range out {
		byName[out[i].Name] = append(byName[out[i].Name], i)
	}
	for _, idxs := range byName {
		if len(idxs) < 2 {
			continue
		}
		for _, i := range idxs {
			for _, j := range idxs {
				if i == j {
					continue
				}
				out[i].Conflict = out[j].Path
				if out[i].Size != out[j].Size {
					out[i].ConflictDiff = true
				}
			}
		}
	}
	return out, nil
}

// mergeDuplicates 把"同名 + 同内容"的文件合并成一条记录：
// 主路径取排序后的第一个，其余位置记进 Paths。内容不同的一律不动，
// 留给后面标 Conflict。
func mergeDuplicates(in []Entry) []Entry {
	byName := map[string][]int{}
	for i := range in {
		byName[in[i].Name] = append(byName[in[i].Name], i)
	}
	drop := map[int]bool{}
	for _, idxs := range byName {
		if len(idxs) < 2 {
			continue
		}
		// 按大小分桶：大小不同必然不是同一份，直接跳过读盘。
		buckets := map[int64][]int{}
		for _, i := range idxs {
			buckets[in[i].Size] = append(buckets[in[i].Size], i)
		}
		for _, bucket := range buckets {
			if len(bucket) < 2 {
				continue
			}
			byFp := map[string][]int{}
			for _, i := range bucket {
				fp := Fingerprint(in[i].Path, in[i].Size, in[i].ModTime)
				if fp == "" {
					// 读不出来就不合并：宁可显示两行，也不能把两份不同的模型并掉。
					continue
				}
				byFp[fp] = append(byFp[fp], i)
			}
			for _, same := range byFp {
				if len(same) < 2 {
					continue
				}
				paths := make([]string, 0, len(same))
				for _, i := range same {
					paths = append(paths, in[i].Path)
				}
				sort.Strings(paths)
				base := same[0]
				in[base].Paths = paths
				in[base].Path = paths[0]
				in[base].Dir = filepath.Dir(paths[0])
				for _, i := range same[1:] {
					drop[i] = true
				}
			}
		}
	}
	if len(drop) == 0 {
		return in
	}
	out := make([]Entry, 0, len(in)-len(drop))
	for i := range in {
		if !drop[i] {
			out = append(out, in[i])
		}
	}
	return out
}

// IsProjector 判断一个 gguf 是不是视觉投影（mmproj）文件。这类文件不能单独
// 当模型加载，只能作为主模型的 --mmproj 参数，所以扫描时直接跳过。
// 仓库的命名五花八门：mmproj-xxx.gguf、xxx-mmproj.gguf、xxx-mmproj-f16.gguf，
// 所以按子串判断而不是只认前缀。
func IsProjector(name string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return strings.Contains(base, "mmproj")
}

// IsMTP 判断一个 gguf 是不是多 token 预测（MTP）头文件。它只用于配合主模型
// 加速解码，本身缺主干权重，单独加载必失败；但文件名和普通模型没区别，
// 摆在模型库里只会让人误点，所以扫描时跳过。
// 常见两种写法：mtp-xxx.gguf、xxx-mtp.gguf。
func IsMTP(name string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return strings.HasPrefix(base, "mtp-") || strings.HasPrefix(base, "mtp_") ||
		strings.HasSuffix(base, "-mtp") || strings.HasSuffix(base, "_mtp")
}

// isProjectorArch 兜底：文件名里没写 mmproj，但架构字段表明它是投影网络。
func isProjectorArch(arch string) bool {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "clip", "projector", "mtmd", "vit", "siglip":
		return true
	}
	return false
}

func entryFor(path string, size, mod int64) Entry {
	key := cacheKey{path: path, size: size, mtime: mod}
	cacheMu.RLock()
	if e, ok := cache[key]; ok {
		cacheMu.RUnlock()
		return e
	}
	cacheMu.RUnlock()

	meta, err := ParseFile(path)
	total := size
	if meta.Size > total {
		total = meta.Size // 分片模型：ParseFile 已把各分片求和
	}
	e := Entry{
		Path:    path,
		Dir:     filepath.Dir(path),
		Name:    displayName(path, meta),
		Arch:    meta.Arch,
		Quant:   meta.Quant,
		Size:    total,
		Ctx:     meta.ContextSize,
		Blocks:  meta.BlockCount,
		Shard:   meta.Shard,
		Shards:  meta.Shards,
		ModTime: mod,
	}
	if err != nil {
		e.Err = meta.ParseErr
		if e.Err == "" {
			e.Err = err.Error()
		}
	}

	cacheMu.Lock()
	cache[key] = e
	if len(cache) > 4000 {
		cache = map[cacheKey]Entry{key: e}
	}
	cacheMu.Unlock()
	return e
}

// displayName 优先用文件主名（用户认得出来），去掉分片后缀。
func displayName(path string, meta Meta) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if cur, total := ParseShard(filepath.Base(path)); total > 1 && cur == 1 {
		base = strings.TrimSuffix(base, "-00001-of-"+pad5(total))
	}
	if base == "" && meta.Name != "" {
		return meta.Name
	}
	return base
}

func pad5(n int) string {
	s := "00000"
	d := []byte(s)
	for i, v := len(s)-1, n; i >= 0 && v > 0; i, v = i-1, v/10 {
		d[i] = byte('0' + v%10)
	}
	return string(d)
}

// Stat 判断文件是否还在，用于加载前的快速校验。
func Stat(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// ModTimeOf 返回文件修改时间，给前端做“最近使用”排序用。
func ModTimeOf(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}
