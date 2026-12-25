package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/engine"
)

// ---------- OpenAI 兼容入口 ----------
//
// 这里解决的是「服务」和「模型」被绑死的问题：早先只有加载了模型才有一个
// llama-server 端口，换模型就换端口，客户端配置跟着改。现在 /v1/* 由 USE
// 自己接住——它和面板同一个监听地址，进程活着服务就在，跟有没有加载模型无关。
//
// 注意：这里只做路由，不做按请求自动加载。哪个模型、什么时候加载、占多少显存，
// 都由人显式决定（界面点加载，或 POST /api/instances）；请求点名一个没加载的
// 模型就回 404，不会在背后替用户拉进程。
//
// 所以对外永远只有一个地址：http://<listen>/v1。

var errNoModelLoaded = errors.New("还没有加载任何模型；先手动加载一个，再发请求")

// errModelNotLoaded 表示请求点名的模型没加载。回 404，让调用方去加载，而不是替它加载。
var errModelNotLoaded = errors.New("模型还没有加载")

// gatewayClient 负责把 /v1 请求转给模型进程。
//
// 整体不设超时——生成可能跑几分钟，该等多久是调用方的事。但必须给两种
// "明明坏了却一直挂着"的情况兜底：连不上（DialContext 2s）、连上了却不回
// 响应头（ResponseHeaderTimeout）。没有这两条，客户端一旦不设超时，
// 模型进程卡死会把这条请求永远挂在这里。
var gatewayClient = &http.Client{
	Transport: &http.Transport{
		// 目标是 127.0.0.1，任何系统代理设置都不该参与；显式置空最稳。
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		// 一个模型实例一个 host:port，池子给足，别让高频请求反复三次握手。
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     120 * time.Second,
		// llama-server 不做压缩，关掉省得两边多协商一层。
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: 10 * time.Minute,
		ExpectContinueTimeout: time.Second,
	},
}

// hopHeaders 是逐跳头，不该跨过一次代理转发：其中 Connection/Transfer-Encoding
// 交给 Go 的 transport 自己决定，原样透传会把请求写成畸形报文。
var hopHeaders = map[string]bool{
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"host":                true,
	"content-length":      true,
}

func (s *Server) handleV1Models(w http.ResponseWriter, r *http.Request) {
	_, entries, err := s.scanModels()
	if err != nil {
		writeV1Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	loaded := s.loadedMap()
	data := make([]map[string]any, 0, len(entries))
	// 同名不同文件只吐一条：OpenAI 客户端拿 id 当唯一键，吐两条同名条目
	// 会让它随机挑一个，挑中的可能不是它以为的那份。
	seenID := map[string]bool{}
	for _, e := range entries {
		if e.Err != "" {
			continue
		}
		id := engine.ModelIDForPath(e.Path)
		if id == "" {
			continue
		}
		if seenID[id] {
			continue
		}
		seenID[id] = true
		st := firstNonZero(e, loaded)
		// 同一个文件可能加载了多份实例。id 仍按模型名给（客户端拿它当唯一键），
		// 具体有几份、分别跑在哪个运行时上，放到 instances 里；
		// 要让请求打到指定的那一份，把 model 填成实例 ID 即可。
		insts := s.instancesOf(append([]string{e.Path}, e.Paths...)...)
		brief := make([]map[string]any, 0, len(insts))
		for _, it := range insts {
			if it.State != engine.StateReady && it.State != engine.StateStarting {
				continue
			}
			brief = append(brief, map[string]any{
				"id":      it.ID,
				"state":   it.State,
				"runtime": it.RuntimeBackend,
				"version": it.RuntimeVersion,
				"port":    it.Port,
			})
		}
		data = append(data, map[string]any{
			"id":       id,
			"object":   "model",
			"owned_by": "unionstudio-engine",
			"created":  e.ModTime,
			// loaded 只在真正能接收请求时为 true：正在加载（starting）的模型
			// 请求会被回 404，这里就不能说它可用，否则客户端看不出区别。
			"loaded":    st == engine.StateReady,
			"state":     st,
			"context":   e.Ctx,
			"instances": brief,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// handleV1Model 是 GET /v1/models/{id}。OpenAI 客户端在真正发请求前常来问一句
// "这个模型在不在"，少了这条它们会直接判定服务不可用。
// id 既可以是模型名，也可以是实例 ID（多份实例时用来点名其中一份）。
func (s *Server) handleV1Model(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, entries, err := s.scanModels()
	if err != nil {
		writeV1Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	loaded := s.loadedMap()
	for _, e := range entries {
		if e.Err != "" {
			continue
		}
		name := engine.ModelIDForPath(e.Path)
		if name != id {
			continue
		}
		st := firstNonZero(e, loaded)
		insts := s.instancesOf(append([]string{e.Path}, e.Paths...)...)
		brief := make([]map[string]any, 0, len(insts))
		for _, it := range insts {
			if it.State != engine.StateReady && it.State != engine.StateStarting {
				continue
			}
			brief = append(brief, map[string]any{
				"id":      it.ID,
				"state":   it.State,
				"runtime": it.RuntimeBackend,
				"version": it.RuntimeVersion,
				"port":    it.Port,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        name,
			"object":    "model",
			"owned_by":  "unionstudio-engine",
			"created":   e.ModTime,
			"loaded":    st == engine.StateReady,
			"state":     st,
			"context":   e.Ctx,
			"instances": brief,
		})
		return
	}
	// 模型名没中，再按实例 ID 找一次：实例 ID 是"模型名#序号"，
	// 客户端直接用它点名某一份实例时这里要能答上来。
	for _, inst := range s.mgr.Snapshot() {
		if !strings.EqualFold(inst.ID, id) {
			continue
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":         inst.ID,
			"object":     "model",
			"owned_by":   "unionstudio-engine",
			"loaded":     inst.State == engine.StateReady,
			"state":      inst.State,
			"context":    inst.Context,
			"model_name": inst.ModelName,
			"runtime":    inst.RuntimeBackend,
			"version":    inst.RuntimeVersion,
			"port":       inst.Port,
		})
		return
	}
	writeV1Err(w, http.StatusNotFound, "没有这个模型: "+id)
}

// handleV1Health 给探活工具用（llama.cpp 系工具链默认打 /health）。
// 它只说明"这个入口活着"，不代表某个模型已经加载。
func (s *Server) handleV1Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// handleV1Proxy 把 /v1/chat/completions、/v1/completions、/v1/embeddings
// 转到对应模型的 llama-server。流式响应边读边 flush，不攒完再发。
func (s *Server) handleV1Proxy(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		writeV1Err(w, http.StatusBadRequest, "读取请求体失败: "+err.Error())
		return
	}
	var probe struct {
		Model string `json:"model"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &probe)
	}
	inst, err := s.ensureInstance(r, probe.Model)
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, errNoModelLoaded) {
			code = http.StatusBadRequest
		}
		writeV1Err(w, code, err.Error())
		return
	}

	// 记在途请求：卸载逻辑靠它判断"这个实例上还有没有活着的请求"。
	// 端口从 BeginRequest 拿，不用户上面的快照：中间可能已经被卸载重建。
	// 按实例 ID 记账：同名多份时按模型名会落到"最近就绪"的那份，不一定是这一份。
	port, done, ok := s.mgr.BeginRequest(inst.ID)
	if !ok {
		writeV1Err(w, http.StatusServiceUnavailable, fmt.Sprintf("%s 正在停止或已卸载，稍后重试", inst.ID))
		return
	}
	defer done()

	u := "http://127.0.0.1:" + strconv.Itoa(port) + r.URL.Path
	req, err := http.NewRequestWithContext(r.Context(), r.Method, u, bytes.NewReader(raw))
	if err != nil {
		writeV1Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	for k, vs := range r.Header {
		// Host / Content-Length 交给 transport 自己算，转发过去反而会出错；
		// 逐跳头（Connection、Transfer-Encoding 等）也不能带过去。
		if hopHeaders[strings.ToLower(k)] {
			continue
		}
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := gatewayClient.Do(req)
	if err != nil {
		writeV1Err(w, http.StatusBadGateway, "转发到模型进程失败: "+err.Error())
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		// 长度由 USE 自己写（这里是边读边 flush，长度未知），逐跳头也不该回给客户端。
		if hopHeaders[strings.ToLower(k)] {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("X-Use-Model", inst.ModelName)
	w.Header().Set("X-Use-Instance", inst.ID)
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if rerr != nil {
			return
		}
	}
}

// ensureInstance 只做路由：请求点名的模型必须已经是加载好的实例。
//
// USE 不做"按请求自动加载"——加载是显式动作（界面点加载，或 POST /api/instances），
// 什么时候占显存由人决定。一个请求不该在背后悄悄拉起进程、甚至挤掉别人。
func (s *Server) ensureInstance(r *http.Request, model string) (engine.Instance, error) {
	want := strings.ToLower(strings.TrimSpace(model))
	ready := make([]engine.Instance, 0, 4)
	for _, inst := range s.mgr.Snapshot() {
		if inst.State == engine.StateReady {
			ready = append(ready, inst)
		}
	}
	if want == "" {
		if len(ready) == 0 {
			return engine.Instance{}, errNoModelLoaded
		}
		// 没点名就用最近就绪的那个，行为和「手头只有一个模型」的直觉一致。
		best := ready[0]
		for _, inst := range ready[1:] {
			if inst.ReadyAt > best.ReadyAt {
				best = inst
			}
		}
		return best, nil
	}
	for _, inst := range ready {
		// 实例 ID 精确匹配排在最前：同一个模型可以同时加载几份，
		// 只有实例 ID 能无歧义地点到其中一份。
		if strings.EqualFold(inst.ID, want) {
			return inst, nil
		}
	}
	best := engine.Instance{}
	for _, inst := range ready {
		if !matchModel(inst, want) {
			continue
		}
		// 同名多份时取最近就绪的一份，行为和"手头就一份"时一致。
		if best.ID == "" || inst.ReadyAt > best.ReadyAt {
			best = inst
		}
	}
	if best.ID != "" {
		return best, nil
	}
	return engine.Instance{}, fmt.Errorf("%w：%q（要么没加载，要么还在启动中；GET /v1/models 里 loaded=true 的才可以立刻用）", errModelNotLoaded, model)
}

// matchModel 只认模型自己的名字，另外容错接受完整路径或带扩展名的文件名，
// 免得客户端把路径原样塞进 model 字段。
func matchModel(inst engine.Instance, want string) bool {
	if strings.EqualFold(inst.ModelName, want) {
		return true
	}
	if strings.EqualFold(inst.ModelPath, want) {
		return true
	}
	base := inst.ModelPath
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".gguf")
	return strings.EqualFold(base, want)
}

// freeSlot 与 makeRoomFor 已移除：那两段的前提是"请求可以自动拉起模型"。
// 现在加载必须由人显式触发，槽位满了就由 Manager.Load 直接报错，
// 卸哪个、什么时候卸由用户决定，USE 不再替调用方腾位置。

// writeV1Err 按 OpenAI 的形状回错误：{"error":{"message":...,"type":...}}，
// 这样现成的客户端能直接把 message 显示出来。
func writeV1Err(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{
		"error": map[string]any{"message": msg, "type": "invalid_request_error", "code": code},
	})
}
