package hubsvc

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"unionstudio-plugin/plugins/internal/hubcfg"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
)

func newEmptyService(t *testing.T) (*Service, string) {
	t.Helper()
	cfgDir := t.TempDir()
	svc, err := New(filepath.Join(cfgDir, "downloads"), cfgDir, &hubstore.Settings{})
	if err != nil {
		t.Fatalf("New() 失败: %v", err)
	}
	return svc, cfgDir
}

// makePluginZip 生成最小合法插件包。容器包不带 entry（InstallZip 允许）。
func makePluginZip(t *testing.T, id, name, version, kind string) []byte {
	t.Helper()
	manifest := map[string]any{
		"id": id, "name": name, "version": version, "kind": kind,
		"timeout_sec": 30,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(hubcfg.ManifestName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadInstall(t *testing.T, h http.Handler, filename string, payload []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/hub/plugins/install", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestInstallContainerZipRegistersAndExtracts(t *testing.T) {
	svc, cfgDir := newEmptyService(t)
	payload := makePluginZip(t, "acme-hub", "Acme 仓库", "1.0.0", hubcfg.KindContainer)

	rec := uploadInstall(t, svc.Handler(), "acme.zip", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("install 状态 = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Installed []map[string]string `json:"installed"`
		Failed    []map[string]string `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Installed) != 1 || resp.Installed[0]["id"] != "acme-hub" ||
		resp.Installed[0]["version"] != "1.0.0" {
		t.Fatalf("installed 响应不对: %s", rec.Body.String())
	}
	if resp.Failed == nil || len(resp.Failed) != 0 {
		t.Fatalf("failed 应是空数组: %s", rec.Body.String())
	}

	// 文件确实解包到 plugins/<id>。
	if _, err := os.Stat(filepath.Join(cfgDir, "plugins", "acme-hub", hubcfg.ManifestName)); err != nil {
		t.Fatalf("清单未解压: %v", err)
	}

	got, err := hubstore.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Plugins) != 1 {
		t.Fatalf("应登记 1 条: %+v", got.Plugins)
	}
	p := got.Plugins[0]
	if p.ID != "acme-hub" || p.Kind != hubcfg.KindContainer || p.Dir != "plugins/acme-hub" ||
		p.TimeoutSec != 30 || len(p.Config) != 0 {
		t.Fatalf("登记字段不对: %+v", p)
	}
	// 空列表安装后，默认来源按旧逻辑回退到首个条目（即便它是容器）。
	if got.Default != "acme-hub" {
		t.Fatalf("default = %q, want acme-hub", got.Default)
	}
}

func TestInstallUpgradePreservesConfigAndDisabled(t *testing.T) {
	svc, cfgDir := newEmptyService(t)

	first := makePluginZip(t, "acme-hub", "旧名", "1.0.0", hubcfg.KindContainer)
	if rec := uploadInstall(t, svc.Handler(), "a.zip", first); rec.Code != http.StatusOK {
		t.Fatalf("首次安装失败: %d %s", rec.Code, rec.Body.String())
	}

	// 用户配置令牌并停用。
	if rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/acme-hub/config",
		map[string]any{"config": map[string]string{"token": "keep-secret"}}); rec.Code != http.StatusOK {
		t.Fatalf("config 失败: %s", rec.Body.String())
	}
	if rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/plugins/acme-hub/toggle",
		map[string]bool{"disabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("toggle 失败: %s", rec.Body.String())
	}

	// 上传同 id 新版本。
	second := makePluginZip(t, "acme-hub", "新名", "2.0.0", hubcfg.KindContainer)
	if rec := uploadInstall(t, svc.Handler(), "a2.zip", second); rec.Code != http.StatusOK {
		t.Fatalf("升级安装失败: %d %s", rec.Code, rec.Body.String())
	}

	got, _ := hubstore.Load(cfgDir)
	if len(got.Plugins) != 1 {
		t.Fatalf("升级不应新增条目: %+v", got.Plugins)
	}
	p := got.Plugins[0]
	if p.Name != "新名" || p.Dir != "plugins/acme-hub" {
		t.Fatalf("包字段应更新: %+v", p)
	}
	if !p.Disabled || p.Config["token"] != "keep-secret" {
		t.Fatalf("停用态与令牌应保留: disabled=%v config=%+v", p.Disabled, p.Config)
	}

	// 磁盘清单确实换成 2.0.0。
	raw, err := os.ReadFile(filepath.Join(cfgDir, "plugins", "acme-hub", hubcfg.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["version"] != "2.0.0" {
		t.Fatalf("磁盘版本 = %v, want 2.0.0", m["version"])
	}
}

func TestInstallBadZipReportedAsFailure(t *testing.T) {
	svc, cfgDir := newEmptyService(t)
	rec := uploadInstall(t, svc.Handler(), "bad.zip", []byte("not a zip"))
	if rec.Code != http.StatusOK {
		t.Fatalf("单包失败应收集在 failed 而非整体非 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Installed []any `json:"installed"`
		Failed    []struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Installed) != 0 || len(resp.Failed) != 1 || resp.Failed[0].Name != "bad.zip" {
		t.Fatalf("应报告 1 个失败包: %s", rec.Body.String())
	}
	got, _ := hubstore.Load(cfgDir)
	if len(got.Plugins) != 0 {
		t.Fatalf("失败包不应登记: %+v", got.Plugins)
	}
}

func TestInstallWithoutFileIs400(t *testing.T) {
	svc, _ := newEmptyService(t)
	req := httptest.NewRequest(http.MethodPost, "/api/hub/plugins/install", bytes.NewReader(nil))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非 multipart 应 400, got %d", rec.Code)
	}
}
