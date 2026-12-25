// use-engine 是 UnionStudio Engine 的 USP 常驻插件：把原 USE 0.9.5 的引擎接口与
// 四页界面挂到 US 内核的插件反代之后。平台注入 US_PORT_HTTP 与 US_DATA_DIR，
// 插件自己监听回环端口、自己出页面与 /api，内核负责生命周期、鉴权与 /plugin/use-engine/ 反代。
//
// 第一版按业务域拆分前先以单进程承载全部接口（internal 仍按 config/engine/hub/model/server
// 分层）；页面按内核菜单 ?view=<dash|runtime|models|hub> 输出对应片段。
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"unionstudio/platform/plugin"
	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/use-engine/internal/config"
	"unionstudio-plugin/plugins/use-engine/internal/engine"
	"unionstudio-plugin/plugins/use-engine/internal/server"
)

// version 由 usbuild 按清单版本注入；脱离构建时保留可运行占位。
var (
	version = "0.10.0-dev"
	commit  = "none"
	builtAt = ""
)

//go:embed web/pages/*.html
var pageFS embed.FS

//go:embed web/assets/*
var assetFS embed.FS

var (
	cssTagRe = regexp.MustCompile(`(?s)<link[^>]*engine\.css[^>]*>`)
	jsTagRe  = regexp.MustCompile(`(?s)<script[^>]*engine\.js[^>]*>\s*</script>`)
)

var viewTitles = map[string]string{
	"dash":    "全局面板",
	"runtime": "运行时",
	"models":  "本地模型",
	"hub":     "模型仓库",
}

func main() {
	port := os.Getenv(plugin.PortEnv("http"))
	dataDir := os.Getenv(plugin.EnvDataDir)
	if port == "" || dataDir == "" {
		fmt.Fprintln(os.Stderr, "未注入端口 "+plugin.PortEnv("http")+" 或数据目录 "+plugin.EnvDataDir+"：插件只能由平台启动")
		os.Exit(1)
	}

	cfgPath := filepath.Join(dataDir, "engine.json")
	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)
	cfgExisted := true
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		cfgExisted = false
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取引擎配置失败: "+err.Error())
		os.Exit(1)
	}

	// 把随包的 hub 容器与默认来源释放到数据目录，并完成一次性种子登记；
	// 全新数据目录同时把默认 engine.json 落盘。用户删除来源后不会被加回。
	seedBundledHub(exeDir, dataDir)
	if registerHubSeeds(&cfg, dataDir) || !cfgExisted {
		if serr := config.Save(cfgPath, cfg); serr != nil {
			fmt.Fprintln(os.Stderr, "写入引擎配置失败: "+serr.Error())
		}
	}

	runtimes := engine.DetectCached(dataDir, cfg.LlamaServer, cfg.RuntimeDirs, false)
	mgr := engine.NewManager(engine.Runtime{}, cfg.MaxInstances, time.Duration(cfg.LoadTimeoutSec)*time.Second)
	srv := server.New(cfgPath, cfg, mgr, version, commit, builtAt)
	srv.AdoptRuntimes(runtimes)
	// 跑在内核反代之后：不对外声明引擎自己的监听口，界面地址由内核统一给出。
	srv.SetPublicListen("")

	mux := http.NewServeMux()
	for _, rt := range srv.KernelRoutes() {
		mux.HandleFunc(rt.Method+" "+rt.Pattern, rt.Handler)
	}

	assetsSub, err := fs.Sub(assetFS, "web/assets")
	if err != nil {
		fmt.Fprintln(os.Stderr, "静态资源目录缺失: "+err.Error())
		os.Exit(1)
	}
	mux.Handle("GET /engine/assets/",
		http.StripPrefix("/engine/assets/", http.FileServerFS(assetsSub)))
	mux.HandleFunc("GET /", serveIndex)

	addr := "127.0.0.1:" + port
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "监听 "+addr+" 失败: "+err.Error())
		os.Exit(1)
	}
	go func() { _ = http.Serve(ln, mux) }()

	sdk.ServeService(func(req plugin.Request, host *sdk.Host) plugin.Response {
		if req.Op == "describe" {
			return plugin.Response{
				OK:           true,
				Name:         "模型引擎",
				Version:      version,
				Capabilities: []string{"model-runtime", "model-hub", usecontract.OpModelsPaths},
			}
		}
		// 模型/下载目录权威：use-hub 下载前经宿主 plugin.call 读取。
		if req.Op == usecontract.OpModelsPaths {
			raw, err := json.Marshal(srv.ModelPaths())
			if err != nil {
				return plugin.Response{OK: false, Error: "目录信息序列化失败: " + err.Error()}
			}
			return plugin.Response{OK: true, Data: raw}
		}
		return plugin.Response{OK: false, Error: "不支持的操作: " + req.Op}
	})

	mgr.Shutdown()
}

// serveIndex 按 ?view= 输出对应页面片段。片段原本由内核布局包裹并自带资源标签，
// 这里统一剥掉重复的 css/js 引用，套上插件自己的完整文档外壳，并在 engine.js 之前
// 注入反代前缀与 fetch 改写：浏览器里的绝对 /api、/engine 路径自动补 /plugin/use-engine。
func serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	view := r.URL.Query().Get("view")
	if _, ok := viewTitles[view]; !ok {
		view = "dash"
	}

	raw, err := pageFS.ReadFile("web/pages/" + view + ".html")
	if err != nil {
		http.Error(w, "页面缺失: "+view, http.StatusInternalServerError)
		return
	}
	body := string(raw)
	body = cssTagRe.ReplaceAllString(body, "")
	body = jsTagRe.ReplaceAllString(body, "")
	body = strings.ReplaceAll(body, `="/engine/assets/`, `="engine/assets/`)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, pageShell, viewTitles[view], view, body)
}

const pageShell = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<link rel="stylesheet" href="engine/assets/engine.css">
</head>
<body data-page="%s">
%s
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
