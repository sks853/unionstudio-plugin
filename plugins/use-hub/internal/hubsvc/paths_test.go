package hubsvc

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"unionstudio-plugin/pkg/usecontract"
)

func TestPlanDownloadAutoSelection(t *testing.T) {
	base := t.TempDir()
	models := filepath.Join(base, "models")
	dl := filepath.Join(models, "dl")

	// 下载目录优先于第一个模型目录。
	dir, roots, err := planDownload("", usecontract.Paths{
		ModelDirs:   []string{models},
		DownloadDir: dl,
	}, base+"\\sandbox", true)
	if err != nil {
		t.Fatalf("下载目录优先选择失败: %v", err)
	}
	if !samePath(dir, dl) {
		t.Fatalf("dir=%q, 期望下载目录 %q", dir, dl)
	}
	if !containsRoot(roots, models) || !containsRoot(roots, dl) {
		t.Fatalf("roots 应包含模型与下载目录, got %v", roots)
	}

	// 未指定下载目录时回退第一个模型目录。
	dir, _, err = planDownload("", usecontract.Paths{ModelDirs: []string{models}}, "", true)
	if err != nil {
		t.Fatalf("回退首个模型目录失败: %v", err)
	}
	if !samePath(dir, models) {
		t.Fatalf("dir=%q, 期望 %q", dir, models)
	}
}

func TestPlanDownloadNoConfiguredDir(t *testing.T) {
	// 模型域在线但用户没配目录：明确报错，不静默落到沙箱。
	_, _, err := planDownload("", usecontract.Paths{}, "", true)
	if err != errNoModelDir {
		t.Fatalf("期望 errNoModelDir, got %v", err)
	}
}

func TestPlanDownloadExplicitDirBoundary(t *testing.T) {
	base := t.TempDir()
	models := filepath.Join(base, "models")
	outside := filepath.Join(base, "outside")

	if _, _, err := planDownload(outside, usecontract.Paths{ModelDirs: []string{models}}, "", true); err != errDirOutside {
		t.Fatalf("越界目录应被拒, got %v", err)
	}

	inside := filepath.Join(models, "nested")
	dir, _, err := planDownload(inside, usecontract.Paths{ModelDirs: []string{models}}, "", true)
	if err != nil {
		t.Fatalf("模型目录子目录应放行: %v", err)
	}
	if !samePath(dir, inside) {
		t.Fatalf("dir=%q 期望 %q", dir, inside)
	}
}

func TestPlanDownloadUnreachableFallsBackToSandbox(t *testing.T) {
	sandbox := filepath.Join(t.TempDir(), "hub-downloads")
	dir, roots, err := planDownload("", usecontract.Paths{}, sandbox, false)
	if err != nil {
		t.Fatalf("模型域不可达应降级沙箱: %v", err)
	}
	if !samePath(dir, sandbox) || !containsRoot(roots, sandbox) {
		t.Fatalf("降级目录/根不正确: dir=%q roots=%v", dir, roots)
	}

	if _, _, err := planDownload("", usecontract.Paths{}, "", false); err == nil {
		t.Fatal("沙箱也为空时应报错")
	}
}

func TestJoinDest(t *testing.T) {
	dir := t.TempDir()
	dest, err := joinDest(dir, "Qwen/Org", "model.gguf")
	if err != nil {
		t.Fatalf("合法仓库名失败: %v", err)
	}
	want := filepath.Join(dir, "Qwen", "Org", "model.gguf")
	if !samePath(dest, want) {
		t.Fatalf("dest=%q 期望 %q", dest, want)
	}

	if _, err := joinDest(dir, "../escape", "m.gguf"); err != errBadRepoName {
		t.Fatalf(".. 仓库段应拒绝, got %v", err)
	}
	if _, err := joinDest(dir, `bad\name`, "m.gguf"); err != errBadRepoName {
		t.Fatalf("反斜杠仓库名应拒绝, got %v", err)
	}
	if _, err := joinDest(dir, "org/repo", ""); err != errEmptyRepoFile {
		t.Fatalf("空文件名应拒绝, got %v", err)
	}
}

func TestDecodePaths(t *testing.T) {
	want := usecontract.Paths{ModelDirs: []string{`D:\models`}, DownloadDir: `D:\models\dl`}

	direct, _ := json.Marshal(want)
	got, err := decodePaths(direct)
	if err != nil || len(got.ModelDirs) != 1 || got.DownloadDir != want.DownloadDir {
		t.Fatalf("直接 Paths 解码失败: %+v err=%v", got, err)
	}

	enveloped, _ := json.Marshal(map[string]any{"ok": true, "data": want})
	got, err = decodePaths(enveloped)
	if err != nil || got.DownloadDir != want.DownloadDir {
		t.Fatalf("data 信封解码失败: %+v err=%v", got, err)
	}

	double, _ := json.Marshal(map[string]any{
		"ok": true,
		"result": map[string]any{"ok": true, "data": want},
	})
	got, err = decodePaths(double)
	if err != nil || len(got.ModelDirs) != 1 {
		t.Fatalf("result.data 双层信封解码失败: %+v err=%v", got, err)
	}

	// 空配置（model_dirs=null）是合法响应，不能当解析失败。
	empty := json.RawMessage(`{"model_dirs":null,"download_dir":""}`)
	got, err = decodePaths(empty)
	if err != nil || len(got.ModelDirs) != 0 {
		t.Fatalf("空目录响应应正常解码: %+v err=%v", got, err)
	}

	if _, err := decodePaths(json.RawMessage(`{"unrelated":1}`)); err == nil {
		t.Fatal("缺少 model_dirs 字段应报错")
	}
}

func samePath(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}

func containsRoot(roots []string, target string) bool {
	targetAbs, _ := filepath.Abs(target)
	for _, r := range roots {
		ra, _ := filepath.Abs(r)
		if strings.EqualFold(filepath.Clean(ra), filepath.Clean(targetAbs)) {
			return true
		}
	}
	return false
}
