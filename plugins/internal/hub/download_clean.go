package hub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"unionstudio-plugin/plugins/internal/pathutil"
)

// shardPattern 匹配 llama.cpp 的分片后缀，例如 -00001-of-00003.gguf。
var shardPattern = regexp.MustCompile(`-\d{5}-of-\d{5}(\.gguf)$`)

func shardBase(name string) string {
	return shardPattern.ReplaceAllString(name, "$1")
}

// RemoveJobFiles 删除一条下载任务的目标文件及同目录、同基线的分片；
// 目录空了顺手向上回收，直到碰到允许根 roots 之一（根本身不删）。
//
// roots 是允许删除的范围（模型目录 + 下载位置，或独立进程自己的下载沙箱），
// 范围外、空 roots、空路径一律拒绝，避免任务记录里的异常路径删到别处。
// 只动同一基线的文件，不碰同目录下其它模型。
func RemoveJobFiles(dest string, roots []string) (int, error) {
	if strings.TrimSpace(dest) == "" {
		return 0, fmt.Errorf("这条任务没有记录落盘路径")
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return 0, fmt.Errorf("路径非法")
	}
	if !anyUnder(abs, roots) {
		return 0, fmt.Errorf("文件不在模型目录内，已拒绝删除")
	}

	dir := filepath.Dir(abs)
	base := shardBase(filepath.Base(abs))
	names := []string{filepath.Base(abs)}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			if shardBase(e.Name()) == base {
				names = append(names, e.Name())
			}
		}
	}

	removed := 0
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return removed, fmt.Errorf("删除 %s 失败：%v", n, err)
		}
		removed++
	}

	// 仓库目录空了就往上逐级删，直到碰到允许根；非空时 os.Remove 失败，停手即可。
	for d := dir; !isRootDir(d, roots); {
		if err := os.Remove(d); err != nil {
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return removed, nil
}

func anyUnder(dir string, roots []string) bool {
	for _, root := range roots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if pathutil.IsUnder(dir, r) {
			return true
		}
	}
	return false
}

// isRootDir 报告 dir 是否就是某个允许范围的根，根目录本身不能删。
func isRootDir(dir string, roots []string) bool {
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		if abs, err := filepath.Abs(r); err == nil && pathutil.Equal(abs, dir) {
			return true
		}
	}
	return false
}
