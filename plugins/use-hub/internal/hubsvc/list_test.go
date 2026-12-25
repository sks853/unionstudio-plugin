package hubsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hubapi"
)

func TestPluginsListMasksSecretsAndLoadsManifest(t *testing.T) {
	svc, cfgDir := newContainerService(t)

	// 先写入一个真实令牌，再读列表，验证回显脱敏。
	rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/hub/config",
		map[string]any{"config": map[string]string{"token": "sk-secret-9876", "endpoint": "https://x"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("写入配置失败: %d %s", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/hub/plugins", nil)
	rec = httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("列表状态 = %d body=%s", rec.Code, rec.Body.String())
	}

	var got struct {
		Plugins []hubapi.PluginView `json:"plugins"`
		Root    string              `json:"root"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("列表 JSON 非法: %v\n%s", err, rec.Body.String())
	}
	if len(got.Plugins) != 1 {
		t.Fatalf("应返回 1 个插件: %s", rec.Body.String())
	}
	p := got.Plugins[0]
	if p.ID != "hub" || p.Name != "模型仓库" || !p.Packaged || !p.Loaded {
		t.Fatalf("清单元信息/加载态不对: %+v", p)
	}
	if p.Config["token"] != "***9876" {
		t.Fatalf("令牌应脱敏回显, got %q", p.Config["token"])
	}
	if p.Config["endpoint"] != "https://x" {
		t.Fatalf("非密钥字段应明文回显: %+v", p.Config)
	}
	if want := filepath.Join(cfgDir, "plugins"); got.Root != want {
		t.Fatalf("root = %q, want %q", got.Root, want)
	}
}

func TestPluginsListEmpty(t *testing.T) {
	svc := newTestService(t)
	req := httptest.NewRequest(http.MethodGet, "/api/hub/plugins", nil)
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("空列表状态 = %d", rec.Code)
	}
	var got struct {
		Plugins []hubapi.PluginView `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Plugins == nil || len(got.Plugins) != 0 {
		t.Fatalf("空列表应序列化为 [], got %+v", got.Plugins)
	}
}
