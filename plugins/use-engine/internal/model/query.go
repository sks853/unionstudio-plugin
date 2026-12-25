package model

import (
	"path/filepath"
	"sort"
	"strings"
)

// Key 把模型路径归一成索引键：绝对、小写、干净路径。
// 收藏、最近使用、参数预设都用它当键，避免同一模型因为大小写或斜杠差异存成两份。
func Key(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return strings.ToLower(filepath.Clean(p))
}

// Matches 判断模型是否命中检索词。名称、架构、量化、路径都参与匹配，
// 这样用户既能搜 "qwen" 也能搜目录名。
func Matches(e Entry, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(e.Name + " " + e.Arch + " " + e.Quant + " " + e.Path)
	return strings.Contains(hay, q)
}

// SortBy 原地排序。recent 是 路径→最近使用秒；pinned 命中的永远排在前面。
// by 支持 name / size / ctx / recent / quant，未知值按 name 处理。
func SortBy(entries []Entry, by string, recent map[string]int64, pinned map[string]bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if pinned != nil {
			pa := pinned[Key(a.Path)]
			pb := pinned[Key(b.Path)]
			if pa != pb {
				return pa
			}
		}
		switch by {
		case "size":
			if a.Size != b.Size {
				return a.Size > b.Size
			}
		case "ctx":
			if a.Ctx != b.Ctx {
				return a.Ctx > b.Ctx
			}
		case "recent":
			ra, rb := recent[Key(a.Path)], recent[Key(b.Path)]
			if ra != rb {
				return ra > rb
			}
		case "quant":
			if !strings.EqualFold(a.Quant, b.Quant) {
				return strings.ToLower(a.Quant) < strings.ToLower(b.Quant)
			}
		}
		na, nb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if na != nb {
			return na < nb
		}
		return a.Path < b.Path
	})
}

// Page 按 offset/limit 切一段，返回切片和是否还有更多。
// limit<=0 表示不限，直接返回剩余全部。
func Page(entries []Entry, offset, limit int) ([]Entry, bool) {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(entries) {
		return nil, false
	}
	rest := entries[offset:]
	if limit <= 0 || limit >= len(rest) {
		return rest, false
	}
	return rest[:limit], true
}
