package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
	"unionstudio-plugin/plugins/use-hub/internal/hubsvc"
)

// TestRootHandlerRoutes 真正构建一次顶层 mux：Go ServeMux 的 pattern 冲突只在
// 注册时 panic（曾因混用「GET /」与无方法 /api/ 导致插件启动即握手失败），
// 这里把各条路由的优先级与页面外壳一并固定。
func TestRootHandlerRoutes(t *testing.T) {
	dir := t.TempDir()
	settings, err := hubstore.Load(dir)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	svc, err := hubsvc.New(filepath.Join(dir, "downloads"), dir, settings)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	h := newRootHandler(svc)

	cases := []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/health", http.StatusOK},
		{http.MethodGet, "/api/hub/sources", http.StatusOK},
		{http.MethodGet, "/api/hub/downloads", http.StatusOK},
		{http.MethodGet, "/", http.StatusOK},
		{http.MethodGet, "/engine/assets/engine.js", http.StatusOK},
		{http.MethodGet, "/does-not-exist", http.StatusNotFound},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s => %d, 期望 %d; body=%s",
				c.method, c.path, rec.Code, c.want, truncate(rec.Body.String(), 200))
		}
	}

	// 根页面必须是 hub 工作台外壳，并注入反代前缀脚本与共享脚本引用。
	req := httptest.NewRequest(http.MethodGet, "/?view=hub", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{`data-page="hub"`, "__USE_BASE__", "engine/assets/engine.js", "hubMount"} {
		if !strings.Contains(body, want) {
			t.Errorf("hub 页面缺少 %q", want)
		}
	}
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
