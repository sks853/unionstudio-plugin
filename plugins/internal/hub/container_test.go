package hub

import (
	"os"
	"path/filepath"
	"testing"
)

// writeManifest 在临时目录里放一份清单，按需覆盖字段。
func writeManifest(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 容器只声明页面，不带可执行文件：entry 允许省略，其它角色仍然必须有。
func TestManifestEntryRequiredOnlyForProcess(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"容器可以没有 entry", `{"id":"hub","name":"模型仓库","kind":"repo-container","ui":{"layout":"hub"}}`, false},
		{"来源必须有 entry", `{"id":"x","name":"X","kind":"repo-source"}`, true},
		{"老包（无 kind）按来源处理，必须有 entry", `{"id":"x","name":"X"}`, true},
		{"应用必须有 entry", `{"id":"x","name":"X","kind":"app"}`, true},
		{"容器的 entry 也不能跳出目录", `{"id":"hub","name":"H","kind":"repo-container","entry":"../x.exe"}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeManifest(t, dir, c.body)
			_, err := ReadManifest(dir)
			if c.wantErr && err == nil {
				t.Fatalf("期望校验失败，实际通过")
			}
			if !c.wantErr && err != nil {
				t.Fatalf("期望通过，实际失败：%v", err)
			}
		})
	}
}

// 读不到清单、目录没配、声明了自定义界面：都算「没加载」，但不返回错误，
// 界面要能把这条目和原因一起显示出来。
func TestReadContainer(t *testing.T) {
	root := t.TempDir()

	okDir := filepath.Join(root, "plugins", "hub")
	writeManifest(t, okDir, `{"id":"hub","name":"模型仓库","version":"1.0.0","kind":"repo-container","ui":{"layout":"hub"}}`)

	customDir := filepath.Join(root, "plugins", "custom")
	writeManifest(t, customDir, `{"id":"custom","name":"自定义","kind":"repo-container","ui":{"mode":"custom","layout":"hub"}}`)

	t.Run("正常容器", func(t *testing.T) {
		c := ReadContainer("hub", okDir, "")
		if !c.Loaded || c.Error != "" {
			t.Fatalf("应当加载成功，实际 %+v", c)
		}
		if c.Name != "模型仓库" || c.Layout != "hub" || c.ID != "hub" {
			t.Fatalf("字段不对：%+v", c)
		}
	})

	t.Run("配置里的名字优先", func(t *testing.T) {
		c := ReadContainer("hub", okDir, "我的仓库")
		if c.Name != "我的仓库" {
			t.Fatalf("应当用配置里的名字，实际 %q", c.Name)
		}
	})

	t.Run("没有目录", func(t *testing.T) {
		c := ReadContainer("hub", "", "")
		if c.Loaded || c.Error == "" {
			t.Fatalf("没有目录应当算没加载并带原因，实际 %+v", c)
		}
		if c.Name != "hub" {
			t.Fatalf("没有名字时应当退回 id，实际 %q", c.Name)
		}
	})

	t.Run("目录里没有清单", func(t *testing.T) {
		c := ReadContainer("hub", filepath.Join(root, "plugins", "missing"), "")
		if c.Loaded || c.Error == "" {
			t.Fatalf("清单缺失应当算没加载，实际 %+v", c)
		}
	})

	t.Run("自定义界面不加载", func(t *testing.T) {
		c := ReadContainer("custom", customDir, "自定义")
		if c.Loaded || c.Error != BlockedCustomUI {
			t.Fatalf("custom 应当被标明原因，实际 %+v", c)
		}
	})
}
