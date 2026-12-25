package hubsvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"unionstudio-plugin/pkg/usecontract"
)

type stubPaths struct {
	p   usecontract.Paths
	err error
}

func (f stubPaths) ModelsPaths(context.Context) (usecontract.Paths, error) {
	return f.p, f.err
}

func decodeDownloadTarget(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, rec.Body.String())
	}
	return got
}

func TestDownloadTargetConfiguredModelDir(t *testing.T) {
	svc, _ := newEmptyService(t)
	models := filepath.Join(t.TempDir(), "models")
	svc.SetPathsProvider(stubPaths{p: usecontract.Paths{ModelDirs: []string{models}}})

	rec := serveJSON(t, svc.Handler(), http.MethodGet, "/api/hub/download-target", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	got := decodeDownloadTarget(t, rec)
	if got["configured"] != true || got["sandbox"] != false || got["reachable"] != true {
		t.Fatalf("已配置模型目录应 configured/reachable=true、sandbox=false: %v", got)
	}
	dir, _ := got["dir"].(string)
	if !samePath(dir, models) {
		t.Fatalf("dir=%q, 期望模型目录 %q", dir, models)
	}
}

func TestDownloadTargetDownloadDirPriority(t *testing.T) {
	svc, _ := newEmptyService(t)
	base := t.TempDir()
	models := filepath.Join(base, "models")
	dl := filepath.Join(models, "dl")
	svc.SetPathsProvider(stubPaths{p: usecontract.Paths{
		ModelDirs:   []string{models},
		DownloadDir: dl,
	}})

	rec := serveJSON(t, svc.Handler(), http.MethodGet, "/api/hub/download-target", nil)
	got := decodeDownloadTarget(t, rec)
	dir, _ := got["dir"].(string)
	if !samePath(dir, dl) {
		t.Fatalf("dir=%q, 期望下载目录 %q", dir, dl)
	}
}

func TestDownloadTargetNoConfiguredDirIs200WithHint(t *testing.T) {
	svc, _ := newEmptyService(t)
	// 模型域在线（调用成功）但用户未配置任何目录：不降级沙箱，返回 configured=false。
	svc.SetPathsProvider(stubPaths{p: usecontract.Paths{}})

	rec := serveJSON(t, svc.Handler(), http.MethodGet, "/api/hub/download-target", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("未配置也应 200 由前端引导, got %d: %s", rec.Code, rec.Body.String())
	}
	got := decodeDownloadTarget(t, rec)
	if got["configured"] != false {
		t.Fatalf("configured 应为 false: %v", got)
	}
	if got["dir"] != "" {
		t.Fatalf("未配置时 dir 应为空, got %q", got["dir"])
	}
	if msg, _ := got["message"].(string); msg == "" {
		t.Fatalf("应返回用户可见引导 message: %v", got)
	}
}

func TestDownloadTargetUnreachableFallsBackToSandbox(t *testing.T) {
	svc, _ := newEmptyService(t)
	svc.SetPathsProvider(stubPaths{err: errors.New("host channel closed")})

	rec := serveJSON(t, svc.Handler(), http.MethodGet, "/api/hub/download-target", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("降级场景应 200, got %d: %s", rec.Code, rec.Body.String())
	}
	got := decodeDownloadTarget(t, rec)
	if got["configured"] != true || got["sandbox"] != true || got["reachable"] != false {
		t.Fatalf("不可达应降级沙箱并标记 sandbox/reachable: %v", got)
	}
	dir, _ := got["dir"].(string)
	if !samePath(dir, svc.RootDir()) {
		t.Fatalf("降级 dir=%q, 期望沙箱 %q", dir, svc.RootDir())
	}
}
