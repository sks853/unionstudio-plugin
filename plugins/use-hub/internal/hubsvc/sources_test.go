package hubsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hub"
	"unionstudio-plugin/plugins/internal/hubcfg"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
)

// 容器只读清单、不起子进程，适合在单测里验证 sources 接口的装配与 JSON 形状。
func writeContainerPack(t *testing.T, cfgDir string) {
	t.Helper()
	dir := filepath.Join(cfgDir, "plugins", hubcfg.DefaultContainerID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"hub","name":"模型仓库","kind":"repo-container","ui":{"layout":"hub"}}`
	if err := os.WriteFile(filepath.Join(dir, hubcfg.ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSourcesEndpointWithContainer(t *testing.T) {
	cfgDir := t.TempDir()
	writeContainerPack(t, cfgDir)

	st := &hubstore.Settings{Plugins: []hubcfg.Plugin{{
		ID:   hubcfg.DefaultContainerID,
		Name: "模型仓库",
		Kind: hubcfg.KindContainer,
		Dir:  "plugins/" + hubcfg.DefaultContainerID,
	}}}
	svc, err := New(filepath.Join(cfgDir, "downloads"), cfgDir, st)
	if err != nil {
		t.Fatalf("New() 失败: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/hub/sources", nil)
	svc.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("sources 状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Containers []hub.ContainerInfo `json:"containers"`
		Sources    []hub.SourceInfo    `json:"sources"`
		Default    string              `json:"default"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("sources 响应不是预期 JSON: %v\n%s", err, rec.Body.String())
	}
	if len(got.Containers) != 1 {
		t.Fatalf("应返回 1 个容器，实际 %d: %s", len(got.Containers), rec.Body.String())
	}
	c := got.Containers[0]
	if c.ID != hubcfg.DefaultContainerID || !c.Loaded || c.Name != "模型仓库" {
		t.Fatalf("容器信息不对: %+v", c)
	}
	if len(got.Sources) != 0 {
		t.Fatalf("容器不应出现在来源列表: %+v", got.Sources)
	}
	if got.Default != "" {
		t.Fatalf("无来源时默认 id 应为空，实际 %q", got.Default)
	}
}

func TestSourcesRoutesWired(t *testing.T) {
	// 未装配来源时，只读路由也应存在并返回 200（空列表），而不是 404。
	svc := newTestService(t)
	for _, path := range []string{
		"/api/hub/sources",
		"/api/hub/search?q=x", // 缺来源时由注册表返回错误，但路由必须存在（非 404）
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		svc.Handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusNotFound {
			t.Fatalf("%s 路由未挂载", path)
		}
	}
}
