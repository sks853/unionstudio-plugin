package hub

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyMissingTreeCopiesThenDoesNotOverwrite(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "plugins")

	if err := os.MkdirAll(filepath.Join(src, "modelscope"), 0o755); err != nil {
		t.Fatal(err)
	}
	bundled := []byte("bundled-manifest")
	if err := os.WriteFile(filepath.Join(src, "modelscope", "plugin.json"), bundled, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "modelscope", "ms.exe"), []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}

	CopyMissingTree(src, dst)

	manifest := filepath.Join(dst, "modelscope", "plugin.json")
	got, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("清单未释放: %v", err)
	}
	if string(got) != string(bundled) {
		t.Fatalf("清单内容 = %q, want %q", got, bundled)
	}
	if _, err := os.Stat(filepath.Join(dst, "modelscope", "ms.exe")); err != nil {
		t.Fatalf("exe 未释放: %v", err)
	}

	// 用户/升级后的同名文件在再次释放时不被出厂版本覆盖。
	user := []byte("user-manifest")
	if err := os.WriteFile(manifest, user, 0o644); err != nil {
		t.Fatal(err)
	}
	CopyMissingTree(src, dst)
	got, _ = os.ReadFile(manifest)
	if string(got) != string(user) {
		t.Fatalf("已存在文件不应被覆盖, got %q", got)
	}
}

func TestCopyMissingTreeMissingSrcIsNoop(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "plugins")
	CopyMissingTree(filepath.Join(t.TempDir(), "absent"), dst)
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("源不存在时不应创建目标目录, stat err=%v", err)
	}
}
