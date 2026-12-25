// Package pathutil 统一路径比较口径：Windows 的文件路径忽略大小写，
// 其他系统区分大小写。
//
// 之前各包各写一套（有的 ToLower、有的 EqualFold、有的直接 ==），
// 结果同一份配置在 Windows 上「手写大小写不同」会认成两个目录，
// 在 Linux 上又会把 Models 与 models 误合成一个。这里只保留一份实现。
package pathutil

import (
	"path/filepath"
	"runtime"
	"strings"
)

// foldCase 报告本平台的文件路径是否不区分大小写。
// 只认 Windows：macOS 的 APFS 可以按卷设置，宁可少合并一次，
// 也不要把两个确实不同的目录当成一个。
var foldCase = runtime.GOOS == "windows"

// Clean 去掉首尾空白并归一化分隔符。
func Clean(p string) string {
	return filepath.Clean(strings.TrimSpace(p))
}

// Key 返回用于去重的比较键。
func Key(p string) string {
	k := Clean(p)
	if foldCase {
		k = strings.ToLower(k)
	}
	return k
}

// Equal 判断两个路径是否指向同一位置。
func Equal(a, b string) bool {
	ca, cb := Clean(a), Clean(b)
	if foldCase {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// IsUnder 判断 child 是否位于 parent 之下（与 parent 相同也算）。
func IsUnder(child, parent string) bool {
	c, p := Key(child), Key(parent)
	if p == "" || p == "." {
		return false
	}
	if c == p {
		return true
	}
	return strings.HasPrefix(c, p+string(filepath.Separator))
}

// IsStrictlyUnder 判断 child 是否是 parent 的严格子目录（相同不算）。
func IsStrictlyUnder(child, parent string) bool {
	return !Equal(child, parent) && IsUnder(child, parent)
}
