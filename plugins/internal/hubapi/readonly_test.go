package hubapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"unionstudio-plugin/plugins/internal/hub"
)

func newHandlers() *Handlers {
	return New(hub.NewRegistry())
}

func testMux(h *Handlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/hub/sources", h.Sources)
	mux.HandleFunc("GET /api/hub/search", h.Search)
	mux.HandleFunc("GET /api/hub/detail", h.Detail)
	mux.HandleFunc("GET /api/hub/siblings", h.Siblings)
	mux.HandleFunc("GET /api/hub/files", h.Files)
	mux.HandleFunc("GET /api/hub/logo", h.Logo)
	return mux
}

func serve(h *Handlers, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	testMux(h).ServeHTTP(rec, req)
	return rec
}

func TestValidationErrors(t *testing.T) {
	h := newHandlers()
	cases := map[string]string{
		"/api/hub/search":   "请输入检索关键词",
		"/api/hub/detail":   "请指定仓库名，例如 Qwen/Qwen2.5-0.5B-Instruct-GGUF",
		"/api/hub/siblings": "请指定仓库名",
		"/api/hub/files":    "请指定仓库名",
		"/api/hub/logo":     "请指定发布方",
	}
	for path, want := range cases {
		rec := serve(h, path)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 状态码 = %d, want 400", path, rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 响应非 JSON: %v", path, err)
		}
		if body["error"] != want {
			t.Fatalf("%s 错误信息 = %q, want %q", path, body["error"], want)
		}
	}
}

func TestSearchWithoutSourceMapsCode(t *testing.T) {
	h := newHandlers()
	rec := serve(h, "/api/hub/search?q=gguf")
	// 空注册表：默认来源不存在，应映射为 400/source_not_found，而不是 502 崩溃。
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "source_not_found" || body.Error == "" {
		t.Fatalf("错误码/信息不对: %+v", body)
	}
}

func TestSourcesEmptyOK(t *testing.T) {
	h := newHandlers()
	rec := serve(h, "/api/hub/sources")
	if rec.Code != http.StatusOK {
		t.Fatalf("sources 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got SourcesView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Default != "" {
		t.Fatalf("空注册表默认 id 应为空: %q", got.Default)
	}
}
