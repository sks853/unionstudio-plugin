package hubsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubcfg"
)

func TestContainerPageServed(t *testing.T) {
	svc, cfgDir := newContainerService(t)
	packDir := filepath.Join(cfgDir, "plugins", hubcfg.DefaultContainerID)
	if err := os.WriteFile(filepath.Join(packDir, hub.PageFile),
		[]byte("<div>hub page</div>"), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/hub/page", nil)
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID   string `json:"id"`
		Page string `json:"page"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != hubcfg.DefaultContainerID || !strings.Contains(got.Page, "hub page") {
		t.Fatalf("页面响应不对: %+v", got)
	}
}

func TestContainerPageMissing(t *testing.T) {
	// 没有任何容器条目。
	svc := newTestService(t)
	req := httptest.NewRequest(http.MethodGet, "/api/hub/page", nil)
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("无容器应 404, got %d", rec.Code)
	}

	// 有容器但没带 page.html，同样 404（前端据此走缺省布局）。
	svc2, _ := newContainerService(t)
	req = httptest.NewRequest(http.MethodGet, "/api/hub/page", nil)
	rec = httptest.NewRecorder()
	svc2.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺 page.html 应 404, got %d", rec.Code)
	}
}

func TestPluginViewServedAndWhitelisted(t *testing.T) {
	svc, cfgDir := newContainerService(t)
	viewDir := filepath.Join(cfgDir, "plugins", hubcfg.DefaultContainerID, hub.ViewDir)
	if err := os.MkdirAll(viewDir, 0o755); err != nil {
		t.Fatal(err)
	}
	js := "window.__hubView = 1;"
	if err := os.WriteFile(filepath.Join(viewDir, hub.ViewFile), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/hub/view/hub/view.js", nil)
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("view 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("Content-Type = %q, 期望 javascript", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, 期望 no-store", cc)
	}
	if rec.Body.String() != js {
		t.Fatalf("view 内容不对: %q", rec.Body.String())
	}

	// 非白名单文件名一律 404。
	req = httptest.NewRequest(http.MethodGet, "/api/hub/view/hub/evil.js", nil)
	rec = httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("非 view.js 应 404, got %d", rec.Code)
	}

	// 未知插件 id 404。
	req = httptest.NewRequest(http.MethodGet, "/api/hub/view/nope/view.js", nil)
	rec = httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知 id 应 404, got %d", rec.Code)
	}
}
