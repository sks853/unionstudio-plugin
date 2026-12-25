//go:build !windows

package server

import "errors"

// pickFolder 只在 Windows 上实现：其它系统没有可用的原生目录选择器。
func pickFolder(title, initial string) (string, error) {
	return "", errors.New("当前系统不支持弹出系统目录选择器，请手动填写路径")
}
