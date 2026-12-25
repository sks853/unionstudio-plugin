package hub

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"unionstudio-plugin/plugins/internal/hubcfg"
)

// BuildSources 按持久化插件条目组装来源与容器：没有内置特权来源。
// 停用的插件不加载；探测失败不摘掉它，界面上能看到「哪条配置没加载起来」，
// 改完保存即可生效。
//
// 插件是分层的：容器（第一层）只读清单、不起进程，它决定界面上有没有那一页；
// 来源（第二层）挂在容器上，容器没装或没启用时来源不起进程，只留一条原因——
// 让「装了来源却什么也没出现」有一个能读到的解释。
//
// cfgDir 是配置文件所在目录，插件相对路径都相对它解析；dl 是共享下载队列，
// 每个来源的宿主通道挂在各自上下文上。
func BuildSources(plugins []hubcfg.Plugin, cfgDir string, dl *Downloads) ([]Source, []ContainerInfo) {
	srcs := make([]Source, 0, len(plugins))
	containers := make([]ContainerInfo, 0, 1)
	// ready 记第一层此刻能不能用：装上了且没停用。第二层据此决定是否加载。
	ready := make(map[string]bool, 2)
	names := make(map[string]string, 2)
	for _, p := range plugins {
		dir := PackDir(p, cfgDir)
		// 先读清单判断角色。清单读不出来时退回配置里记着的 kind（安装/种子时写过），
		// 这样「装了容器又删掉 plugins/hub」也能报成「容器没加载」，
		// 而不是凭空多出一个加载失败的来源。
		var m Manifest
		var mErr error
		if dir != "" {
			m, mErr = ReadManifest(dir)
		}
		kind := p.Kind
		if mErr == nil {
			kind = m.Kind
		}
		if kind != KindRepoContainer {
			continue
		}
		c := ReadContainer(p.ID, dir, p.Name)
		if p.Disabled {
			// 停用不是错误：容器留在列表里，只是不渲染页面。
			c.Loaded = false
			c.Error = ""
		} else if c.Error != "" {
			c.Loaded = false
		}
		containers = append(containers, c)
		ready[p.ID] = !p.Disabled && c.Loaded
		name := p.Name
		if name == "" && mErr == nil {
			name = m.Name
		}
		names[p.ID] = name
	}
	for _, p := range plugins {
		dir := PackDir(p, cfgDir)
		var m Manifest
		var mErr error
		if dir != "" {
			m, mErr = ReadManifest(dir)
		}
		kind := p.Kind
		if mErr == nil {
			kind = m.Kind
		}
		if kind == KindRepoContainer {
			continue
		}
		if p.Disabled {
			continue
		}
		cmd, args := pluginCommand(p, cfgDir)
		spec := PluginSpec{
			ID:         p.ID,
			Name:       p.Name,
			Command:    cmd,
			Args:       args,
			Env:        p.Env,
			Config:     p.Config,
			Token:      p.Token,
			TimeoutSec: p.TimeoutSec,
		}
		if mErr == nil {
			spec.Kind = m.Kind
			spec.Container = m.Container
			spec.UIMode = m.UI.Mode
			// 插槽声明随来源描述交给界面；界面没有这份元数据就无法插入任何东西。
			spec.Contributes = m.Contributes
			// 包里带了视图就告诉界面：这一家的结果由它自己画。
			spec.View = HasView(dir)
		}
		ps := NewPluginSource(spec)
		// 每个插件挂一条只属于自己的宿主通道：插件经它提交下载、查自己的任务，
		// 队列与来源上下文都由这条通道注入，插件自己接触不到磁盘和别家的任务。
		ps.SetHost(NewHost(dl, spec))
		// 包形态的插件先读清单：声明了本期不支持的自定义界面就不起进程，
		// 但来源留在列表里带原因，用户才知道自己装的东西为什么没生效；
		// 清单读不出来按现状走探测，错误会由探测给出更具体的信息。
		if mErr == nil {
			if reason := m.BlockReason(); reason != "" {
				ps.Block(reason)
				srcs = append(srcs, ps)
				continue
			}
			if need := unmetContainer(m, spec.Container, ready, names); need != "" {
				ps.Block(need)
				srcs = append(srcs, ps)
				continue
			}
		}
		// 探测只是问一句「你能干什么」，超时给短一点，别拖慢启动。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = ps.Probe(ctx)
		cancel()
		srcs = append(srcs, ps)
	}
	return srcs, containers
}

// unmetContainer 返回「这层依赖没就绪」的原因；都就绪时返回空。
// container 是清单里显式写的挂载点，requires 是通用依赖，两者都要满足。
func unmetContainer(m Manifest, container string, ready map[string]bool, names map[string]string) string {
	want := append([]string(nil), m.Requires...)
	if container != "" {
		want = append(want, container)
	}
	for _, id := range want {
		if id == "" || ready[id] {
			continue
		}
		if names[id] != "" {
			return "依赖的仓库容器没有就绪：" + names[id]
		}
		return "依赖的仓库容器没有就绪：" + id
	}
	return ""
}

// PackDir 把配置里的插件目录解析成绝对路径；命令式条目返回空。
func PackDir(p hubcfg.Plugin, cfgDir string) string {
	if strings.TrimSpace(p.Dir) == "" {
		return ""
	}
	if filepath.IsAbs(p.Dir) {
		return filepath.Clean(p.Dir)
	}
	return filepath.Join(cfgDir, filepath.FromSlash(p.Dir))
}

// pluginCommand 算出插件该执行什么：
// 打包形态是 <配置目录>/<Dir>/<Entry>，老形态走命令名解析。
func pluginCommand(p hubcfg.Plugin, cfgDir string) (string, []string) {
	if p.Dir != "" {
		entry := p.Entry
		if entry == "" {
			if m, err := ReadManifest(filepath.Join(cfgDir, filepath.FromSlash(p.Dir))); err == nil {
				entry = m.Entry
			}
		}
		if entry != "" {
			return filepath.Join(cfgDir, filepath.FromSlash(p.Dir), filepath.FromSlash(entry)), p.Args
		}
	}
	return resolvePluginCommand(p.Command), p.Args
}

// resolvePluginCommand 让配置里只写文件名（如 unionstudio-hub-modelscope.exe）
// 也能找到随程序一起发布的插件：先看引擎所在目录，找不到再交给 PATH。
// 这样整个目录挪到别的机器上，插件路径不会失效。
func resolvePluginCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || filepath.IsAbs(cmd) || strings.ContainsAny(cmd, `/\:`) {
		return cmd
	}
	exe, err := os.Executable()
	if err != nil {
		return cmd
	}
	p := filepath.Join(filepath.Dir(exe), cmd)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return cmd
}
