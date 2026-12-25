package hubsvc

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hubcfg"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
)

// newContainerService 在临时配置目录释放一个合法容器包并完成首次装配。
func newContainerService(t *testing.T) (*Service, string) {
	t.Helper()
	cfgDir := t.TempDir()
	writeContainerPack(t, cfgDir)
	st := &hubstore.Settings{Plugins: []hubcfg.Plugin{{
		ID:         hubcfg.DefaultContainerID,
		Name:       "模型仓库",
		Kind:       hubcfg.KindContainer,
		Dir:        "plugins/" + hubcfg.DefaultContainerID,
		TimeoutSec: hubcfg.DefaultPluginTimeout,
	}}}
	svc, err := New(filepath.Join(cfgDir, "downloads"), cfgDir, st)
	if err != nil {
		t.Fatalf("New() 失败: %v", err)
	}
	return svc, cfgDir
}

func serveJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPluginConfigMergeAndPersist(t *testing.T) {
	svc, cfgDir := newContainerService(t)

	rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/hub/config",
		map[string]any{"config": map[string]string{"Token": "secret123", "endpoint": "https://x"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("config 状态 = %d body=%s", rec.Code, rec.Body.String())
	}

	got, err := hubstore.Load(cfgDir)
	if err != nil {
		t.Fatalf("hub.json 应已落盘: %v", err)
	}
	if len(got.Plugins) != 1 {
		t.Fatalf("插件数 = %d", len(got.Plugins))
	}
	cfg := got.Plugins[0].Config
	if cfg["token"] != "secret123" || cfg["endpoint"] != "https://x" {
		t.Fatalf("键应小写化并落盘: %+v", cfg)
	}

	// 打码回传与空值不得覆盖真实令牌。
	rec = serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/hub/config",
		map[string]any{"config": map[string]string{"token": "***123", "endpoint": ""}})
	if rec.Code != http.StatusOK {
		t.Fatalf("二次 config 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	got, _ = hubstore.Load(cfgDir)
	if got.Plugins[0].Config["token"] != "secret123" {
		t.Fatalf("打码值不应覆盖令牌: %+v", got.Plugins[0].Config)
	}
	if got.Plugins[0].Config["endpoint"] != "https://x" {
		t.Fatalf("空值不应清空已有项: %+v", got.Plugins[0].Config)
	}
}

func TestPluginTogglePersistsAndHotReplaces(t *testing.T) {
	svc, cfgDir := newContainerService(t)

	rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/hub/toggle", map[string]bool{"disabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	got, _ := hubstore.Load(cfgDir)
	if !got.Plugins[0].Disabled {
		t.Fatalf("停用状态应落盘: %+v", got.Plugins[0])
	}

	// 热替换后 sources 路由仍正常（注册表已用新列表重建）。
	req := httptest.NewRequest(http.MethodGet, "/api/hub/sources", nil)
	rec = httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle 后 sources 状态 = %d body=%s", rec.Code, rec.Body.String())
	}

	// 重新启用。
	rec = serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/hub/toggle", map[string]bool{"disabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable 状态 = %d", rec.Code)
	}
	got, _ = hubstore.Load(cfgDir)
	if got.Plugins[0].Disabled {
		t.Fatal("应能重新启用")
	}
}

func TestPluginRemoveDeletesPackDir(t *testing.T) {
	svc, cfgDir := newContainerService(t)
	packDir := filepath.Join(cfgDir, "plugins", hubcfg.DefaultContainerID)
	if _, err := os.Stat(filepath.Join(packDir, hubcfg.ManifestName)); err != nil {
		t.Fatalf("前置：包文件应存在: %v", err)
	}

	rec := serveJSON(t, svc.Handler(), http.MethodDelete, "/api/hub/plugins/hub", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK     bool   `json:"ok"`
		Notice string `json:"notice"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("remove 响应不对: %s", rec.Body.String())
	}

	got, _ := hubstore.Load(cfgDir)
	if len(got.Plugins) != 0 {
		t.Fatalf("登记应删除: %+v", got.Plugins)
	}
	if _, err := os.Stat(packDir); !os.IsNotExist(err) {
		t.Fatalf("沙箱内包目录应被删除, stat err=%v", err)
	}
}

func TestPluginWriteErrors(t *testing.T) {
	svc, _ := newContainerService(t)

	// 未知 id 三个写接口均 404。
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/hub/plugins/nope/config", map[string]any{"config": map[string]string{}}},
		{http.MethodPost, "/api/hub/plugins/nope/toggle", map[string]bool{"disabled": true}},
		{http.MethodDelete, "/api/hub/plugins/nope", nil},
	} {
		rec := serveJSON(t, svc.Handler(), tc.method, tc.path, tc.body)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s 状态 = %d, want 404, body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 非法 JSON 为 400。
	req := httptest.NewRequest(http.MethodPost, "/api/hub/plugins/hub/toggle", bytes.NewReader([]byte("{bad")))
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 状态 = %d, want 400", rec.Code)
	}
}
