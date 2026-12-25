package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// 外部插件协议：一次调用起一个进程，stdin 写一行 JSON 请求，stdout 读一行 JSON 响应，
// 进程退出即结束。协议文档见 docs/hub-plugins.md。
//
// 选子进程而不是进程内加载，是为了让插件和 USE 之间没有编译期耦合：
// 插件可以用任何语言写、单独发版、崩溃也带不崩平台，离线环境同样能跑。
//
// v2 起两边都是流式：插件可以往 stdout 打若干「宿主调用帧」（带 host 字段），
// 平台办完把结果写回它的 stdin；不带 host 的那一行才是最终响应。
// 老插件一行请求一行响应、从不打 host 帧，行为完全不变。
// 请求里的协议版本号仍是 1：能打 host 帧是插件自己的选择，不是版本切换。
const pluginProtocol = 1

// PluginSpec 是一个外部来源的全部配置，来自 config.HubPlugins。
type PluginSpec struct {
	ID      string
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	// Config 是插件自己在 plugin.json 里声明的配置项的值。
	Config     map[string]string
	Token      string
	TimeoutSec int
	// Kind / Container / UIMode 来自包里的清单，随来源描述一起交给界面：
	// 界面据此决定这个来源归哪个容器、要不要渲染。
	Kind      string
	Container string
	UIMode    string
	// Contributes 是清单里声明的插槽，原样交给界面；过滤在清单解析时已经做完。
	Contributes []Contribution
	// View 表示插件包里带了 view/view.js：容器页面会把结果交给它画。
	View bool
}

// pluginReq 是写给插件的请求。
type pluginReq struct {
	V     int    `json:"v"`
	Op    string `json:"op"`
	Query string `json:"query,omitempty"`
	Page  int    `json:"page,omitempty"`
	Size  int    `json:"size,omitempty"`
	Repo  string `json:"repo,omitempty"`
	File  string `json:"file,omitempty"`
	Owner string `json:"owner,omitempty"`
	// Args 是插件自己定义的动作的参数，平台不认识它的含义，只负责转发。
	Args map[string]any `json:"args,omitempty"`
}

// pluginResp 是插件返回的响应。只有实际用到的字段会有值。
type pluginResp struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Offline bool   `json:"offline,omitempty"`

	// describe
	Name         string   `json:"name,omitempty"`
	Version      string   `json:"version,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`

	// search
	Models []Model `json:"models,omitempty"`
	Total  int64   `json:"total,omitempty"`

	// files
	Files []File `json:"files,omitempty"`

	// resolve
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Size    int64             `json:"size,omitempty"`

	// detail / siblings / logo（可选能力）
	Detail   json.RawMessage `json:"detail,omitempty"`
	Siblings []Sibling       `json:"siblings,omitempty"`
	Logo     string          `json:"logo,omitempty"`

	// Data 是插件自定义动作的返回内容，平台不认识它，原样交给调用方。
	Data json.RawMessage `json:"data,omitempty"`
}

// OpHandler 由插件自己实现：平台转发的自定义动作（第二步的容器、第三步的批量
// 下载）交给它处理。第二个返回值表示「这个动作归我管」，false 就走默认的
// 「不支持的操作」。
//
// 放在插件侧是为了让插件不必把自己的动作塞进平台的枚举里：平台只转发，不解释。
type OpHandler interface {
	HandleOp(ctx context.Context, op string, args map[string]any) (pluginResp, bool)
}

// PluginSource 把一个外部子进程当作模型库来源。
type PluginSource struct {
	spec PluginSpec

	// host 是插件的宿主通道。为 nil 时插件打来的 host 帧一律回 UNSUPPORTED，
	// 不会静默丢掉——插件至少要能看出「平台没给这条通道」而不是一直等。
	host *Host

	// blocked 非空表示这个插件不该被加载（例如声明了本期不支持的自定义界面）。
	// 留一条来源在列表里，附带原因，用户才知道自己装的东西为什么没生效。
	blocked string

	mu           sync.Mutex
	caps         map[string]bool
	version      string
	offlineUntil time.Time
	offlineMsg   string
	loadErr      string
}

// NewPluginSource 创建插件来源，不启动进程；Probe 负责首次探测。
func NewPluginSource(spec PluginSpec) *PluginSource {
	return &PluginSource{spec: spec, caps: map[string]bool{}}
}

// SetHost 给这个插件挂上宿主通道。须在第一次调用前设置。
func (p *PluginSource) SetHost(h *Host) {
	p.host = h
	if h != nil {
		// 宿主需要「当前插件」这个来源去取下载直链，这里反手绑回去。
		h.bind(p)
	}
}

// Block 标记这个插件不加载，reason 会原样显示在插件列表里。
func (p *PluginSource) Block(reason string) {
	p.blocked = strings.TrimSpace(reason)
}

// Blocked 返回不加载的原因；空串表示没被拦。
func (p *PluginSource) Blocked() string { return p.blocked }

// ID 是配置里写的标识。
func (p *PluginSource) ID() string { return p.spec.ID }

// Name 是配置里写的展示名；插件 describe 给了名字时优先用插件的。
func (p *PluginSource) Name() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.spec.Name != "" {
		return p.spec.Name
	}
	return p.spec.ID
}

// Probe 调一次 describe，确认插件能跑、拿到它支持的能力。
// 失败不阻止其他来源工作，错误留在 Info 里让用户改配置。
func (p *PluginSource) Probe(ctx context.Context) error {
	if p.blocked != "" {
		return fmt.Errorf("插件 %s 未加载：%s", p.spec.ID, p.blocked)
	}
	resp, err := p.call(ctx, pluginReq{Op: "describe"})
	if err != nil {
		p.mu.Lock()
		p.loadErr = err.Error()
		p.mu.Unlock()
		return err
	}
	p.mu.Lock()
	p.loadErr = ""
	p.version = resp.Version
	p.caps = map[string]bool{}
	for _, c := range resp.Capabilities {
		p.caps[normalizeCap(c)] = true
	}
	p.mu.Unlock()
	return nil
}

func normalizeCap(c string) string {
	return strings.ToLower(strings.TrimSpace(c))
}

// HasCapability 按清单显式声明判断 op 是否可用，大小写与首尾空白不敏感。
// 供平台 HTTP 动作入口做调用前闸门：与来源子进程内部「空能力清单按检索放行」
// 的兼容逻辑不同，自定义 op 必须在清单里声明过，空清单一律不放行。
func HasCapability(caps []string, op string) bool {
	want := normalizeCap(op)
	if want == "" {
		return false
	}
	for _, c := range caps {
		if normalizeCap(c) == want {
			return true
		}
	}
	return false
}

// capable 判断插件是否声明了某个能力。
func (p *PluginSource) capable(op string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	// 没声明能力清单的老插件：按「至少支持检索」放行，由插件自己报 not supported。
	if len(p.caps) == 0 {
		return true
	}
	return p.caps[op]
}

// platformCaps 是平台自己认识的能力，按固定顺序报给界面。
// 其余能力（插件自定义动作，例如 bulk）统一排在后面，界面按名字决定入口。
var platformCaps = []string{"search", "files", "resolve", "detail", "siblings", "logo"}

// extraCapsLocked 是「插件声明、但平台不认识」的那些动作名（bulk 之类），排好序再交出去。
// 不排序的话同一份清单每次刷新顺序都可能变，界面的按钮位置会跟着跳。
//
// 名字带 Locked 是因为它读 p.caps：调用方必须已经持有 p.mu，
// 否则要么自己再锁一次（Info 里就是这么死锁的），要么读出半张表。
func (p *PluginSource) extraCapsLocked() []string {
	out := make([]string, 0, len(p.caps))
	for op := range p.caps {
		if isPlatformCap(op) {
			continue
		}
		out = append(out, op)
	}
	sort.Strings(out)
	return out
}

func isPlatformCap(op string) bool {
	for _, c := range platformCaps {
		if c == op {
			return true
		}
	}
	return false
}

// Info 返回给界面的描述。
func (p *PluginSource) Info() SourceInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	caps := make([]string, 0, len(p.caps))
	// 没加载起来的插件不谈能力：列一堆它现在做不了的事只会误导。
	if p.loadErr == "" && p.blocked == "" {
		for _, op := range platformCaps {
			if len(p.caps) == 0 || p.caps[op] {
				caps = append(caps, op)
			}
		}
		caps = append(caps, p.extraCapsLocked()...)
	}
	name := p.spec.Name
	if name == "" {
		name = p.spec.ID
	}
	errMsg := p.loadErr
	if p.blocked != "" {
		// 「没加载」的原因优先于「探测失败」：被拦下的插件根本没跑过。
		errMsg = p.blocked
	}
	kind := p.spec.Kind
	if kind == "" {
		kind = KindRepoSource
	}
	container := p.spec.Container
	if container == "" {
		container = DefaultContainer
	}
	uiMode := p.spec.UIMode
	if uiMode == "" {
		uiMode = UIModeDeclarative
	}
	enabled := errMsg == ""
	// 没加载起来的插件不声明插槽：不装/停了就该消失，不留空框。
	var contribs []Contribution
	if enabled {
		contribs = p.spec.Contributes
	}
	return SourceInfo{
		ID:          p.spec.ID,
		Name:        name,
		Kind:        kind,
		Container:   container,
		UIMode:      uiMode,
		Enabled:     enabled,
		Loaded:      enabled,
		Capable:     caps,
		Offline:     time.Now().Before(p.offlineUntil),
		OfflineMsg:  p.offlineMsg,
		Error:       errMsg,
		Contributes: contribs,
		View:        enabled && p.spec.View,
	}
}

// Search 调插件的 search。
func (p *PluginSource) Search(ctx context.Context, q string, size, page int) ([]Model, int64, error) {
	resp, err := p.call(ctx, pluginReq{Op: "search", Query: q, Size: size, Page: page})
	if err != nil {
		return nil, 0, err
	}
	for i := range resp.Models {
		if resp.Models[i].Family == "" && strings.Contains(resp.Models[i].ID, "/") {
			resp.Models[i].Family = RepoFamily(resp.Models[i].ID)
		}
	}
	return resp.Models, resp.Total, nil
}

// Files 调插件的 files。
func (p *PluginSource) Files(ctx context.Context, repo string) ([]File, error) {
	resp, err := p.call(ctx, pluginReq{Op: "files", Repo: repo})
	if err != nil {
		return nil, err
	}
	return resp.Files, nil
}

// Resolve 调插件的 resolve，拿下载直链。
func (p *PluginSource) Resolve(ctx context.Context, repo, file string) (Link, error) {
	resp, err := p.call(ctx, pluginReq{Op: "resolve", Repo: repo, File: file})
	if err != nil {
		return Link{}, err
	}
	if resp.URL == "" {
		return Link{}, errBadPlugin(p.spec.ID, "resolve 没有返回 url")
	}
	return Link{URL: resp.URL, Headers: resp.Headers, Size: resp.Size}, nil
}

// Offline 表示插件最近报过网络不可用。
func (p *PluginSource) Offline() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.offlineUntil)
}

// OfflineMsg 返回最近一次离线原因。
func (p *PluginSource) OfflineMsg() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.offlineMsg
}

// NoteNet 记一次网络失败，插件来源同样走 20 秒冷却。
func (p *PluginSource) NoteNet(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	p.offlineUntil = time.Now().Add(20 * time.Second)
	p.offlineMsg = shortErr(err)
	p.mu.Unlock()
}

// NoteOK 清掉冷却。
func (p *PluginSource) NoteOK() {
	p.mu.Lock()
	p.offlineUntil = time.Time{}
	p.offlineMsg = ""
	p.mu.Unlock()
}

// Detail 是可选能力，插件没实现就返回「不支持」，界面退回基础字段。
func (p *PluginSource) Detail(ctx context.Context, repo string) (*Detail, error) {
	if !p.capable("detail") {
		return nil, errCapability(p.spec.ID, "detail")
	}
	resp, err := p.call(ctx, pluginReq{Op: "detail", Repo: repo})
	if err != nil {
		return nil, err
	}
	if len(resp.Detail) == 0 {
		return nil, errBadPlugin(p.spec.ID, "detail 没有返回内容")
	}
	var d Detail
	if err := json.Unmarshal(resp.Detail, &d); err != nil {
		return nil, errBadPlugin(p.spec.ID, "detail 不是合法的详情结构："+err.Error())
	}
	if d.Repo == "" {
		d.Repo = repo
	}
	return &d, nil
}

// Siblings 是可选能力。
func (p *PluginSource) Siblings(ctx context.Context, repo string) (string, []Sibling, error) {
	if !p.capable("siblings") {
		return "", nil, errCapability(p.spec.ID, "siblings")
	}
	resp, err := p.call(ctx, pluginReq{Op: "siblings", Repo: repo})
	if err != nil {
		return "", nil, err
	}
	base := RepoFamily(repo)
	return base, resp.Siblings, nil
}

// OrgAvatar 是可选能力。
func (p *PluginSource) OrgAvatar(ctx context.Context, owner string) (string, error) {
	if !p.capable("logo") {
		return "", errCapability(p.spec.ID, "logo")
	}
	resp, err := p.call(ctx, pluginReq{Op: "logo", Owner: owner})
	if err != nil {
		return "", err
	}
	return resp.Logo, nil
}

func errCapability(id, op string) error {
	return fmt.Errorf("插件 %s：%w", id, ErrUnsupported)
}

// OpResult 是平台转发自定义动作后拿到的东西。
//
// Data 是插件自己定义的返回内容（bulk 的提交结果就是它）；插件没给 data 时，
// Raw 里留着这一次的完整响应，调用方至少还能看到插件写了什么。
type OpResult struct {
	Data json.RawMessage
	Raw  json.RawMessage
}

// Payload 取「该交给调用方的那一段」：有 data 用 data，否则退回完整响应。
func (r OpResult) Payload() json.RawMessage {
	if len(r.Data) > 0 {
		return r.Data
	}
	return r.Raw
}

// OpCaller 由能接收自定义动作的来源实现。平台只按能力名放行，不解释参数含义。
type OpCaller interface {
	CallOp(ctx context.Context, op string, args map[string]any) (OpResult, error)
}

// CallOp 调插件自己定义的一个动作。
//
// 平台不认识这些动作（第二步的容器、第三步的批量下载都靠它），只负责转发参数、
// 守住超时，并把插件返回的同一套响应结构交回来。
//
// 只放行插件在 describe 里声明过的动作：没声明就调，说明调用方在猜能力，
// 这时该立刻回 UNSUPPORTED，而不是起一个进程去问它「你会不会」。
func (p *PluginSource) CallOp(ctx context.Context, op string, args map[string]any) (OpResult, error) {
	op = strings.TrimSpace(op)
	if op == "" {
		return OpResult{}, fmt.Errorf("插件 %s：动作名不能为空", p.spec.ID)
	}
	if !p.capable(op) {
		return OpResult{}, fmt.Errorf("插件 %s：%w（没有声明 %s）", p.spec.ID, ErrUnsupported, op)
	}
	resp, err := p.call(ctx, pluginReq{Op: op, Args: args})
	if err != nil {
		return OpResult{}, err
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return OpResult{}, errBadPlugin(p.spec.ID, "响应不能序列化："+err.Error())
	}
	return OpResult{Data: resp.Data, Raw: raw}, nil
}

// maxPluginLine 是单行输出的上限：插件失控打一整行几百兆也不会把内存吃光。
const (
	maxPluginLine   = 16 << 20
	maxPluginOutput = 64 << 20
)

// isFinalResponse 判断这一行是不是最终响应。
//
// 判据是「带 ok 字段」而不是「是合法 JSON」：插件把日志打成 JSON
// （{"level":"info",...}）很常见，按后者判会把日志当成结果，用户看到的就成了
// 一个莫名其妙的「未知原因」。
//
// 只有 error 没有 ok 的老写法也认，但要额外排除带日志特征键（level/time/ts/msg）
// 的行——否则一条 {"level":"info","error":"retry 42"} 的日志会被当成失败响应。
func isFinalResponse(line string) bool {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return false
	}
	if _, ok := probe["ok"]; ok {
		return true
	}
	if _, hasErr := probe["error"]; !hasErr {
		return false
	}
	for _, logKey := range []string{"level", "time", "ts", "msg"} {
		if _, isLog := probe[logKey]; isLog {
			return false
		}
	}
	return true
}

// call 起一次插件进程，写一行请求，边读边处理宿主调用帧，直到拿到最终响应。
//
// 整次调用（含它发起的全部宿主调用）共用一个 deadline：插件反复调宿主
// 不能把时间续下去，否则一个卡住的插件能把请求挂到天荒地老。
func (p *PluginSource) call(ctx context.Context, req pluginReq) (*pluginResp, error) {
	if p.blocked != "" {
		return nil, fmt.Errorf("插件 %s 未加载：%s", p.spec.ID, p.blocked)
	}
	cmdName := strings.TrimSpace(p.spec.Command)
	if cmdName == "" {
		return nil, fmt.Errorf("插件 %s 没有配置 command", p.spec.ID)
	}
	req.V = pluginProtocol
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	timeout := time.Duration(p.spec.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, cmdName, p.spec.Args...)
	errb := &cappedBuffer{limit: 64 << 10}
	cmd.Stderr = errb
	cmd.Env = append(os.Environ(), p.envPairs()...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("插件 %s 无法建立输入管道：%v", p.spec.ID, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("插件 %s 无法建立输出管道：%v", p.spec.ID, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("插件 %s 无法启动：%v（请检查 command 与路径）", p.spec.ID, err)
	}

	// 进程必须回收：中途 return 也要把它收掉，否则每次失败都留一个僵尸。
	var waitErr error
	waited := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(waited)
	}()
	defer func() {
		// 先关 stdin 告诉插件「不会再有请求了」，正常退出就等它自己走。
		_ = stdin.Close()
		select {
		case <-waited:
		case <-time.After(2 * time.Second):
			// 不理会 EOF 的插件不能把整个请求拖死，直接杀掉再收尸。
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waited
		}
	}()

	// 请求写不进去不一定是我们的问题：插件可能启动就崩了，管道早断。
	// 这里不判死，接着读它的输出，错误信息才会落到「异常退出 + stderr」上。
	_, _ = stdin.Write(payload)

	reader := bufio.NewReaderSize(stdout, 64<<10)
	var lastBad string
	// 整个调用读到的输出总量也要有上限：单行限长挡不住「一行一行的狂打」。
	var readTotal int
	for {
		line, rerr := readPluginLine(reader)
		if line != "" {
			readTotal += len(line)
			if readTotal > maxPluginOutput {
				return nil, fmt.Errorf("插件 %s 输出超过 %d MB，已中止本次调用", p.spec.ID, maxPluginOutput>>20)
			}
			if frame, ok := parseHostFrame(line); ok {
				reply := p.serveHostCall(cctx, frame)
				if werr := writePluginLine(stdin, reply); werr != nil {
					return nil, fmt.Errorf("插件 %s 的宿主调用回写失败：%v", p.spec.ID, werr)
				}
				continue
			}
			if !isFinalResponse(line) {
				// 插件在结果前面打日志是常态（哪怕那一行是 JSON）：记下来，继续等。
				lastBad = line
				continue
			}
			var resp pluginResp
			if err := json.Unmarshal([]byte(line), &resp); err != nil {
				lastBad = line
				continue
			}
			// 拿到最终响应，本次调用到此为止。
			return p.accept(&resp)
		}
		if rerr == nil {
			continue
		}
		// 输出断了：超时、进程被杀、或者插件压根没给结果，要分开说。
		if cctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("插件 %s 超时（%d 秒没有响应）", p.spec.ID, int(timeout/time.Second))
		}
		// 只有进程真的被回收之后，waitErr 与 stderr 才归我们独占读：早读会撞上
		// exec 内部还在拷 stderr 的协程。
		exited := false
		select {
		case <-waited:
			exited = true
		case <-time.After(200 * time.Millisecond):
		}
		switch {
		case lastBad != "":
			return nil, fmt.Errorf("插件 %s 输出的不是合法 JSON：%s", p.spec.ID, clip(lastBad, 200))
		case !exited:
			return nil, fmt.Errorf("插件 %s 提前关闭了输出，没有给出结果", p.spec.ID)
		case waitErr != nil:
			if errorsIsStart(waitErr) {
				return nil, fmt.Errorf("插件 %s 无法启动：%v（请检查 command 与路径）", p.spec.ID, waitErr)
			}
			msg := strings.TrimSpace(errb.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			return nil, fmt.Errorf("插件 %s 异常退出：%s", p.spec.ID, clip(msg, 500))
		}
		return nil, fmt.Errorf("插件 %s 没有输出", p.spec.ID)
	}
}

// serveHostCall 执行一帧宿主调用并把结果包成回写帧。
func (p *PluginSource) serveHostCall(ctx context.Context, f HostFrame) HostReply {
	reply := HostReply{V: HostProtocol, ID: f.ID}
	if p.host == nil {
		reply.Error = NewHostError(CodeUnsupported, "平台没有为这个插件准备宿主通道")
		return reply
	}
	result, herr := p.host.Handle(ctx, f.Host, f.Params)
	if herr != nil {
		reply.Error = herr
		return reply
	}
	reply.OK = true
	reply.Result = result
	return reply
}

// accept 处理最终响应：区分离线与普通失败，并更新来源的冷却状态。
func (p *PluginSource) accept(resp *pluginResp) (*pluginResp, error) {
	if !resp.OK {
		if resp.Offline {
			p.NoteNet(fmt.Errorf("%s", resp.Error))
			msg := resp.Error
			if msg == "" {
				msg = "来源报告离线"
			}
			return nil, fmt.Errorf("%w（%s）", ErrOffline, msg)
		}
		p.NoteOK()
		msg := resp.Error
		if msg == "" {
			msg = "未知原因"
		}
		return nil, errBadPlugin(p.spec.ID, msg)
	}
	p.NoteOK()
	return resp, nil
}

// readPluginLine 读一行并限长；返回的字符串已去掉行尾换行。
func readPluginLine(r *bufio.Reader) (string, error) {
	var buf bytes.Buffer
	for {
		chunk, err := r.ReadSlice('\n')
		if buf.Len()+len(chunk) > maxPluginLine {
			return "", fmt.Errorf("单行输出超过 %d MB", maxPluginLine>>20)
		}
		buf.Write(chunk)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return strings.TrimSpace(buf.String()), err
		}
		return strings.TrimSpace(buf.String()), nil
	}
}

// parseHostFrame 判断这一行是不是宿主调用帧。
//
// 判据只有一条：带非空 host 字段。老插件没有这个字段，所以永远走最终响应那条路。
func parseHostFrame(line string) (HostFrame, bool) {
	var probe struct {
		V      int             `json:"v"`
		ID     string          `json:"id"`
		Host   string          `json:"host"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return HostFrame{}, false
	}
	if strings.TrimSpace(probe.Host) == "" {
		return HostFrame{}, false
	}
	return HostFrame{V: probe.V, ID: probe.ID, Host: probe.Host, Params: probe.Params}, true
}

// writePluginLine 往插件 stdin 写一行 JSON。
func writePluginLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// envPairs 把配置里的环境变量与插件配置帧平。
//
// 约定的三个出口：
//   - 每个配置项一份 HUB_CFG_<KEY>（KEY 大写），插件读环境变量即可，不必解 JSON；
//   - 完整一份 HUB_CONFIG（JSON），有嵌套或需要整体处理的插件用这个；
//   - token 项另给一份 HUB_TOKEN，它是各家社区最普遍的一个参数。
func (p *PluginSource) envPairs() []string {
	out := make([]string, 0, len(p.spec.Env)+len(p.spec.Config)+2)
	for k, v := range p.spec.Env {
		if strings.TrimSpace(k) == "" {
			continue
		}
		out = append(out, k+"="+v)
	}
	for k, v := range p.spec.Config {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		out = append(out, "HUB_CFG_"+strings.ToUpper(k)+"="+v)
	}
	if len(p.spec.Config) > 0 {
		if b, err := json.Marshal(p.spec.Config); err == nil {
			out = append(out, "HUB_CONFIG="+string(b))
		}
	}
	tok := p.spec.Token
	if tok == "" {
		tok = p.spec.Config["token"]
	}
	if tok != "" {
		out = append(out, "HUB_TOKEN="+tok)
	}
	return out
}

// errorsIsStart 判断是不是「命令根本起不来」。
func errorsIsStart(err error) bool {
	var ee *exec.Error
	if errors.As(err, &ee) {
		return true
	}
	var pe *os.PathError
	return errors.As(err, &pe)
}

// clip 截断过长的提示，避免把整段 stderr 塞进界面。
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// cappedBuffer 是带上限的缓冲区：插件失控狂输出也不会把内存吃光。
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	left := c.limit - c.buf.Len()
	if left <= 0 {
		return len(p), nil
	}
	if len(p) > left {
		c.buf.Write(p[:left])
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) String() string { return c.buf.String() }
