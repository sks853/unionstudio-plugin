// use-engine 是 UnionStudio Engine 的 USP 常驻插件：把原 USE 0.9.5 的引擎接口与
// 四页界面挂到 US 内核的插件反代之后。平台注入 US_PORT_HTTP 与 US_DATA_DIR，
// 插件自己监听回环端口、自己出页面与 /api，内核负责生命周期、鉴权与 /plugin/use-engine/ 反代。
//
// 第一版按业务域拆分前先以单进程承载运行时/模型接口（internal 仍按 config/engine/hub/model/server
// 分层）；页面按内核菜单 ?view=<dash|runtime|models> 输出对应片段。模型仓库页已迁至 use-hub。
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"unionstudio/platform/plugin"
	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/internal/webui"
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

var viewTitles = map[string]string{
	"dash":    "全局面板",
	"runtime": "运行时",
	"models":  "本地模型",
}

func main() {
	port := os.Getenv(plugin.PortEnv("http"))
	dataDir := os.Getenv(plugin.EnvDataDir)
	if port == "" || dataDir == "" {
		fmt.Fprintln(os.Stderr, "未注入端口 "+plugin.PortEnv("http")+" 或数据目录 "+plugin.EnvDataDir+"：插件只能由平台启动")
		os.Exit(1)
	}

	cfgPath := filepath.Join(dataDir, "engine.json")
	cfgExisted := true
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		cfgExisted = false
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取引擎配置失败: "+err.Error())
		os.Exit(1)
	}

	// 全新数据目录落盘默认 engine.json。仓库容器与社区来源（modelscope 等）的
	// 释放、登记与下载队列已归 use-hub 插件，本进程不再播种 hub 插件。
	if !cfgExisted {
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

	mux.Handle("GET /engine/assets/",
		http.StripPrefix("/engine/assets/", http.FileServerFS(webui.Assets())))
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
				Capabilities: []string{"model-runtime", "model-hub", usecontract.OpModelsPaths, usecontract.OpModelsRescan},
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
		// 下载完成后的增量扫描通知：受理即返回，实际扫描在 Server 内异步进行。
		if req.Op == usecontract.OpModelsRescan {
			var rq usecontract.RescanRequest
			if len(req.Args) > 0 {
				if err := json.Unmarshal(req.Args, &rq); err != nil {
					return plugin.Response{OK: false, Error: "models.rescan 参数不是合法 JSON: " + err.Error()}
				}
			}
			raw, err := json.Marshal(srv.RequestRescan(rq))
			if err != nil {
				return plugin.Response{OK: false, Error: "扫描结果序列化失败: " + err.Error()}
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
	body := webui.PrepareFragment(string(raw))
	webui.Render(w, viewTitles[view], view, body)
}
