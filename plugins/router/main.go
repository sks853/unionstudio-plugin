// router 是 UnionStudioNode 的产品插件：OpenAI 兼容的多上游聚合网关。
//
// 它按平台插件协议常驻：平台注入 US_PORT_DATA 与 US_DATA_DIR，插件自己
// Listen 对外端口、自己转发、自己出页面；内核只负责生命周期、反向代理
// /plugin/router/ 与心跳看护。控制台壳子、设置页、日志与插件池全部由内核提供，
// 这个进程里没有第二份壳子。
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"unionstudio/platform/plugin"
	"unionstudio/platform/plugin/sdk"

	"unionstudio-plugin/plugins/router/internal/journal"
	"unionstudio-plugin/plugins/router/internal/router"
	"unionstudio-plugin/plugins/router/internal/store"
)

// version 由构建时注入（-ldflags -X main.version=...），源码里保持可运行占位。
var version = "dev"

func main() {
	port := os.Getenv(plugin.PortEnv("data"))
	if port == "" {
		fmt.Fprintln(os.Stderr, "未注入端口 "+plugin.PortEnv("data")+"：插件只能由平台启动")
		os.Exit(1)
	}
	dataDir := os.Getenv(plugin.EnvDataDir)
	if dataDir == "" {
		fmt.Fprintln(os.Stderr, "未注入数据目录 "+plugin.EnvDataDir+"：插件只能由平台启动")
		os.Exit(1)
	}

	st, err := store.Load(filepath.Join(dataDir, "router.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取上游配置失败: "+err.Error())
		os.Exit(1)
	}
	cfg := st.Snapshot()
	jr, err := journal.Open(filepath.Join(dataDir, "logs"), cfg.Log.MaxBody(), cfg.Log.KeepDays, cfg.Log.Enabled)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开请求日志失败: "+err.Error())
		os.Exit(1)
	}
	defer jr.Close()

	rt := router.New(st)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.Start(ctx)

	addr := "0.0.0.0:" + port
	srv := &http.Server{
		Handler:           newAPI(st, rt, jr, version, addr).routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "监听失败: "+err.Error())
		os.Exit(1)
	}
	go func() { _ = srv.Serve(ln) }()

	sdk.ServeService(func(req plugin.Request, host *sdk.Host) plugin.Response {
		switch req.Op {
		case "describe":
			return plugin.Response{OK: true, Name: "UnionStudioNode 路由", Version: version,
				Capabilities: []string{"gateway", "openai"}}
		}
		return plugin.Response{OK: false, Error: "不支持的操作: " + req.Op}
	})
}