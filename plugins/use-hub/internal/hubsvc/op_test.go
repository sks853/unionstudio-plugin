package hubsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"unionstudio-plugin/plugins/internal/hub"
)

// baseSource 实现 hub.Source 的全部检索方法；op 测试不关心检索，统一零值。
type baseSource struct {
	id   string
	info hub.SourceInfo
}

func (b *baseSource) ID() string   { return b.id }
func (b *baseSource) Name() string { return b.id }
func (b *baseSource) Search(context.Context, string, int, int) ([]hub.Model, int64, error) {
	return nil, 0, nil
}
func (b *baseSource) Files(context.Context, string) ([]hub.File, error) { return nil, nil }
func (b *baseSource) Resolve(context.Context, string, string) (hub.Link, error) {
	return hub.Link{}, nil
}
func (b *baseSource) Offline() bool        { return false }
func (b *baseSource) OfflineMsg() string   { return "" }
func (b *baseSource) NoteNet(error)        {}
func (b *baseSource) NoteOK()              {}
func (b *baseSource) Info() hub.SourceInfo { return b.info }

type fakeOpSource struct {
	baseSource
	called  bool
	gotOp   string
	gotArgs map[string]any
	payload json.RawMessage
	callErr error
}

func (f *fakeOpSource) CallOp(_ context.Context, op string, args map[string]any) (hub.OpResult, error) {
	f.called = true
	f.gotOp = op
	f.gotArgs = args
	if f.callErr != nil {
		return hub.OpResult{}, f.callErr
	}
	return hub.OpResult{Data: f.payload}, nil
}

// plainSource 不实现 hub.OpCaller，用于 501 分支。
type plainSource struct{ baseSource }

func registerOpSource(svc *Service, loaded bool, caps []string, withCaller bool, callErr error) *fakeOpSource {
	info := hub.SourceInfo{ID: "fake", Loaded: loaded, Enabled: loaded, Capable: caps}
	if !loaded {
		info.Error = "启动失败"
	}
	op := &fakeOpSource{
		baseSource: baseSource{id: "fake", info: info},
		payload:    json.RawMessage(`{"done":true}`),
		callErr:    callErr,
	}
	if withCaller {
		svc.hubs.Replace([]hub.Source{op}, nil, "fake")
	} else {
		svc.hubs.Replace([]hub.Source{&plainSource{baseSource: op.baseSource}}, nil, "fake")
	}
	return op
}

func TestPluginOpSuccessForwardsArgsWithoutOp(t *testing.T) {
	svc, _ := newEmptyService(t)
	src := registerOpSource(svc, true, []string{"bulk"}, true, nil)

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk", "repo": "org/model", "n": 3})
	if rec.Code != http.StatusOK {
		t.Fatalf("状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	if !src.called || src.gotOp != "bulk" {
		t.Fatalf("CallOp 未按 bulk 调用: called=%v op=%q", src.called, src.gotOp)
	}
	if _, leaked := src.gotArgs["op"]; leaked {
		t.Fatal("op 字段应从转发参数中剥离")
	}
	if src.gotArgs["repo"] != "org/model" {
		t.Fatalf("业务参数未原样转发: %+v", src.gotArgs)
	}
	var resp struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || string(resp.Data) != `{"done":true}` {
		t.Fatalf("响应 data 不对: %s", rec.Body.String())
	}
}

func TestPluginOpNotDeclaredIs400AndNotCalled(t *testing.T) {
	svc, _ := newEmptyService(t)
	src := registerOpSource(svc, true, []string{"search"}, true, nil)

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未声明能力应 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if src.called {
		t.Fatal("未声明能力不应调用插件")
	}
}

func TestPluginOpUnknownPluginIs404(t *testing.T) {
	svc, _ := newEmptyService(t)
	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/missing/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知插件应 404, got %d", rec.Code)
	}
}

func TestPluginOpNotLoadedIs409(t *testing.T) {
	svc, _ := newEmptyService(t)
	src := registerOpSource(svc, false, []string{"bulk"}, true, nil)

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("未加载应 409, got %d: %s", rec.Code, rec.Body.String())
	}
	if src.called {
		t.Fatal("未加载插件不应被调用")
	}
}

func TestPluginOpWithoutCallerIs501(t *testing.T) {
	svc, _ := newEmptyService(t)
	registerOpSource(svc, true, []string{"bulk"}, false, nil)

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("非 OpCaller 应 501, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPluginOpUnsupportedIs400(t *testing.T) {
	svc, _ := newEmptyService(t)
	registerOpSource(svc, true, []string{"bulk"}, true,
		fmt.Errorf("%w: bulk", hub.ErrUnsupported))

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ErrUnsupported 应映射 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPluginOpDownstreamErrorIs502(t *testing.T) {
	svc, _ := newEmptyService(t)
	registerOpSource(svc, true, []string{"bulk"}, true, errors.New("子进程超时"))

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"op": "bulk"})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("下游错误应映射 502, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPluginOpMissingOpIs400(t *testing.T) {
	svc, _ := newEmptyService(t)
	registerOpSource(svc, true, []string{"bulk"}, true, nil)

	rec := serveJSON(t, svc.Handler(), http.MethodPost, "/api/hub/plugins/fake/op",
		map[string]any{"repo": "x"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 op 应 400, got %d", rec.Code)
	}
}
