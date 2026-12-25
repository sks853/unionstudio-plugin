package hub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 页面归属：容器插件可以在包里自带页面，宿主只给挂载点和接口。
//
// 为什么不再把页面写死在平台里：页面是插件的东西。装一个容器，页面上该有什么、
// 检索框长什么样、结果怎么排，都是这个容器作者的判断；平台只需要知道
// 「把这块地方交给它」，以及「它要的数据从哪几个接口取」。
//
// 包内约定：
//
//	plugin.json      "page": "page.html"    容器声明的页面（HTML 片段）
//	view/view.js    来源插件自带的结果视图（可选）
//
// 两处都只允许包内相对路径，扩展名白名单写死，避免插件读到自己目录之外的文件。

const (
	// PageFile 是容器页面缺省文件名；清单里 page 为空时按这个名字找。
	PageFile = "page.html"
	// ViewDir 与 ViewFile 是来源插件的视图约定。
	ViewDir  = "view"
	ViewFile = "view.js"
	// pageMaxBytes / viewMaxBytes 是页面与视图的大小上限：它们会被塞进浏览器，
	// 一个几 MB 的包内文件既不该被读，也不该被传。
	pageMaxBytes = 512 << 10
	viewMaxBytes = 256 << 10
)

// ErrNoPage 表示容器没有自带页面，界面应退回平台缺省布局。
var ErrNoPage = errors.New("容器没有自带页面")

// PagePath 返回容器声明的页面文件路径；没声明时用 page.html。
// 清单不可读时返回空串——调用方据此走缺省布局，而不是报错。
func PagePath(dir string) string {
	if dir == "" {
		return ""
	}
	name := PageFile
	if m, err := ReadManifest(dir); err == nil && m.Page != "" {
		name = m.Page
	}
	p := filepath.Join(dir, filepath.FromSlash(name))
	// 兜一层：清单已经校验过，这里再确认没跳出包目录。
	if rel, err := filepath.Rel(dir, p); err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return p
}

// ReadPage 读容器自带的页面。文件不存在时返回 ErrNoPage，调用方退回缺省布局。
func ReadPage(dir string) (string, error) {
	p := PagePath(dir)
	if p == "" {
		return "", ErrNoPage
	}
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return "", ErrNoPage
	}
	if fi.Size() > pageMaxBytes {
		return "", fmt.Errorf("%s 超过 %d KB，不加载", filepath.Base(p), pageMaxBytes>>10)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", ErrNoPage
	}
	return string(b), nil
}

// PageExists 报告容器包里有没有自带页面。
func PageExists(dir string) bool {
	p := PagePath(dir)
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Size() <= pageMaxBytes
}

// HasView 报告来源插件包里有没有自带视图。
func HasView(dir string) bool {
	if dir == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, ViewDir, ViewFile))
	return err == nil && !fi.IsDir() && fi.Size() <= viewMaxBytes
}

// ReadView 读来源插件的视图脚本。
func ReadView(dir, name string) ([]byte, error) {
	if name != ViewFile {
		return nil, errors.New("只能取 " + ViewFile)
	}
	if dir == "" {
		return nil, os.ErrNotExist
	}
	p := filepath.Join(dir, ViewDir, ViewFile)
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return nil, os.ErrNotExist
	}
	if fi.Size() > viewMaxBytes {
		return nil, fmt.Errorf("%s 超过 %d KB，不加载", ViewFile, viewMaxBytes>>10)
	}
	return os.ReadFile(p)
}
