package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/config"
	"unionstudio-plugin/plugins/use-engine/internal/hub"
	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
)

// 模型社区插件：装一个 zip、按包里的清单渲染参数、每个插件在仓库页占一块面板。
//
// 平台在这里只做四件事：解压、记配置、起进程、把清单里的配置项交给用户填。
// 它不认识魔塔，也不认识 Hugging Face——那些知识属于插件包。

// pluginView 是设置页插件卡片要的一份数据。
type pluginView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// Kind / Container 来自清单：容器只声明页面，来源声明自己挂在哪个容器下。
	Kind       string `json:"kind"`
	Container  string `json:"container"`
	Dir        string `json:"dir"`
	Entry      string `json:"entry"`
	TimeoutSec int    `json:"timeout_sec"`
	Disabled   bool   `json:"disabled"`
	// Packaged 为 false 表示这是老写法的命令式配置，没有清单也就没有参数面板。
	Packaged bool              `json:"packaged"`
	Loaded   bool              `json:"loaded"`
	Error    string            `json:"error"`
	Fields   []hub.Field       `json:"fields"`
	Config   map[string]string `json:"config"`
}

// pluginsRoot 是插件包解压后的根目录，与 config.json 同级。
func (s *Server) pluginsRoot() string {
	return filepath.Join(filepath.Dir(s.cfgPath), "plugins")
}

// pluginDir 返回某个条目对应的包目录绝对路径；命令式条目返回空。
func (s *Server) pluginDir(p config.HubPlugin) string {
	return packDir(p, filepath.Dir(s.cfgPath))
}

// handlePluginsList 列出全部插件：清单里的元信息 + 当前加载状态 + 参数定义。
func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	live := map[string]hub.SourceInfo{}
	for _, it := range s.hubs.List() {
		live[it.ID] = it
	}
	// 容器不在来源里（它没有进程），加载状态单独取一份。
	containers := map[string]hub.ContainerInfo{}
	for _, c := range s.hubs.Containers() {
		containers[c.ID] = c
	}

	out := make([]pluginView, 0, len(cfg.HubPlugins))
	for _, p := range cfg.HubPlugins {
		v := pluginView{
			ID:         p.ID,
			Name:       p.Name,
			Kind:       p.Kind,
			TimeoutSec: p.TimeoutSec,
			Disabled:   p.Disabled,
			Dir:        p.Dir,
			Entry:      p.Entry,
			Config:     map[string]string{},
		}
		if dir := s.pluginDir(p); dir != "" {
			if m, err := hub.ReadManifest(dir); err == nil {
				v.Packaged = true
				v.Version = m.Version
				v.Description = m.Description
				v.Fields = m.Fields
				v.Kind = m.Kind
				v.Container = m.Container
				if v.Name == "" {
					v.Name = m.Name
				}
			}
		}
		for k, val := range p.Config {
			if isSecretField(k) && val != "" {
				v.Config[k] = maskSecret(val)
				continue
			}
			v.Config[k] = val
		}
		if it, ok := live[p.ID]; ok {
			v.Loaded = it.Enabled
			v.Error = it.Error
		} else if c, ok := containers[p.ID]; ok {
			v.Loaded = c.Loaded
			v.Error = c.Error
		} else if p.Disabled {
			v.Error = ""
		}
		if v.Name == "" {
			v.Name = p.ID
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out, "root": s.pluginsRoot()})
}

// handlePluginInstall 接收一个或多个 .zip 插件包。
//
// 一次上传多个包就一次装完：任何一个包有问题只影响它自己，其余的照装，
// 前端按 name 把失败原因显示在对应文件上。
func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 600<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请以 multipart/form-data 上传插件包")
		return
	}
	root := s.pluginsRoot()
	upDir := filepath.Join(root, ".upload")
	if err := os.MkdirAll(upDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, "无法创建上传目录："+err.Error())
		return
	}
	defer os.RemoveAll(upDir)

	type packed struct {
		name string
		m    hub.Manifest
		dir  string
	}
	var done []packed
	var failed []map[string]string

	n := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "读取上传内容失败")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		n++
		name := filepath.Base(part.FileName())
		zipPath := filepath.Join(upDir, "pack.zip")
		f, err := os.Create(zipPath)
		if err != nil {
			part.Close()
			failed = append(failed, map[string]string{"name": name, "error": "无法写入临时文件"})
			continue
		}
		_, cpErr := io.Copy(f, io.LimitReader(part, 512<<20))
		f.Close()
		part.Close()
		if cpErr != nil {
			failed = append(failed, map[string]string{"name": name, "error": "上传中断"})
			continue
		}
		m, dir, err := hub.InstallZip(zipPath, root)
		_ = os.Remove(zipPath)
		if err != nil {
			failed = append(failed, map[string]string{"name": name, "error": err.Error()})
			continue
		}
		done = append(done, packed{name: name, m: m, dir: dir})
	}
	if n == 0 {
		writeErr(w, http.StatusBadRequest, "没有收到插件包")
		return
	}

	if len(done) > 0 {
		s.mu.Lock()
		cfg := s.cfg
		s.mu.Unlock()
		for _, d := range done {
			rel, err := filepath.Rel(filepath.Dir(s.cfgPath), d.dir)
			if err != nil {
				rel = d.dir
			}
			rel = filepath.ToSlash(rel)
			replaced := false
			for i := range cfg.HubPlugins {
				if cfg.HubPlugins[i].ID != d.m.ID {
					continue
				}
				// 升级保留用户填过的配置与停用状态：换个版本不该把令牌弄丢。
				cfg.HubPlugins[i].Dir = rel
				cfg.HubPlugins[i].Kind = d.m.Kind
				cfg.HubPlugins[i].Entry = d.m.Entry
				cfg.HubPlugins[i].Command = ""
				cfg.HubPlugins[i].Name = d.m.Name
				cfg.HubPlugins[i].TimeoutSec = d.m.TimeoutSec
				if cfg.HubPlugins[i].Config == nil {
					cfg.HubPlugins[i].Config = map[string]string{}
				}
				replaced = true
				break
			}
			if !replaced {
				cfg.HubPlugins = append(cfg.HubPlugins, config.HubPlugin{
					ID:         d.m.ID,
					Name:       d.m.Name,
					Kind:       d.m.Kind,
					Dir:        rel,
					Entry:      d.m.Entry,
					TimeoutSec: d.m.TimeoutSec,
					Config:     map[string]string{},
				})
			}
		}
		// 默认来源只能是来源，不能是容器：容器没有检索能力，指到它等于没有默认来源。
		if cfg.HubDefault == "" {
			for _, d := range done {
				if d.m.Kind == hub.KindRepoSource {
					cfg.HubDefault = d.m.ID
					break
				}
			}
			if cfg.HubDefault == "" && len(cfg.HubPlugins) > 0 {
				cfg.HubDefault = cfg.HubPlugins[0].ID
			}
		}
		if _, err := s.applyConfig(cfg); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	installed := make([]map[string]string, 0, len(done))
	for _, d := range done {
		installed = append(installed, map[string]string{
			"id": d.m.ID, "name": d.m.Name, "version": d.m.Version,
		})
	}
	if failed == nil {
		failed = []map[string]string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"installed": installed, "failed": failed})
}

// handlePluginRemove 移除插件：先摘配置，再删目录。
// 配置先落地是关键——删目录失败时插件已经不在列表里，不会出现「点了移除还在」。
func (s *Server) handlePluginRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	idx := -1
	for i := range cfg.HubPlugins {
		if cfg.HubPlugins[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "没有这个插件")
		return
	}
	p := cfg.HubPlugins[idx]
	cfg.HubPlugins = append(cfg.HubPlugins[:idx], cfg.HubPlugins[idx+1:]...)
	if _, err := s.applyConfig(cfg); err != nil {
		code := http.StatusInternalServerError
		writeErr(w, code, err.Error())
		return
	}
	notice := ""
	if dir := s.pluginDir(p); dir != "" {
		// 只删 plugins/ 下面的目录：配置里写了一个绝对路径也不该顺着它删别处。
		if pathutil.IsUnder(dir, s.pluginsRoot()) {
			if err := os.RemoveAll(dir); err != nil {
				notice = "插件已从列表移除，但目录没删掉（可能还有进程占用）：" + err.Error()
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "notice": notice})
}

// handlePluginConfig 保存插件自己的参数。留空或回传打码值表示「沿用原值」，
// 所以改其它参数不会把已经填好的令牌抹掉。
func (s *Server) handlePluginConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Config map[string]string `json:"config"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	found := false
	for i := range cfg.HubPlugins {
		if cfg.HubPlugins[i].ID != id {
			continue
		}
		merged := map[string]string{}
		for k, v := range cfg.HubPlugins[i].Config {
			merged[k] = v
		}
		for k, v := range body.Config {
			k = strings.ToLower(strings.TrimSpace(k))
			if k == "" {
				continue
			}
			if v == "" || strings.Contains(v, "***") {
				continue
			}
			merged[k] = v
		}
		cfg.HubPlugins[i].Config = merged
		found = true
		break
	}
	if !found {
		writeErr(w, http.StatusNotFound, "没有这个插件")
		return
	}
	if _, err := s.applyConfig(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handlePluginToggle 停用或启用一个插件。停用只改一个字段，不动它的目录与参数。
func (s *Server) handlePluginToggle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Disabled bool `json:"disabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	found := false
	for i := range cfg.HubPlugins {
		if cfg.HubPlugins[i].ID == id {
			cfg.HubPlugins[i].Disabled = body.Disabled
			found = true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "没有这个插件")
		return
	}
	if _, err := s.applyConfig(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handlePluginOp 把一次自定义动作转给它所属的插件执行。
//
// 平台只做四件事：认出是哪个插件、确认它加载着、确认它声明过这个动作、
// 把参数原样转过去。动作的含义与成败判定归插件——平台不认识 bulk，也不该认识，
// 否则每加一种插件能力都要改一次平台。
//
// 归属也在这里定：请求只能发给路径里的那个插件，插件那边拿到的「当前来源」
// 由宿主注入成它自己，参数里写别的来源一律无效。
func (s *Server) handlePluginOp(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "请指定插件")
		return
	}
	var body map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	op, _ := body["op"].(string)
	op = strings.TrimSpace(op)
	if op == "" {
		writeErr(w, http.StatusBadRequest, "请指定 op")
		return
	}
	// 除 op 之外的全部字段原样交给插件：平台不解释它们。
	delete(body, "op")

	src, err := s.hubs.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	info, ok := s.hubSourceInfo(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个插件："+id)
		return
	}
	if !info.Loaded {
		reason := info.Error
		if reason == "" {
			reason = "插件没有加载"
		}
		writeErr(w, http.StatusConflict, reason)
		return
	}
	caller, ok := src.(hub.OpCaller)
	if !ok {
		writeErr(w, http.StatusNotImplemented, "插件 "+id+" 不接受自定义动作")
		return
	}
	// 声明什么才调什么：没声明过的动作连进程都不起，直接拒。
	if !hasCap(info.Capable, op) {
		writeErr(w, http.StatusBadRequest, "插件 "+id+" 没有声明 "+op+" 能力")
		return
	}
	// 插件自己还有一层超时（清单里的 timeout_sec）；这里多给一些余量：
	// 批量提交要逐个走宿主调用，文件多时比一次检索慢得多。
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	res, err := caller.CallOp(ctx, op, body)
	if err != nil {
		if errors.Is(err, hub.ErrUnsupported) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": res.Payload()})
}

// hubSourceInfo 按 id 取来源描述：加载状态与能力清单都从这一份读，
// 不另外维护一份「谁能做什么」，免得两处说法打架。
func (s *Server) hubSourceInfo(id string) (hub.SourceInfo, bool) {
	for _, it := range s.hubs.List() {
		if it.ID == id {
			return it, true
		}
	}
	return hub.SourceInfo{}, false
}

// hasCap 判断插件是否声明了某个能力。
func hasCap(caps []string, op string) bool {
	// 与插件侧的 normalizeCap 对齐：大小写与首尾空白都不该影响「声明过没有」，
	// 否则插件写 " Bulk" 会在自己那边放行、在平台这边被拒。
	want := strings.ToLower(strings.TrimSpace(op))
	for _, c := range caps {
		if strings.ToLower(strings.TrimSpace(c)) == want {
			return true
		}
	}
	return false
}

// isSecretField 判断某个配置项是不是凭据。按名字识别，不要求插件作者额外声明。
func isSecretField(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"token", "key", "secret", "password", "passwd", "credential"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// maskSecret 只露末四位：够用户确认「填的是哪把钥匙」，不足以泄露它。
func maskSecret(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}
