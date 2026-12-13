// api 是插件自己的 HTTP 面：对外 /v1（OpenAI 兼容）、控制台用的 /api，
// 以及插件自带的页面。它不依赖内核的任何页面组件，单独部署也能用。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"unionstudio-plugin/plugins/router/internal/journal"
	"unionstudio-plugin/plugins/router/internal/router"
	"unionstudio-plugin/plugins/router/internal/store"
)

// maxBody 是单条请求的体积上限。
const maxBody = 128 << 20

type api struct {
	st      *store.Store
	rt      *router.Router
	jr      *journal.Journal
	version string
	addr    string
	client  *http.Client
	page    []byte
}

func newAPI(st *store.Store, rt *router.Router, jr *journal.Journal, version, addr string) *api {
	return &api{
		st: st, rt: rt, jr: jr, version: version, addr: addr,
		page: pageHTML,
		client: &http.Client{
			// 不设整体超时：流式响应可能持续数分钟，超时由上游与客户端控制。
			Transport: &http.Transport{
				MaxIdleConns:        64,
				MaxIdleConnsPerHost: 16,
				DisableCompression:  true,
				// 上游连上了却一直不回响应头时，别让请求永久占着并发。
				ResponseHeaderTimeout: 5 * time.Minute,
			},
		},
	}
}

func (a *api) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.servePage)
	mux.HandleFunc("GET /api/status", a.handleStatus)
	mux.HandleFunc("GET /api/upstreams", a.handleListUpstreams)
	mux.HandleFunc("POST /api/upstreams", a.handlePutUpstream)
	mux.HandleFunc("DELETE /api/upstreams/{id}", a.handleDeleteUpstream)
	mux.HandleFunc("POST /api/upstreams/{id}/probe", a.handleProbe)
	mux.HandleFunc("POST /api/probe-models", a.handleProbeModels)
	mux.HandleFunc("GET /v1/models", a.handleModels)
	mux.HandleFunc("GET /v1/models/{id}", a.handleModelDetail)
	mux.HandleFunc("GET /v1/{path...}", a.handleProxy)
	mux.HandleFunc("POST /v1/{path...}", a.handleProxy)
	return mux
}

func (a *api) servePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(a.page)
}

// ---------- 状态与管理 ----------

func (a *api) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := a.rt.Snapshot(a.version)
	msg, at := a.st.LastError()
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway":      st,
		"version":      a.version,
		"listen":       a.addr,
		"config_path":  a.st.Path(),
		"config_error": msg,
		"config_at":    at,
		"log":          a.jr.Stats(),
	})
}

func (a *api) handleListUpstreams(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"upstreams": a.st.Upstreams(),
		"path":      a.st.Path(),
	})
}

// handlePutUpstream 新建或修改一只上游：只覆盖请求里带了的字段，
// 少传 enabled 不该把实例停用，少传 model_concurrency 不该清空额度。
func (a *api) handlePutUpstream(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID               string          `json:"id"`
		Name             *string         `json:"name"`
		BaseURL          *string         `json:"base_url"`
		APIKey           *string         `json:"api_key"`
		ClearAPIKey      bool            `json:"clear_api_key"`
		Concurrency      *int            `json:"concurrency"`
		ModelConcurrency *map[string]int `json:"model_concurrency"`
		DisabledModels   *[]string       `json:"disabled_models"`
		TimeoutSec       *int            `json:"timeout_sec"`
		Enabled          *bool           `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		writeErr(w, http.StatusBadRequest, "bad_id", "id 不能为空")
		return
	}
	if in.Concurrency != nil && (*in.Concurrency < 0 || *in.Concurrency > 64) {
		writeErr(w, http.StatusBadRequest, "invalid_concurrency",
			fmt.Sprintf("并发数必须在 0..64 之间（0 表示不限），当前 %d", *in.Concurrency))
		return
	}

	u := store.Upstream{ID: id, Enabled: true}
	if old, ok := a.st.Get(id); ok {
		u = *old
		u.ID = id
	}
	if in.Name != nil {
		u.Name = *in.Name
	}
	if in.BaseURL != nil {
		u.BaseURL = *in.BaseURL
	}
	if in.ClearAPIKey {
		u.APIKey = ""
	} else if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		u.APIKey = *in.APIKey
	}
	if in.Concurrency != nil {
		u.Concurrency = *in.Concurrency
	}
	if in.ModelConcurrency != nil {
		u.ModelConcurrency = *in.ModelConcurrency
	}
	if in.DisabledModels != nil {
		u.DisabledModels = *in.DisabledModels
	}
	if in.TimeoutSec != nil {
		u.TimeoutSec = *in.TimeoutSec
	}
	if in.Enabled != nil {
		u.Enabled = *in.Enabled
	}

	if err := a.st.Put(&u); err != nil {
		writeErr(w, http.StatusBadRequest, "save_failed", err.Error())
		return
	}
	if saved, ok := a.st.Get(u.ID); ok {
		go a.rt.Probe(context.Background(), saved)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": u.ID})
}

func (a *api) handleDeleteUpstream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.st.Delete(id); err != nil {
		writeErr(w, http.StatusBadRequest, "delete_failed", err.Error())
		return
	}
	a.rt.DropUpstream(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (a *api) handleProbe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	u, ok := a.st.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found", "上游不存在: "+id)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	a.rt.Probe(ctx, u)
	for _, v := range a.rt.Snapshot(a.version).Upstreams {
		if v.ID == id {
			writeJSON(w, http.StatusOK, v)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *api) handleProbeModels(w http.ResponseWriter, r *http.Request) {
	var p struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		writeErr(w, http.StatusBadRequest, "bad_base_url", "base_url 不能为空")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	models, err := a.rt.FetchModels(ctx, base, strings.TrimSpace(p.APIKey))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "probe_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

// ---------- OpenAI 兼容面 ----------

type modelObj struct {
	ID               string   `json:"id"`
	Object           string   `json:"object"`
	Created          int64    `json:"created"`
	OwnedBy          string   `json:"owned_by"`
	UnionConcurrency int      `json:"x_union_concurrency"`
	UnionUpstreams   []string `json:"x_union_upstreams"`
	UnionInflight    int      `json:"x_union_inflight"`
}

func (a *api) handleModels(w http.ResponseWriter, r *http.Request) {
	mvs := a.rt.Models()
	now := time.Now().Unix()
	data := make([]modelObj, 0, len(mvs))
	for _, mv := range mvs {
		ids := make([]string, 0, len(mv.Routes))
		for _, rt := range mv.Routes {
			ids = append(ids, rt.UpstreamID)
		}
		data = append(data, modelObj{ID: mv.ID, Object: "model", Created: now,
			OwnedBy: "unionstudionode", UnionConcurrency: mv.Concurrency,
			UnionUpstreams: ids, UnionInflight: mv.Inflight})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (a *api) handleModelDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, mv := range a.rt.Models() {
		if mv.ID == id {
			ids := make([]string, 0, len(mv.Routes))
			for _, rt := range mv.Routes {
				ids = append(ids, rt.UpstreamID)
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"id": mv.ID, "object": "model", "owned_by": "unionstudionode",
				"x_union_concurrency": mv.Concurrency, "x_union_upstreams": ids,
				"x_union_inflight": mv.Inflight, "x_union": mv,
			})
			return
		}
	}
	writeErr(w, http.StatusNotFound, "model_not_found", "没有上游提供该模型: "+id)
}

// handleProxy 是数据面：按 model 选上游、排队、透传请求与响应。
func (a *api) handleProxy(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "body_read_failed", err.Error())
		return
	}
	if len(body) > maxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "body_too_large",
			fmt.Sprintf("请求体超过 %d MiB 上限", maxBody>>20))
		return
	}
	model := extractModel(body)
	if model == "" {
		writeErr(w, http.StatusBadRequest, "missing_model", "请求体缺少 model 字段")
		return
	}

	flight := a.rt.Begin(model, r.URL.Path)
	defer a.rt.End(flight)
	logReq, logReqCut := a.bodyForLog(body)

	cfg := a.st.Snapshot()
	queue := time.Duration(cfg.QueueTimeoutSec) * time.Second
	if queue <= 0 {
		queue = 30 * time.Second
	}
	qStart := time.Now()
	qctx, cancel := context.WithTimeout(r.Context(), queue)
	up, release, err := a.rt.Acquire(qctx, model)
	cancel()
	queueMS := time.Since(qStart).Milliseconds()
	if err != nil {
		code, kind, msg := http.StatusServiceUnavailable, "no_upstream", err.Error()
		if errors.Is(err, router.ErrBusy) {
			code, kind = http.StatusTooManyRequests, "concurrency_exhausted"
			msg = fmt.Sprintf("模型 %s 的所有并发在 %s 内未空出", model, queue)
		}
		a.record(start, router.Recent{At: start, Model: model, Path: r.URL.Path, Status: code,
			QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(), Error: msg},
			journal.Entry{At: start, Model: model, Method: r.Method, Path: r.URL.Path, Status: code,
				QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(), Client: r.RemoteAddr,
				Error: msg, ReqBody: logReq, ReqTruncated: logReqCut})
		writeErr(w, code, kind, msg)
		return
	}
	defer release()
	a.rt.SetUpstream(flight, up.ID)

	target := joinTarget(up.BaseURL, r.URL.Path)
	if target == "" {
		msg := "无法映射到上游路径: " + r.URL.Path
		a.record(start, router.Recent{At: start, Model: model, UpstreamID: up.ID, Path: r.URL.Path,
			Status: http.StatusBadRequest, QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(), Error: msg},
			journal.Entry{At: start, Model: model, Upstream: up.ID, Method: r.Method, Path: r.URL.Path,
				Status: http.StatusBadRequest, QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(),
				Client: r.RemoteAddr, Error: msg, ReqBody: logReq, ReqTruncated: logReqCut})
		writeErr(w, http.StatusBadRequest, "bad_path", msg)
		return
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	upCtx := r.Context()
	if up.TimeoutSec > 0 {
		var cancelTimeout context.CancelFunc
		upCtx, cancelTimeout = context.WithTimeout(upCtx, time.Duration(up.TimeoutSec)*time.Second)
		defer cancelTimeout()
	}
	req, err := http.NewRequestWithContext(upCtx, r.Method, target, bytes.NewReader(body))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "build_request_failed", err.Error())
		return
	}
	copyHeaders(req.Header, r.Header)
	req.Header.Del("Authorization")
	req.Header.Del("Host")
	if up.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+up.APIKey)
	}
	req.ContentLength = int64(len(body))

	resp, err := a.client.Do(req)
	if err != nil {
		a.record(start, router.Recent{At: start, Model: model, UpstreamID: up.ID, Path: r.URL.Path,
			Status: http.StatusBadGateway, QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(), Error: err.Error()},
			journal.Entry{At: start, Model: model, Upstream: up.ID, Method: r.Method, Path: r.URL.Path,
				Status: http.StatusBadGateway, QueueMS: queueMS, DurationMS: time.Since(start).Milliseconds(),
				Client: r.RemoteAddr, Error: err.Error(), ReqBody: logReq, ReqTruncated: logReqCut})
		writeErr(w, http.StatusBadGateway, "upstream_error", fmt.Sprintf("%s: %v", up.ID, err))
		return
	}
	defer resp.Body.Close()

	copyHeaders(w.Header(), resp.Header)
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	a.rt.SetStream(flight, strings.Contains(resp.Header.Get("Content-Type"), "event-stream"))

	logOn := a.jr.Enabled()
	cap := &tailCap{max: a.jr.MaxBody()}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	var written int64
	ttft := int64(-1)
	clientAbort := false
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				clientAbort = true
				break
			}
			if ttft < 0 {
				ttft = time.Since(start).Milliseconds()
			}
			written += int64(n)
			a.rt.AddBytes(flight, int64(n))
			if logOn {
				cap.Write(buf[:n])
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}

	isStream := strings.Contains(resp.Header.Get("Content-Type"), "event-stream")
	entry := journal.Entry{At: start, Model: model, Upstream: up.ID, Method: r.Method, Path: r.URL.Path,
		Status: resp.StatusCode, QueueMS: queueMS, TTFTms: ttft, DurationMS: time.Since(start).Milliseconds(),
		Bytes: written, Stream: isStream, Client: r.RemoteAddr, ReqBody: logReq, ReqTruncated: logReqCut,
		ClientAbort: clientAbort, RespTruncated: cap.dropped > 0}
	if logOn {
		entry.RespBody = string(cap.data)
	}
	a.rt.Record(router.Recent{At: start, Model: model, UpstreamID: up.ID, Path: r.URL.Path,
		Status: resp.StatusCode, QueueMS: queueMS, TTFTms: ttft, DurationMS: entry.DurationMS,
		Bytes: written, Stream: isStream})
	a.jr.Record(entry)
}

// record 同时写内存环形与日志文件。
func (a *api) record(start time.Time, rec router.Recent, entry journal.Entry) {
	a.rt.Record(rec)
	a.jr.Record(entry)
}

// bodyForLog 在日志关闭时不做任何拷贝。
func (a *api) bodyForLog(body []byte) (string, bool) {
	if !a.jr.Enabled() {
		return "", false
	}
	max := a.jr.MaxBody()
	if max > 0 && len(body) > max {
		return string(body[:max]), true
	}
	return string(body), false
}

// tailCap 只保留最后 max 字节：超时与断流的有效信息在响应尾部。
type tailCap struct {
	max     int
	data    []byte
	dropped int
}

func (t *tailCap) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	if t.max <= 0 {
		t.data = append(t.data, p...)
		return
	}
	if len(p) >= t.max {
		t.dropped += len(t.data) + len(p) - t.max
		t.data = append(t.data[:0], p[len(p)-t.max:]...)
		return
	}
	if over := len(t.data) + len(p) - t.max; over > 0 {
		t.dropped += over
		t.data = append(t.data[:0], t.data[over:]...)
	}
	t.data = append(t.data, p...)
}

// joinTarget 把对外路径拼到上游 base_url 上，剥掉重复的版本段。
func joinTarget(base, path string) string {
	base = strings.TrimRight(base, "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1") {
		if path == "/v1" || path == "/v1/" {
			return base
		}
		if strings.HasPrefix(path, "/v1/") {
			path = path[len("/v1"):]
		}
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

// extractModel 只取 model 字段，不做完整反序列化。
func extractModel(body []byte) string {
	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	return strings.TrimSpace(probe.Model)
}

// ---------- 工具 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, kind, msg string) {
	writeJSON(w, code, map[string]any{
		"error": map[string]string{"type": kind, "message": msg},
	})
}

var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

func copyHeaders(dst, src http.Header) {
	for k, vs := range src {
		if isHop(k) {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func isHop(k string) bool {
	for _, h := range hopHeaders {
		if strings.EqualFold(k, h) {
			return true
		}
	}
	return false
}