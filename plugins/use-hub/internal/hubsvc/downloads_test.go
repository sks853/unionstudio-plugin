package hubsvc

import (
	"net/http"
	"testing"
)

func TestDownloadsListAndClean(t *testing.T) {
	svc, _ := newEmptyService(t)

	rec := serveJSON(t, svc.Handler(), http.MethodGet, "/api/hub/downloads", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("列表应 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = serveJSON(t, svc.Handler(), http.MethodDelete, "/api/hub/downloads", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("清理应 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDownloadCancelUnknownIs400(t *testing.T) {
	svc, _ := newEmptyService(t)
	rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/downloads/nope/cancel", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("取消未知任务应 400, got %d", rec.Code)
	}
}

func TestDownloadDeleteUnknownIs404(t *testing.T) {
	svc, _ := newEmptyService(t)
	rec := serveJSON(t, svc.Handler(), http.MethodPost,
		"/api/hub/downloads/nope/delete", map[string]any{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("删除未知任务应 404, got %d", rec.Code)
	}
}
