package hubsvc

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"unionstudio-plugin/plugins/internal/hub"
)

func TestHandleFinishedTriggersRescanOnlyOnDone(t *testing.T) {
	svc, _ := newEmptyService(t)
	got := make(chan string, 4)
	svc.SetRescanFunc(func(_ context.Context, dest string) error {
		got <- dest
		return nil
	})

	doneDest := filepath.Join(t.TempDir(), "model.gguf")
	svc.handleJobFinished(hub.Job{State: "done", Dest: doneDest})
	select {
	case d := <-got:
		if d != doneDest {
			t.Fatalf("通知路径 = %q, 期望 %q", d, doneDest)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("done 任务应触发 rescan 通知")
	}

	// 失败/取消/仍在运行都不应通知。
	for _, st := range []string{"failed", "canceled", "running"} {
		svc.handleJobFinished(hub.Job{State: st, Dest: "should-not-scan.gguf"})
	}
	select {
	case d := <-got:
		t.Fatalf("非 done 状态不应触发 rescan, 收到 %q", d)
	case <-time.After(150 * time.Millisecond):
	}

	// done 但没有落盘路径也不通知。
	svc.handleJobFinished(hub.Job{State: "done", Dest: "   "})
	select {
	case d := <-got:
		t.Fatalf("空路径不应触发 rescan, 收到 %q", d)
	case <-time.After(150 * time.Millisecond):
	}
}
