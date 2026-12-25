package hub

import (
	"context"
	"testing"
)

// 插槽声明只做逐条丢弃：一条写错不影响插件装载，也不影响别的条。
func TestManifestContributesFiltering(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string // 期望留下的 slot:type:op
	}{
		{
			name: "动作声明过才留下",
			body: `{"id":"p","name":"P","kind":"repo-source","entry":"p.exe",
				"capabilities":["search","stats"],
				"contributes":[
					{"slot":"dashboard.card","type":"metric","title":"插件卡片","op":"stats","field":"count"},
					{"slot":"model.section","type":"kv","title":"技术参数","op":"inspect","items":["arch"]}]}`,
			want: []string{"dashboard.card:metric:stats"},
		},
		{
			name: "能力名大小写与空白不影响判定",
			body: `{"id":"p","name":"P","kind":"repo-source","entry":"p.exe",
				"capabilities":[" Stats "],
				"contributes":[{"slot":"dashboard.card","type":"metric","title":"卡","op":"stats","field":"n"}]}`,
			want: []string{"dashboard.card:metric:stats"},
		},
		{
			name: "每个位置每个插件各有上限",
			body: `{"id":"p","name":"P","kind":"repo-source","entry":"p.exe",
				"capabilities":["stats","inspect"],
				"contributes":[
					{"slot":"dashboard.card","type":"metric","title":"A","op":"stats","field":"n"},
					{"slot":"dashboard.card","type":"metric","title":"B","op":"stats","field":"n"},
					{"slot":"model.section","type":"kv","title":"C","op":"inspect","items":["a"]},
					{"slot":"model.section","type":"kv","title":"D","op":"inspect","items":["a"]},
					{"slot":"model.section","type":"text","title":"E","op":"inspect"}]}`,
			want: []string{"dashboard.card:metric:stats", "model.section:kv:inspect", "model.section:kv:inspect"},
		},
		{
			name: "未知位置、未知类型、空标题、缺字段一律丢弃",
			body: `{"id":"p","name":"P","kind":"repo-source","entry":"p.exe",
				"capabilities":["stats"],
				"contributes":[
					{"slot":"model.header","type":"metric","title":"X","op":"stats","field":"n"},
					{"slot":"dashboard.card","type":"chart","title":"X","op":"stats","field":"n"},
					{"slot":"dashboard.card","type":"metric","title":"","op":"stats","field":"n"},
					{"slot":"dashboard.card","type":"metric","title":"X","op":"stats"},
					{"slot":"model.section","type":"kv","title":"X","op":"stats","items":[]},
					{"slot":"dashboard.card","type":"metric","title":"Y","op":"stats","field":"n"}]}`,
			want: []string{"dashboard.card:metric:stats"},
		},
		{
			name: "没有任何声明时不留空切片",
			body: `{"id":"p","name":"P","kind":"repo-source","entry":"p.exe","capabilities":["search"]}`,
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeManifest(t, dir, c.body)
			m, err := ReadManifest(dir)
			if err != nil {
				t.Fatalf("清单应当可用，实际失败：%v", err)
			}
			got := make([]string, 0, len(m.Contributes))
			for _, ct := range m.Contributes {
				got = append(got, ct.Slot+":"+ct.Type+":"+ct.Op)
			}
			if len(got) != len(c.want) {
				t.Fatalf("插槽条数不符：期望 %v，实际 %v", c.want, got)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("第 %d 条不符：期望 %v，实际 %v", i, c.want, got)
				}
			}
		})
	}
}

// 没加载起来的插件不对外声明插槽：停用/删除后界面必须立刻没有这块内容。
func TestInfoHidesSlotWhenNotLoaded(t *testing.T) {
	contribs := []Contribution{{Slot: SlotDashboardCard, Type: SlotTypeMetric, Title: "卡", Op: "stats", Field: "n"}}

	// 可执行文件不存在 → 探测失败 → 不再声明插槽。
	broken := NewPluginSource(PluginSpec{
		ID:          "p1",
		Name:        "P1",
		Command:     "nonexistent-binary-for-slot-test",
		Contributes: contribs,
	})
	if err := broken.Probe(context.Background()); err == nil {
		t.Fatal("探测本应失败")
	}
	if info := broken.Info(); len(info.Contributes) != 0 {
		t.Fatalf("加载失败时不该声明插槽，实际 %v", info.Contributes)
	}

	// 被拦下的插件根本没跑过，同样不声明。
	blocked := NewPluginSource(PluginSpec{ID: "p2", Name: "P2", Contributes: contribs})
	blocked.Block("自定义界面本期不支持")
	if info := blocked.Info(); len(info.Contributes) != 0 {
		t.Fatalf("被拦下的插件不该声明插槽，实际 %v", info.Contributes)
	}
}
