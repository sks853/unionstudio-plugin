package hub

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveJobFilesDeletesShardsAndEmptyRepoDir(t *testing.T) {
	root := t.TempDir()
	repoDir := filepath.Join(root, "org", "model")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(repoDir, "model.gguf")
	shard := filepath.Join(repoDir, "model-00001-of-00002.gguf")
	// 无关文件放在允许根层：验证只删同基线文件，同时不影响仓库空目录回收。
	other := filepath.Join(root, "other.txt")
	for _, p := range []string{target, shard, other} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := RemoveJobFiles(target, []string{root})
	if err != nil {
		t.Fatalf("RemoveJobFiles 失败: %v", err)
	}
	if removed != 2 {
		t.Fatalf("应删除主文件与 1 个分片共 2 个, got %d", removed)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("同目录无关文件不应被删: %v", err)
	}
	// org/model 空了应被回收，org 也空则继续回收到 root 前停止。
	if _, err := os.Stat(repoDir); !os.IsNotExist(err) {
		t.Fatalf("空仓库目录应被删除, stat err=%v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("允许根目录本身必须保留: %v", err)
	}
}

func TestRemoveJobFilesRejectsOutsideRoot(t *testing.T) {
	allowed := t.TempDir()
	outside := filepath.Join(t.TempDir(), "x.gguf")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveJobFiles(outside, []string{allowed}); err == nil {
		t.Fatal("根范围外的文件必须拒绝删除")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("被拒绝后文件应仍存在: %v", err)
	}
}

func TestRemoveJobFilesRejectsEmptyRootsAndDest(t *testing.T) {
	if _, err := RemoveJobFiles("x.gguf", nil); err == nil {
		t.Fatal("没有允许根时必须 fail-closed")
	}
	if _, err := RemoveJobFiles("", []string{t.TempDir()}); err == nil {
		t.Fatal("空路径应报错")
	}
}
