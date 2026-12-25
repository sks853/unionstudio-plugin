// Command use-hub 是 USE 模型仓库域的 USP 常驻插件：仓库容器、可插拔社区来源
// （modelscope 只是第一个 repo-source，后续社区按同一协议接入）、检索详情、
// 下载队列与仓库工作台页面。
//
// 平台注入 US_PORT_HTTP 与 US_DATA_DIR，插件自监听回环端口并由内核反代到
// /plugin/use-hub/，同时通过 stdio 帧响应宿主 plugin.call；模型/下载目录经
// plugin.call 向当前承载模型域的 use-engine 查询权威值。
package main

import (
	"embed"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"unionstudio/platform/plugin"
	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/webui"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
	"unionstudio-plugin/plugins/use-hub/internal/hubsvc"
)

//go:embed web/pages/*.html
var pageFS embed.FS

// version 由组装器/usbuild 按清单版本注入；脱离构建时保留可运行占位。
var version = "0.10.0-dev"

func main() {
	port := os.Getenv(plugin.PortEnv("http"))
	dataDir := os.Getenv(plugin.EnvDataDir)
	if port == "" || dataDir == "" {
		fmt.Fprintln(os.Stderr, "未注入端口 "+plugin.PortEnv("http")+
			" 或数据目录 "+plugin.EnvDataDir+"：插件只能由平台启动")
		os.Exit(1)
	}

	// 仓库配置独立存放在数据目录 hub.json；首启登记默认容器/来源（只种一次）。
	settings, err := hubstore.Load(dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取 hub.json 失败: "+err.Error())
		os.Exit(1)
	}
	// 先把随包的 hub 容器/来源文件释放到数据目录，再做一次性种子登记：
	// 否则首次 Seed 看不到 plugin.json，来源会退化成裸命令、容器也不会登记。
	if exePath, err := os.Executable(); err == nil {
		hub.CopyMissingTree(
			filepath.Join(filepath.Dir(exePath), "seed", "plugins"),
			filepath.Join(dataDir, "plugins"))
	}

	if settings.Seed(dataDir, hubstore.DefaultSourceExe) {
		if err := settings.Save(dataDir); err != nil {
			fmt.Fprintln(os.Stderr, "写入 hub.json 失败: "+err.Error())
			os.Exit(1)
		}
	}

	svc, err := hubsvc.New(filepath.Join(dataDir, "downloads"), dataDir, settings)
	if err != nil {
		fmt.Fprintln(os.Stderr, "初始化仓库服务失败: "+err.Error())
		os.Exit(1)
	}

	addr := "127.0.0.1:" + port
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "监听 "+addr+" 失败: "+err.Error())
		os.Exit(1)
	}
	root := http.NewServeMux()
	// 业务 API 与健康检查仍由 hubsvc 自己的 mux 提供；按前缀挂载并保留原始路径。
	root.Handle("/api/", svc.Handler())
	root.Handle("/health", svc.Handler())
	root.Handle("GET /engine/assets/",
		http.StripPrefix("/engine/assets/", http.FileServerFS(webui.Assets())))
	root.HandleFunc("GET /", serveHubPage)
	go func() { _ = http.Serve(ln, root) }()

	sdk.ServeService(func(req plugin.Request, host *sdk.Host) plugin.Response {
		// 首帧即宿主通道；绑定后下载等 HTTP 请求才能经 plugin.call 取模型目录。
		svc.BindHost(host)
		if req.Op == "describe" {
			return svc.Describe(version)
		}
		return svc.HandleOp(req)
	})
}

// serveHubPage 输出仓库工作台外壳。use-hub 只有 hub 一屏，未知 view 也统一回落到它，
// 使内核 /plugin/use-hub/?view=hub 与不带参数直访都能打开。
func serveHubPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	raw, err := pageFS.ReadFile("web/pages/hub.html")
	if err != nil {
		http.Error(w, "页面缺失: hub", http.StatusInternalServerError)
		return
	}
	webui.Render(w, "模型仓库", "hub", webui.PrepareFragment(string(raw)))
}
