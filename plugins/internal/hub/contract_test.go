package hub

import (
	"testing"
)

func TestResolveDownloadDir(t *testing.T) {
	cases := []struct {
		name      string
		download  string
		modelDirs []string
		fallback  string
		want      string
	}{
		{"显式下载目录优先", `D:\dl`, []string{`D:\models`}, `E:\fb`, `D:\dl`},
		{"空白下载目录回退首个非空模型目录", "  ", []string{"", `D:\m1`, `D:\m2`}, `E:\fb`, `D:\m1`},
		{"模型目录为空用 fallback", "", nil, `E:\fb`, `E:\fb`},
		{"都没有返回空串", " ", []string{" "}, " ", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ResolveDownloadDir(c.download, c.modelDirs, c.fallback); got != c.want {
				t.Fatalf("ResolveDownloadDir() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestJobProgress(t *testing.T) {
	cases := []struct {
		name string
		j    Job
		want int
	}{
		{"按字节换算", Job{State: "running", Done: 25, Total: 100}, 25},
		{"不超过 100", Job{State: "running", Done: 120, Total: 100}, 100},
		{"完成且无总大小按 100", Job{State: "done"}, 100},
		{"失败保留已有进度", Job{State: "failed", Done: 40, Total: 100}, 40},
		{"取消且无总量为 0", Job{State: "canceled"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := JobProgress(c.j); got != c.want {
				t.Fatalf("JobProgress() = %d, want %d", got, c.want)
			}
		})
	}
}

func TestSummarizeJobsCountsOrderAndLimit(t *testing.T) {
	jobs := []Job{
		{ID: "old-done", State: "done", StartedAt: 1, Repo: "a", File: "f1", Done: 10, Total: 10},
		{ID: "run-1", State: "running", StartedAt: 3, Repo: "b", File: "f2", Done: 5, Total: 10},
		{ID: "fail-1", State: "failed", StartedAt: 2, Repo: "c", File: "f3", Done: 1, Total: 4},
		{ID: "cancel-1", State: "canceled", StartedAt: 4},
	}
	got := SummarizeJobs(jobs, 2)

	if got.Active != 1 || got.Done != 1 || got.Failed != 1 {
		t.Fatalf("计数错误: %+v", got)
	}
	if len(got.Recent) != 2 {
		t.Fatalf("recent 条数 = %d, want 2", len(got.Recent))
	}
	// 按开始时间倒序：cancel-1(4)、run-1(3)。
	if got.Recent[0].ID != "cancel-1" || got.Recent[1].ID != "run-1" {
		t.Fatalf("recent 顺序错误: %+v", got.Recent)
	}
	if got.Recent[1].Progress != 50 {
		t.Fatalf("运行任务进度 = %d, want 50", got.Recent[1].Progress)
	}
}

func TestSummarizeJobsEmptyRecentIsNonNull(t *testing.T) {
	got := SummarizeJobs(nil, 5)
	if got.Recent == nil {
		t.Fatal("空队列的 Recent 应为非 nil 切片，序列化为 [] 而不是 null")
	}
	if len(got.Recent) != 0 {
		t.Fatalf("Recent 长度 = %d, want 0", len(got.Recent))
	}
}
