package hubsvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"unionstudio-plugin/plugins/internal/hub"
)

// pluginOpTimeout 是单个自定义动作的宿主侧上限。插件清单自身的 timeout_sec
// 是子进程单次调用超时；批量动作（如 bulk）要走多次宿主调用，这里多给余量，
// 与单体 use-engine 的 120s 保持一致。
const pluginOpTimeout = 120 * time.Second

// handlePluginOp 把一次自定义动作转给路径指定的来源插件。
//
// 平台只做：认出插件、确认已加载、确认它接受动作调用、确认它声明过该能力，
// 然后把除 op 外的参数原样转发。动作语义与成败判定归插件。调用目标只能是
// 路径里的插件；「当前来源」由 hub 运行时按来源实例绑定，参数无法改派。
func (s *Service) handlePluginOp(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "请指定插件")
		return
	}
	var body map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	op, _ := body["op"].(string)
	op = strings.TrimSpace(op)
	if op == "" {
		writeErr(w, http.StatusBadRequest, "请指定 op")
		return
	}
	// 除 op 之外的字段原样交给插件，平台不解释。
	delete(body, "op")

	src, err := s.hubs.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	info, ok := s.sourceInfo(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个插件："+id)
		return
	}
	if !info.Loaded {
		reason := info.Error
		if reason == "" {
			reason = "插件没有加载"
		}
		writeErr(w, http.StatusConflict, reason)
		return
	}
	caller, ok := src.(hub.OpCaller)
	if !ok {
		writeErr(w, http.StatusNotImplemented, "插件 "+id+" 不接受自定义动作")
		return
	}
	if !hub.HasCapability(info.Capable, op) {
		writeErr(w, http.StatusBadRequest, "插件 "+id+" 没有声明 "+op+" 能力")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), pluginOpTimeout)
	defer cancel()
	res, err := caller.CallOp(ctx, op, body)
	if err != nil {
		if errors.Is(err, hub.ErrUnsupported) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": res.Payload()})
}

// sourceInfo 按 id 取来源描述（加载态、能力清单），与列表接口读同一份注册表。
func (s *Service) sourceInfo(id string) (hub.SourceInfo, bool) {
	for _, it := range s.hubs.List() {
		if it.ID == id {
			return it, true
		}
	}
	return hub.SourceInfo{}, false
}
