package hub

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// TestCallOpOnlyDeclaredCapabilities 是能力协商的底线：没声明过的动作连进程都不起。
// 用一条不存在的路径当命令，就是要把「起了进程才发现不会」这条路堵死——
// 如果它真去启动了，返回的会是「无法启动」而不是 UNSUPPORTED。
func TestCallOpOnlyDeclaredCapabilities(t *testing.T) {
	spec := PluginSpec{ID: "fake", Command: filepath.Join(t.TempDir(), "no-such-plugin")}
	src := NewPluginSource(spec)
	src.caps = map[string]bool{"search": true, "bulk": true}

	if _, err := src.CallOp(context.Background(), "explode", nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("未声明的动作应回 UNSUPPORTED，实际：%v", err)
	}
	if _, err := src.CallOp(context.Background(), "   ", nil); err == nil || errors.Is(err, ErrUnsupported) {
		t.Fatalf("空动作名应是参数问题，不该是「不支持」，实际：%v", err)
	}

	// 声明过的动作照常转发：这里命令不存在，所以失败点是「起不来」而不是「没声明」。
	if _, err := src.CallOp(context.Background(), "bulk", nil); err == nil || errors.Is(err, ErrUnsupported) {
		t.Fatalf("声明过的动作应该真的去调用插件，实际：%v", err)
	}
}

// TestInfoReportsExtraCapabilities 确认界面拿到的能力清单里有插件自定义动作，
// 而且平台认识的那几个排在前面、其余按字典序——界面按这份清单决定给不给入口。
func TestInfoReportsExtraCapabilities(t *testing.T) {
	src := NewPluginSource(PluginSpec{ID: "fake"})
	src.caps = map[string]bool{
		"search": true, "files": true, "resolve": true,
		"bulk": true, "zap": true,
	}
	want := []string{"search", "files", "resolve", "bulk", "zap"}
	if got := src.Info().Capable; !reflect.DeepEqual(got, want) {
		t.Fatalf("能力清单是 %v，期望 %v", got, want)
	}

	// 没加载起来的插件不谈能力：列一堆它现在做不了的事只会误导。
	src.loadErr = "起不来"
	if got := src.Info().Capable; len(got) != 0 {
		t.Fatalf("加载失败的插件不该报能力，实际 %v", got)
	}
}

// TestSplitFiles 确认「全部下载」只接受仓库里真实存在的路径。
func TestSplitFiles(t *testing.T) {
	all := []File{{Path: "a.gguf"}, {Path: "sub/b.gguf"}}

	picked, unknown := splitFiles(all, nil)
	if len(picked) != 2 || len(unknown) != 0 {
		t.Fatalf("不给文件名时应整仓下载，实际 picked=%v unknown=%v", picked, unknown)
	}

	picked, unknown = splitFiles(all, []string{"sub/b.gguf", "c.gguf", "sub/b.gguf", " "})
	if len(picked) != 1 || picked[0].Path != "sub/b.gguf" {
		t.Fatalf("应按仓库清单挑文件，实际 %v", picked)
	}
	if !reflect.DeepEqual(unknown, []string{"c.gguf"}) {
		t.Fatalf("仓库里没有的名字应单独报出来，实际 %v", unknown)
	}
}

// TestModelscopeDeclaresBulk 确认魔塔插件自己声明了 bulk：界面上的「全部下载」
// 全靠这一条，漏了它按钮就不出现，用户以为功能没做。
func TestModelscopeDeclaresBulk(t *testing.T) {
	caps := New("").OpCaps()
	found := false
	for _, c := range caps {
		if c == "bulk" {
			found = true
		}
	}
	if !found {
		t.Fatalf("魔塔插件没有声明 bulk：%v", caps)
	}
}
