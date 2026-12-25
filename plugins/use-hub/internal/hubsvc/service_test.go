package hubsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"unionstudio/platform/plugin"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/use-hub/internal/hubstore"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	cfgDir := t.TempDir()
	svc, err := New(filepath.Join(cfgDir, "downloads"), cfgDir, &hubstore.Settings{})
	if err != nil {
		t.Fatalf("New() 失败: %v", err)
	}
	return svc
}

func TestHealthEndpoint(t *testing.T) {
	svc := newTestService(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	svc.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("health 状态码 = %d, want 200", rec.Code)
	}
	var body map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("health 响应不是 JSON: %v", err)
	}
	if !body["ok"] {
		t.Fatalf("health 响应 ok != true: %s", rec.Body.String())
	}
}

func TestJobsHTTPEmpty(t *testing.T) {
	svc := newTestService(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/hub/jobs", nil)
	svc.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("jobs 状态码 = %d, want 200", rec.Code)
	}
	var got usecontract.JobsResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("jobs 响应不是契约 JSON: %v", err)
	}
	if got.Active != 0 || got.Done != 0 || got.Failed != 0 || got.Recent == nil {
		t.Fatalf("空队列摘要不符合预期: %+v", got)
	}
}

func TestJobsOp(t *testing.T) {
	svc := newTestService(t)

	resp := svc.HandleOp(plugin.Request{Op: usecontract.OpHubJobs})
	if !resp.OK {
		t.Fatalf("hub.jobs op 失败: %s", resp.Error)
	}
	var got usecontract.JobsResult
	if err := json.Unmarshal(resp.Data, &got); err != nil {
		t.Fatalf("hub.jobs Data 不是 JobsResult: %v", err)
	}
	if got.Recent == nil {
		t.Fatal("Recent 应序列化为空数组")
	}

	bad := svc.HandleOp(plugin.Request{Op: "not.an.op"})
	if bad.OK {
		t.Fatal("未知 op 应返回失败")
	}
}

func TestDescribe(t *testing.T) {
	svc := newTestService(t)
	d := svc.Describe("1.2.3")
	if !d.OK || d.Name != "模型仓库" || d.Version != "1.2.3" {
		t.Fatalf("describe 不符合预期: %+v", d)
	}
	if len(d.Capabilities) != 1 || d.Capabilities[0] != "model-hub" {
		t.Fatalf("capabilities = %v, want [model-hub]", d.Capabilities)
	}
}
