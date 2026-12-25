package hub

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
)

// Host 是「插件调用平台」的那一侧。
//
// 插件不能直接碰磁盘、下载队列和配置：它只能按 hostMethods 这张白名单提请求，
// 由 Host 在这里替它办。这样几条约束才有地方落实——来源只能是插件自己、
// 落盘路径只能在下目录内、任务只能查自己发起的、日志里的令牌要打码。
//
// 一个 Host 只服务一个插件，所以它自己就是「当前插件」的上下文，不需要插件在
// 参数里自报身份（报了也不认）。
type Host struct {
	dl   *Downloads
	spec PluginSpec
	// src 是「当前插件」本身，注入给下载队列取直链用。
	// 由 PluginSource 构造时通过 SetHost 反向绑定，避免 hub 里为了拿来源再绕一层。
	src Source

	logger *log.Logger

	mu     sync.Mutex
	notify []time.Time
}

// notifyWindow 是 notify 的频率窗口与配额：每插件每分钟 10 条。
const (
	notifyWindow = time.Minute
	notifyQuota  = 10
)

// NewHost 创建一个只属于 spec 这个插件的宿主通道。
func NewHost(dl *Downloads, spec PluginSpec) *Host {
	return &Host{dl: dl, spec: spec, logger: log.Default()}
}

// SetLogger 换掉日志去向（测试里用来抓日志）。传 nil 退回标准日志。
func (h *Host) SetLogger(l *log.Logger) {
	if l == nil {
		l = log.Default()
	}
	h.logger = l
}

// bind 由 PluginSource 调用：把自己交给宿主，download.enqueue 才有来源可用。
func (h *Host) bind(src Source) { h.src = src }

// PluginID 是这条通道的归属插件。
func (h *Host) PluginID() string { return h.spec.ID }

// Handle 执行一次插件请求。返回结构化结果或固定码的错误，永不返回裸 error：
// 插件侧只认 JSON，多一种失败形状就多一处要猜的地方。
func (h *Host) Handle(ctx context.Context, method string, params json.RawMessage) (any, *HostError) {
	method = strings.TrimSpace(method)
	if !KnownHostMethod(method) {
		return nil, NewHostError(CodeUnsupported, "平台不支持这个宿主能力：%s", method)
	}
	switch method {
	case MethodDownloadEnqueue:
		return h.enqueue(params)
	case MethodDownloadStatus:
		return h.status(params)
	case MethodDownloadList:
		return h.list()
	case MethodDownloadCancel:
		return h.cancel(params)
	case MethodLogWrite:
		return h.logWrite(params)
	case MethodNotify:
		return h.notifyUser(params)
	case MethodProgressReport:
		return h.progress(params)
	case MethodConfigGet:
		return h.configGet()
	case MethodSecretGet:
		return h.secretGet(params)
	}
	// 白名单与分支不同步是平台自己的 bug，不能装作是插件参数错。
	return nil, NewHostError(CodeInternal, "宿主能力 %s 没有实现", method)
}

func (h *Host) enqueue(params json.RawMessage) (any, *HostError) {
	var p EnqueueParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	p.Repo = strings.Trim(strings.TrimSpace(p.Repo), "/")
	p.File = strings.TrimSpace(p.File)
	if p.Repo == "" || p.File == "" {
		return nil, NewHostError(CodeBadParams, "repo 和 file 不能为空")
	}
	if h.dl == nil {
		return nil, NewHostError(CodeInternal, "平台的下载队列不可用")
	}
	if h.src == nil {
		return nil, NewHostError(CodeInternal, "宿主没有拿到插件来源，无法下载")
	}
	dest, herr := h.resolveDest(p)
	if herr != nil {
		return nil, herr
	}
	job, err := h.dl.Enqueue(DownloadRequest{
		Source: h.src,
		Repo:   p.Repo,
		File:   p.File,
		Dest:   dest,
		Size:   p.Size,
		SHA256: p.SHA256,
	})
	if err != nil {
		// 队列本身的拒绝是参数或配置问题，不是上游故障，别让插件去重试。
		return nil, NewHostError(CodeBadParams, "%s", err.Error())
	}
	return EnqueueResult{ID: job.ID}, nil
}

// resolveDest 把插件给的相对路径落到下载目录里。
//
// 这一步是必须的：dest 来自插件，写个 ../.. 就能把文件放到模型目录外面，
// 而 USE 只认模型目录，放到别处的模型等于白下；更糟的是能覆盖任意文件。
func (h *Host) resolveDest(p EnqueueParams) (string, *HostError) {
	root := strings.TrimSpace(h.dl.RootDir())
	if root == "" {
		return "", NewHostError(CodeInternal, "平台还没有配置下载目录")
	}
	rel := strings.TrimSpace(p.Dest)
	if rel == "" {
		rel = defaultDest(p.Repo, p.File)
	}
	rel = filepath.ToSlash(rel)
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || hasParentSegment(rel) {
		return "", NewHostError(CodeBadParams, "dest 必须是下载目录内的相对路径，不能是绝对路径也不能含 ..")
	}
	// 冒号在 Windows 上不是合法文件名字符，而 "C:x" 这种盘符相对写法会被
	// 当成 NTFS 的备用数据流写进同名文件里；直接拒掉，别让 dest 有第二种解释。
	if strings.Contains(rel, ":") {
		return "", NewHostError(CodeBadParams, "dest 不能含冒号（盘符、备用数据流都不认）")
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if !pathutil.IsStrictlyUnder(abs, root) {
		return "", NewHostError(CodeBadParams, "dest 跳出了下载目录：%s", rel)
	}
	return abs, nil
}

// hasParentSegment 判断相对路径里有没有 .. 段。
//
// 不能只找 ".." 子串：文件名里带两个点（v1..2.gguf）是合法的，而 a/../b 不是。
func hasParentSegment(rel string) bool {
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return rel == ".."
}

// defaultDest 是没给 dest 时的约定：仓库名把 / 换成 -，再接文件名。
// 例如 a/b + x.gguf → a-b/x.gguf，和界面发起的下载落在同一个位置。
func defaultDest(repo, file string) string {
	name := filepath.Base(filepath.FromSlash(strings.TrimSpace(file)))
	return strings.ReplaceAll(strings.Trim(repo, "/"), "/", "-") + "/" + name
}

func (h *Host) status(params json.RawMessage) (any, *HostError) {
	var p JobIDParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	job, herr := h.ownJob(p.ID)
	if herr != nil {
		return nil, herr
	}
	return job, nil
}

func (h *Host) list() (any, *HostError) {
	if h.dl == nil {
		return JobListResult{Jobs: []Job{}}, nil
	}
	all := h.dl.List()
	mine := make([]Job, 0, len(all))
	for _, j := range all {
		if j.Source == h.spec.ID {
			mine = append(mine, j)
		}
	}
	return JobListResult{Jobs: mine}, nil
}

func (h *Host) cancel(params json.RawMessage) (any, *HostError) {
	var p JobIDParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if _, herr := h.ownJob(p.ID); herr != nil {
		return nil, herr
	}
	if err := h.dl.Cancel(p.ID); err != nil {
		return nil, NewHostError(CodeNotFound, "%s", err.Error())
	}
	return map[string]any{}, nil
}

// ownJob 取一条任务，并确认它确实是这个插件发起的。
// 别家插件的任务对这里不可见：既不该看到别人的下载内容，也不该能取消它。
func (h *Host) ownJob(id string) (Job, *HostError) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Job{}, NewHostError(CodeBadParams, "缺少任务 id")
	}
	job, ok := h.dl.Get(id)
	if !ok || job.Source != h.spec.ID {
		return Job{}, NewHostError(CodeNotFound, "没有这个下载任务：%s", id)
	}
	return job, nil
}

func (h *Host) logWrite(params json.RawMessage) (any, *HostError) {
	var p LogParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	msg := strings.TrimSpace(p.Msg)
	if msg == "" {
		return nil, NewHostError(CodeBadParams, "msg 不能为空")
	}
	h.logf("%s %s%s", logLevel(p.Level), msg, formatFields(p.Fields))
	return map[string]any{}, nil
}

func (h *Host) notifyUser(params json.RawMessage) (any, *HostError) {
	var p NotifyParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(p.Text)
	if text == "" {
		return nil, NewHostError(CodeBadParams, "text 不能为空")
	}
	if wait, ok := h.takeNotifySlot(); !ok {
		// 插件在循环里刷通知会让日志和界面一起失控，这里直接按频率限制拒掉。
		e := NewHostError(CodeRateLimited, "通知太频繁，每分钟最多 %d 条", notifyQuota)
		e.Retry = true
		e.RetryAfter = int(wait.Seconds()) + 1
		return nil, e
	}
	h.logf("%s 通知 %s", logLevel(p.Level), text)
	return map[string]any{}, nil
}

// takeNotifySlot 记一次通知；窗口满了返回「还要等多久」。
func (h *Host) takeNotifySlot() (time.Duration, bool) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	keep := h.notify[:0]
	for _, t := range h.notify {
		if now.Sub(t) < notifyWindow {
			keep = append(keep, t)
		}
	}
	h.notify = keep
	if len(h.notify) >= notifyQuota {
		return notifyWindow - now.Sub(h.notify[0]), false
	}
	h.notify = append(h.notify, now)
	return 0, true
}

func (h *Host) progress(params json.RawMessage) (any, *HostError) {
	var p ProgressParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	phase := strings.TrimSpace(p.Phase)
	if phase == "" {
		phase = "working"
	}
	if p.Total > 0 {
		h.logf("进度 %s %d/%d", phase, p.Done, p.Total)
	} else {
		h.logf("进度 %s %d", phase, p.Done)
	}
	return map[string]any{}, nil
}

// configGet 只给这个插件自己的配置项，读不到别家的。
func (h *Host) configGet() (any, *HostError) {
	out := make(map[string]string, len(h.spec.Config))
	for k, v := range h.spec.Config {
		out[k] = v
	}
	return out, nil
}

// secretGet 只回这个插件的令牌。令牌就是插件自己的配置项，
// 没在清单里声明过的键一律 NOT_FOUND，不给「撞库」的机会。
func (h *Host) secretGet(params json.RawMessage) (any, *HostError) {
	var p SecretParams
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	key := strings.ToLower(strings.TrimSpace(p.Key))
	if key == "" {
		return nil, NewHostError(CodeBadParams, "key 不能为空")
	}
	if val, ok := lookupConfig(h.spec.Config, key); ok {
		return SecretResult{Value: val}, nil
	}
	if key == "token" && h.spec.Token != "" {
		return SecretResult{Value: h.spec.Token}, nil
	}
	return nil, NewHostError(CodeNotFound, "插件没有声明 %q 这个配置项", key)
}

// lookupConfig 先按原样查，再按不分大小写兜一次底。
//
// 清单里的键名会被归一成小写，但配置文件是可以手改的：老配置里写 "Token"
// 不该因此让 secret.get 查不到自己那把钥匙。
func lookupConfig(cfg map[string]string, key string) (string, bool) {
	if v, ok := cfg[key]; ok {
		return v, true
	}
	for k, v := range cfg {
		if strings.EqualFold(strings.TrimSpace(k), key) {
			return v, true
		}
	}
	return "", false
}

// logf 统一带上插件前缀，平台上能一眼看出这条日志是谁写的。
func (h *Host) logf(format string, a ...any) {
	l := h.logger
	if l == nil {
		l = log.Default()
	}
	l.Printf("[hub plugin %s] "+format, append([]any{h.spec.ID}, a...)...)
}

// decodeParams 把 params 解成具体结构。空 params 表示「这个能力不需要参数」。
func decodeParams(raw json.RawMessage, out any) *HostError {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return NewHostError(CodeBadParams, "params 不是合法的 %T：%v", out, err)
	}
	return nil
}

// logLevel 收敛日志级别：插件写什么都行，落日志时只留四个。
func logLevel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return "DEBUG"
	case "warn", "warning":
		return "WARN"
	case "error", "err", "fatal":
		return "ERROR"
	}
	return "INFO"
}

// formatFields 把结构化字段拼成 k=v，令牌类的值先打码。
func formatFields(fields map[string]any) string {
	if len(fields) == 0 {
		return ""
	}
	var b strings.Builder
	for k, v := range fields {
		b.WriteString(" ")
		b.WriteString(k)
		b.WriteString("=")
		if isSecretName(k) {
			b.WriteString(maskValue(toString(v)))
			continue
		}
		b.WriteString(toString(v))
	}
	return b.String()
}

// isSecretName 按名字判断字段是不是凭据：插件随手写 fields 也不会把令牌打进日志。
//
// 先拆段再比，而不是找子串：找子串会把 monkey、keyword 这类普通词也打码，
// 看着像在保护什么，其实是把有用的日志糊掉了。驼峰（accessToken）先拆开再比。
func isSecretName(k string) bool {
	for _, seg := range secretSegments(k) {
		switch seg {
		case "token", "key", "apikey", "secret", "password", "passwd", "credential", "auth":
			return true
		}
	}
	return false
}

// secretSegments 把字段名拆成小写段：分隔符与驼峰都算断点。
func secretSegments(k string) []string {
	var b strings.Builder
	for i := 0; i < len(k); i++ {
		c := k[i]
		if i > 0 && c >= 'A' && c <= 'Z' {
			prev := k[i-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') {
				b.WriteByte('_')
			}
		}
		b.WriteByte(c)
	}
	return strings.FieldsFunc(strings.ToLower(b.String()), func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == ' '
	})
}

// maskValue 只露末四位，够确认「是哪把钥匙」，不足以泄露它。
func maskValue(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		// JSON 数字统一是 float64；整数就别打成 1.000000。
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}