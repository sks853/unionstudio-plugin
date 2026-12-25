// Package webui 承载 USE 各业务插件共享的前端外壳与构建期内嵌资产。
//
// US 内核按插件反代 /plugin/<id>/，各域页面（当前是 use-engine 的运行时/模型页
// 与 use-hub 的仓库页）共用同一份 engine.js/engine.css 与 fetch 前缀注入逻辑。
// Go 的 //go:embed 不能跨模块目录引用父级文件，因此把共享资产放在这个可被任意
// 业务插件引用的 internal 包里，避免在多个插件目录复制出会漂移的前端副本。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

//go:embed assets/engine.js assets/engine.css
var assetFS embed.FS

// Assets 返回去掉 assets/ 前缀的静态资源文件系统，直接挂到 /engine/assets/。
func Assets() fs.FS {
	sub, err := fs.Sub(assetFS, "assets")
	if err != nil {
		// 嵌入目录在编译期固定存在，出错只可能是构建布局被破坏。
		panic("webui: 嵌入 assets 目录缺失: " + err.Error())
	}
	return sub
}

var (
	cssTagRe = regexp.MustCompile(`(?s)<link[^>]*engine\.css[^>]*>`)
	jsTagRe  = regexp.MustCompile(`(?s)<script[^>]*engine\.js[^>]*>\s*</script>`)
)

// PrepareFragment 处理业务页面片段：去掉片段自带的 css/js 引用（由外壳统一注入），
// 并把绝对 /engine/assets/ 引用改成相对路径，使页面挂在 /plugin/<id>/?view= 下时
// 静态资源仍从当前插件前缀加载。
func PrepareFragment(body string) string {
	body = cssTagRe.ReplaceAllString(body, "")
	body = jsTagRe.ReplaceAllString(body, "")
	return strings.ReplaceAll(body, `="/engine/assets/`, `="engine/assets/`)
}

// Render 输出包裹完整文档外壳的页面。title 是标签页标题，page 写入
// <body data-page> 供 engine.js 决定初始化哪一屏；fragment 是已 Prepare 的 HTML。
// 三者均来自编译期出厂文件与服务端固定标题，不接受终端用户输入。
func Render(w http.ResponseWriter, title, page, fragment string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	html := shell
	html = strings.ReplaceAll(html, "__TITLE__", title)
	html = strings.ReplaceAll(html, "__PAGE__", page)
	html = strings.ReplaceAll(html, "__BODY__", fragment)
	_, _ = w.Write([]byte(html))
}

// shell 与历史 use-engine 单插件外壳保持一致：在 engine.js 之前注入反代前缀，
// 把绝对 /api/、/engine/ 的 fetch 自动补成 /plugin/<id> 前缀。前缀取自当前
// location.pathname，因此同一份外壳无需知道自己被哪个插件 id 挂载。
const shell = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>__TITLE__</title>
<link rel="stylesheet" href="engine/assets/engine.css">
</head>
<body data-page="__PAGE__">
__BODY__
<script>
(function () {
  var base = location.pathname.replace(/\/+$/, "");
  window.__USE_BASE__ = base;
  var origFetch = window.fetch ? window.fetch.bind(window) : null;
  if (!origFetch) return;
  function prefixed(path) {
    return path.charAt(0) === "/" &&
      (path.indexOf("/api/") === 0 || path.indexOf("/engine/") === 0)
      ? base + path : path;
  }
  window.fetch = function (input, init) {
    try {
      if (typeof input === "string") {
        input = prefixed(input);
      } else if (input && typeof input === "object" && input.url) {
        var u = new URL(input.url, location.href);
        if (u.origin === location.origin &&
            (u.pathname.indexOf("/api/") === 0 || u.pathname.indexOf("/engine/") === 0)) {
          var nu = base + u.pathname + u.search;
          input = new Request(nu, input);
        }
      }
    } catch (e) {}
    return origFetch(input, init);
  };
})();
</script>
<script src="engine/assets/engine.js"></script>
</body>
</html>
`
