// Package engine 管理 llama-server 运行时：探测可执行文件、启动与回收实例、
// 按可用显存推荐加载参数。
package engine

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"unionstudio-plugin/plugins/use-engine/internal/model"
)

// 实例状态。
const (
	StateStarting = "starting"
	StateReady    = "ready"
	StateStopping = "stopping"
	StateStopped  = "stopped"
	StateCrashed  = "crashed"
)

// LoadRequest 是一次加载请求。参数部分平铺进 JSON，前端一次提交全部字段。
type LoadRequest struct {
	ModelPath string `json:"model_path"`
	Port      int    `json:"port"`
	Persist   bool   `json:"persist"` // 是否把这组参数记到模型名下
	// Use/Preset 让服务端自己挑参数：use=quick 表示用已保存的默认套（没有就用
	// 本机推荐），preset=名字 表示用那套命名预设。两者都空时才用下面平铺的字段。
	Use    string `json:"use"`
	Preset string `json:"preset"`
	// RuntimePath 指定这次用它来跑，空表示用默认运行时。
	// 只认调用方已经校验过的那份，engine 不再自己去扫目录。
	RuntimePath string `json:"runtime_path"`
	// Runtime 是 RuntimePath 解析后的结果，由服务层校验授权、探测可用后填进来；
	// 不走 JSON，避免客户端塞一个任意路径就能执行。
	Runtime Runtime `json:"-"`
	Params          // 加载参数（上下文、批大小、采样、视觉投影等）
}

// Instance 是一个已加载的模型进程。
type Instance struct {
	// ID 是实例标识：第一个实例就是模型名，同模型的第二份起用 模型名:2、模型名:3。
	// 用冒号而不是 #，因为实例 ID 也会出现在 /v1/models/{id} 的路径段里。
	// /v1 的 model 字段既可以给 ID，也可以给模型名（同名多份时取最近就绪的那个）。
	ID string `json:"id"`
	// ModelName 是模型名，同名的多份实例共用它；它是 /v1 里的基础名字。
	// 它只取自模型文件名，不额外起名——模型怎么定义就怎么用。
	ModelName   string `json:"model"`
	ModelPath   string `json:"model_path"`
	Port        int    `json:"port"`
	PID         int    `json:"pid"`
	Context     int    `json:"context"`
	GPULayers   string `json:"gpu_layers"`
	Parallel    int    `json:"parallel"`
	State       string `json:"state"`
	Progress    int    `json:"progress"` // 0-100，加载中按日志锚点推进，就绪后固定 100
	Phase       string `json:"phase"`    // spawn / metadata / tensors / context / serving / ready
	StartedAt   int64  `json:"started_at"`
	ReadyAt     int64  `json:"ready_at"`
	LastError   string `json:"last_error,omitempty"`
	ExitCode    int    `json:"exit_code"`
	RuntimePath string `json:"runtime_path"`
	// RuntimeBackend / RuntimeVersion 是启动它的那份运行时的后端与版本，
	// 由 Runtime 抄一份过来：运行时列表之后可能被重新探测或替换，
	// 但这条实例记录必须一直说清楚"我是谁跑起来的"。
	RuntimeBackend string `json:"runtime_backend"`
	RuntimeVersion string `json:"runtime_version"`
	// Inflight 是当前打在这个实例上的请求数。只用来判断"能不能安全卸掉"，
	// 不参与任何容量或性能判断。
	Inflight int `json:"inflight"`
	// Draining 表示它正在为别的模型腾位：不再接新请求，等手上的请求跑完才停。
	Draining bool `json:"draining"`

	logs    *logRing
	cmd     *exec.Cmd
	exited  chan struct{}
	estLoad time.Duration // 按权重文件大小估的加载耗时，给进度曲线做时间兜底
	// removed 表示这条记录已经从管理器里摘掉了，模型名随时会被新记录复用。
	// awaitReady 靠它判断"我等的这个实例还算数吗"：不算数就安静退出，
	// 不能再去改状态、更不能按旧 PID 去杀进程（PID 可能已经被新实例拿到）。
	removed bool
}

type pendingLoad struct {
	done chan struct{}
	inst *Instance
	err  error
}

// Manager 负责运行时进程的生命周期：起、就绪判定、崩溃识别、停止。
type Manager struct {
	mu sync.Mutex
	// runtime 是默认运行时：加载请求没有单独指定时用它。
	runtime Runtime
	// instances 以实例 ID 为键。同一个模型可以有多份，各自用不同的运行时或参数。
	instances map[string]*Instance
	// loading 以「模型路径 + 参数 + 运行时」的指纹为键：完全相同的提交复用同一次加载，
	// 参数不同的同名请求则各起一份。
	loading    map[string]*pendingLoad
	max        int
	loadTimout time.Duration
	capacity   Level
	httpClient *http.Client
}

// NewManager 创建实例管理器；maxInstances 为 0 表示不限，loadTimeout 为 0 时用 240 秒。
func NewManager(rt Runtime, maxInstances int, loadTimeout time.Duration) *Manager {
	if maxInstances < 0 {
		maxInstances = 0 // 0 = 不限，能起几个由显存说话
	}
	if loadTimeout <= 0 {
		loadTimeout = 240 * time.Second
	}
	return &Manager{
		runtime:    rt,
		instances:  map[string]*Instance{},
		loading:    map[string]*pendingLoad{},
		max:        maxInstances,
		loadTimout: loadTimeout,
		capacity:   LevelLoose,
		httpClient: &http.Client{Timeout: 2 * time.Second},
	}
}

// SetCapacityLevel 设置显存预留档位，之后每次加载都按它算预算。
func (m *Manager) SetCapacityLevel(l Level) {
	m.mu.Lock()
	m.capacity = l
	m.mu.Unlock()
}

// CapacityLevel 返回当前档位。
func (m *Manager) CapacityLevel() Level {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.capacity
}

// SetRuntime 切换运行时；已加载的实例继续用它启动时的可执行文件。
func (m *Manager) SetRuntime(rt Runtime) {
	m.mu.Lock()
	m.runtime = rt
	m.mu.Unlock()
}

// Runtime 返回当前选定的运行时。
func (m *Manager) Runtime() Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runtime
}

// SetLimits 在运行中调整并发上限与加载超时；非正数表示保持原值。
func (m *Manager) SetLimits(max int, loadTimeout time.Duration) {
	m.mu.Lock()
	if max >= 0 {
		m.max = max // 0 表示不限
	}
	if loadTimeout > 0 {
		m.loadTimout = loadTimeout
	}
	m.mu.Unlock()
}

// List 返回实例快照，按启动时间排序。
func (m *Manager) List() []*Instance {
	m.mu.Lock()
	out := make([]*Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, inst)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}

// Snapshot 返回实例的值拷贝，供 HTTP 层序列化，避免与后台协程读写同一份结构。
func (m *Manager) Snapshot() []Instance {
	m.mu.Lock()
	out := make([]Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, *inst)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}

// Get 返回实例指针，不存在时返回 nil。key 可以是实例 ID，也可以是模型名。
func (m *Manager) Get(key string) *Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resolveLocked(key)
}

// SnapshotOne 返回单个实例的值拷贝（不存在时 ok=false）。
func (m *Manager) SnapshotOne(key string) (Instance, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.resolveLocked(key)
	if inst == nil {
		return Instance{}, false
	}
	return *inst, true
}

// SnapshotsByModel 返回某个模型名下的全部实例，按启动时间排序。
func (m *Manager) SnapshotsByModel(model string) []Instance {
	m.mu.Lock()
	out := make([]Instance, 0, 2)
	for _, inst := range m.instances {
		if strings.EqualFold(inst.ModelName, model) {
			out = append(out, *inst)
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}

// resolveLocked 按实例 ID 或模型名找一条记录；同名多用时取最近启动的那份。
// 调用方必须持有 m.mu。
func (m *Manager) resolveLocked(key string) *Instance {
	if key == "" {
		return nil
	}
	if inst, ok := m.instances[key]; ok {
		return inst
	}
	var best *Instance
	for id, inst := range m.instances {
		if strings.EqualFold(id, key) {
			return inst
		}
		if strings.EqualFold(inst.ModelName, key) {
			if best == nil || inst.StartedAt > best.StartedAt {
				best = inst
			}
		}
	}
	return best
}

// currentLocked 判断 inst 是否还是管理器里正在用的那条记录。
// 卸载后同一 ID 重建会让 map 指向新记录，此时旧记录"不算数"了。
// 调用方必须持有 m.mu。
func (m *Manager) currentLocked(inst *Instance) bool {
	cur, ok := m.instances[inst.ID]
	return ok && cur == inst && !inst.removed
}

// waitModelFree 在同一个模型正被卸载时先等一会儿。
//
// "卸载 → 改个上下文重开"是很常见的操作，卸载要杀进程、收尸，中间有几百毫秒
// 到几秒的空窗。这段空窗里直接把新请求回成"已被占用"，用户会以为程序
// 没听见他点的卸载。这里只对 stopping 等，真正在跑的实例照旧立刻报占用。
// 同名可能有几份，任何一份在收尾都要等它退干净。
func (m *Manager) waitModelFree(name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		m.mu.Lock()
		var busy *Instance
		for _, cur := range m.instances {
			if cur.removed || !strings.EqualFold(cur.ModelName, name) {
				continue
			}
			if cur.State == StateStopped || cur.State == StateCrashed {
				continue
			}
			busy = cur
			break
		}
		if busy == nil {
			m.mu.Unlock()
			return nil
		}
		stopping := busy.State == StateStopping
		port := busy.Port
		m.mu.Unlock()
		if !stopping {
			return nil // 是真的占着，交给后面的检查按原话报错
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("模型 %q 正在卸载（端口 %d），进程还没退干净，稍后再试", name, port)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nextIDLocked 给新实例分配一个没被占用的 ID：第一个用模型名本身，之后是 名字#2、名字#3。
func (m *Manager) nextIDLocked(name string) string {
	if _, ok := m.instances[name]; !ok {
		return name
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s:%d", name, i)
		if _, ok := m.instances[id]; !ok {
			return id
		}
	}
}

// loadFingerprint 把「模型 + 参数 + 运行时」压成一个键：完全一样的提交共用一次加载，
// 改了参数或换了运行时就是另一次加载，可以并存。
func loadFingerprint(path string, p Params, runtimePath string) string {
	raw, _ := json.Marshal(p)
	sum := sha1.Sum(append([]byte(path+"|"+runtimePath+"|"), raw...))
	return hex.EncodeToString(sum[:])
}

// Load 启动一个模型实例。同一个模型文件同时只会被加载一次，
// 并发的同模型请求会等同一个结果。
func (m *Manager) Load(req LoadRequest) (*Instance, error) {
	if strings.TrimSpace(req.ModelPath) == "" {
		return nil, errors.New("模型路径不能为空")
	}
	abs, err := filepath.Abs(req.ModelPath)
	if err != nil {
		return nil, fmt.Errorf("模型路径非法: %w", err)
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("模型文件不存在: %s", abs)
	}
	if p, perr := req.Params.Normalize(abs); perr != nil {
		return nil, perr
	} else {
		req.Params = p
	}
	// 模型名只取自文件名：同一个模型不该有两个名字，客户端拿到的 id
	// 必须和 /v1 请求里的 model 完全一致。
	name := modelIDFromPath(abs)
	if name == "" {
		return nil, errors.New("模型文件名不能为空")
	}

	// 容量规划：按当前可用显存估一次能不能全量放下，放不下就缩上下文、
	// 再放不下才减层。这里只改"这次实际用的参数"，不拒绝加载——宽松策略，
	// 能跑起来比直接报错有用。用户手填的层数不会被改动。
	blocks := 0
	if meta, mErr := model.ParseFile(abs); mErr == nil {
		blocks = meta.BlockCount
		// 调用方没指定上下文时用模型自己的训练上下文。-c 0 虽然能让
		// llama 自己决定，但实例上就报不出真实值，前端只能显示"上下文 0"。
		if req.Params.Context <= 0 && meta.ContextSize > 0 {
			req.Params.Context = meta.ContextSize
		}
	}
	if req.Params.Context <= 0 {
		req.Params.Context = 4096
	}
	fit := PlanFit(st.Size(), blocks, req.Params.Context, ProbeHardware(), req.Params.GPULayers, m.CapacityLevel())
	if fit.Degraded {
		req.Params.GPULayers = fit.GPULayers
		req.Params.Context = fit.Context
	}

	// 同一个模型正在卸载时先等它退干净，别把"正在关"当成"已占用"。
	if err := m.waitModelFree(name, 10*time.Second); err != nil {
		return nil, err
	}

	// 运行时先定下来再算指纹：请求点名了就用它，否则用默认。
	// 同一份模型换不同后端加载算两次不同的加载，可以各起一份。
	rt := req.Runtime

	m.mu.Lock()
	if !rt.OK {
		rt = m.runtime
	}
	fp := loadFingerprint(abs, req.Params, rt.Path)
	if node, ok := m.loading[fp]; ok {
		// 完全相同的加载正在进行：等它，避免重复起进程抢显存。
		m.mu.Unlock()
		<-node.done
		if node.err != nil {
			return nil, node.err
		}
		if node.inst == nil {
			return nil, errors.New("加载失败")
		}
		return node.inst, nil
	}
	// 同名不同文件不能并存：客户端拿到两个同名条目会随机挑一个，
	// 挑中的可能不是用户以为的那份。同名同文件则允许再起一份（不同参数或不同后端）。
	for _, cur := range m.instances {
		if cur.State == StateStopped || cur.State == StateCrashed || !strings.EqualFold(cur.ModelName, name) {
			continue
		}
		if !strings.EqualFold(cur.ModelPath, abs) {
			m.mu.Unlock()
			return nil, fmt.Errorf("模型名 %q 已被另一个同名文件占用：%s（实例 %s，端口 %d）。两个目录里的同名文件会被当成同一个模型，先把其中一份移出模型目录", name, cur.ModelPath, cur.ID, cur.Port)
		}
	}
	alive := 0
	for _, inst := range m.instances {
		if inst.State == StateStarting || inst.State == StateReady || inst.State == StateStopping {
			alive++
		}
	}
	if m.max > 0 && alive >= m.max {
		m.mu.Unlock()
		return nil, fmt.Errorf("已达同时驻留上限 %d，请先卸载一个模型（把上限设成 0 表示不限）", m.max)
	}
	loadTimeout := m.loadTimout
	if !rt.OK {
		m.mu.Unlock()
		return nil, errors.New("还没有可用的 llama-server 运行时，请先在设置里指定路径")
	}

	inst := &Instance{
		ID:             m.nextIDLocked(name),
		ModelName:      name,
		ModelPath:      abs,
		Context:        req.Context,
		GPULayers:      string(req.GPULayers),
		Parallel:       req.Parallel,
		State:          StateStarting,
		Progress:       6,
		Phase:          "spawn",
		StartedAt:      time.Now().Unix(),
		RuntimePath:    rt.Path,
		RuntimeBackend: rt.Backend,
		RuntimeVersion: rt.Version,
		logs:           newLogRing(800),
		exited:         make(chan struct{}),
	}
	// 粗估加载耗时：固定开销 2s + 每 GB 权重 2s。只用来画进度曲线，
	// 不参与任何判断。1B(0.64G)≈3.3s、7B(4G)≈10s、32B(18G)≈38s。
	if fi, err := os.Stat(abs); err == nil {
		gb := float64(fi.Size()) / float64(1<<30)
		inst.estLoad = 2*time.Second + time.Duration(gb*2*float64(time.Second))
	}
	m.instances[inst.ID] = inst
	p := &pendingLoad{done: make(chan struct{})}
	m.loading[fp] = p
	m.mu.Unlock()

	// 同步完成起进程，失败立刻返回，前端不用等轮询。
	if err := m.start(inst, req, rt); err != nil {
		m.mu.Lock()
		inst.State = StateCrashed
		inst.LastError = err.Error()
		delete(m.loading, fp)
		m.mu.Unlock()
		// 进程根本没起来，不会有人再 close(exited)；这里补上，
		// 否则之后 Stop/Remove 会白等满 10 秒超时。
		close(inst.exited)
		p.err = err
		close(p.done)
		return nil, err
	}

	go m.awaitReady(inst, fp, p, loadTimeout)
	fmt.Fprintf(inst.logs, "[use] 容量: %s\n", fit.Note)
	return inst, nil
}

func (m *Manager) start(inst *Instance, req LoadRequest, rt Runtime) error {
	port, err := pickPort(req.Port)
	if err != nil {
		return err
	}
	args := buildArgs(inst, req.Params, port)

	cmd := exec.Command(rt.Path, args...)
	cmd.Dir = filepath.Dir(rt.Path)
	cmd.SysProcAttr = hideWindow()
	cmd.Stdout = inst.logs
	cmd.Stderr = inst.logs
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 llama-server 失败: %w", err)
	}
	inst.cmd = cmd
	attachToJob(cmd.Process)
	inst.Port = port
	inst.PID = cmd.Process.Pid
	fmt.Fprintf(inst.logs, "[use] 启动 pid=%d port=%d gpu_layers=%s parallel=%d\n",
		inst.PID, port, inst.GPULayers, inst.Parallel)

	go func() {
		err := cmd.Wait()
		close(inst.exited)
		m.mu.Lock()
		if inst.State != StateStopping && inst.State != StateStopped {
			inst.State = StateCrashed
			inst.ExitCode = cmd.ProcessState.ExitCode()
			if inst.LastError == "" {
				inst.LastError = exitReason(inst.ExitCode)
			}
		}
		m.mu.Unlock()
		_ = err
	}()
	return nil
}

// exitReason 把进程退出码翻成能看懂的话。Windows 上没有"信号"，
// 被任务管理器或 kill 强杀时统一报 -1，直接写成 0xFFFFFFFF 更接近用户看到的东西。
func exitReason(code int) string {
	switch code {
	case 0:
		return "进程正常退出"
	case -1, 0xFFFFFFFF:
		// Windows 把 ExitProcess(-1) 和"被强杀"都报成 0xFFFFFFFF，
		// 分不出来，按最常见的情况写：外部结束的。
		return "进程被强制终止（0xFFFFFFFF）"
	}
	if code < 0 || code > 0x7fffffff {
		return fmt.Sprintf("进程退出（0x%X）", uint32(int32(code)))
	}
	return fmt.Sprintf("进程退出（code=%d）", code)
}

// awaitReady 轮询 /v1/models，服务能应答即认为就绪；超时则杀掉进程。
// fp 是这次加载的指纹，用来只清理属于自己的那条 loading 记录。
func (m *Manager) awaitReady(inst *Instance, fp string, p *pendingLoad, loadTimeout time.Duration) {
	defer func() {
		m.mu.Lock()
		// 只清理自己那条：卸载后立刻用同一份参数重新加载时，map 里已经换成
		// 新任务的 pendingLoad，这里无脑 delete 会把别人的等待者晾在那儿。
		if cur, ok := m.loading[fp]; ok && cur == p {
			delete(m.loading, fp)
		}
		m.mu.Unlock()
		close(p.done)
	}()

	if loadTimeout <= 0 {
		loadTimeout = 240 * time.Second
	}
	deadline := time.Now().Add(loadTimeout)
	startAt := time.Now()
	port := inst.Port
	for time.Now().Before(deadline) {
		// 记录已经被移除（用户点了卸载）或被同模型名的新记录顶掉：安静收工。
		// 进程由 Stop 负责杀；这里再按旧 PID 杀一次，PID 可能已经被新实例拿到。
		m.mu.Lock()
		alive := m.currentLocked(inst)
		m.mu.Unlock()
		if !alive {
			m.mu.Lock()
			p.err = errors.New("实例已被移除")
			m.mu.Unlock()
			return
		}
		select {
		case <-inst.exited:
			m.mu.Lock()
			p.err = errors.New(inst.LastError)
			p.inst = inst
			m.mu.Unlock()
			return
		default:
		}
		if ok := m.probeReady(port); ok {
			stillOurs := false
			m.mu.Lock()
			if m.currentLocked(inst) {
				inst.State = StateReady
				inst.Progress = 100
				inst.Phase = "ready"
				inst.ReadyAt = time.Now().Unix()
				stillOurs = true
			}
			p.inst = inst
			m.mu.Unlock()
			if stillOurs {
				fmt.Fprintf(inst.logs, "[use] 就绪 %s\n", time.Now().Format("15:04:05"))
			}
			return
		}
		// 读日志推进百分比：起进程之后到 /v1/models 可用之间，llama.cpp
		// 会依次打印模型信息、权重加载、上下文分配、服务启动，按这些
		// 锚点换算出的进度比按时间瞎估更贴近实际。
		if pct, ph := progressFromLogs(inst); pct > 0 {
			m.mu.Lock()
			if pct > inst.Progress {
				inst.Progress, inst.Phase = pct, ph
			}
			m.mu.Unlock()
		}
		// 日志是块缓冲的（llama-server 往管道写，凑满一块才吐出来），大模型
		// 加载早期常常一行都读不到，界面会长时间停在 6%。用文件大小估的时间
		// 曲线做兜底，只推数字、不覆盖日志给出的阶段名，始终单调不倒退。
		if inst.estLoad > 0 {
			tPct := 5 + int(90*float64(time.Since(startAt))/float64(inst.estLoad))
			if tPct > 96 {
				tPct = 96
			}
			m.mu.Lock()
			if tPct > inst.Progress {
				inst.Progress = tPct
				inst.Phase = phaseForPct(tPct)
			}
			m.mu.Unlock()
		}
		time.Sleep(400 * time.Millisecond)
	}

	msg := fmt.Sprintf("加载超时（%s），已结束进程", loadTimeout)
	m.mu.Lock()
	// 只有这条记录还在管理器里才动它的状态、才按它的 PID 杀进程：
	// 记录被移除后 PID 可能已经被新实例拿到，照着旧 PID 杀就是误杀。
	ours := m.currentLocked(inst)
	pid := inst.PID
	if ours {
		inst.State = StateCrashed
		inst.LastError = msg
	}
	p.err = errors.New(msg)
	p.inst = inst
	m.mu.Unlock()
	if ours {
		killTree(pid)
	}
}

// loadStages 是 llama.cpp 加载阶段与日志关键字的对应表。
//
// 同一份 llama-server 在不同构建里输出详略差很多：官方 cuda 构建会打
// `llama_model_loader` / `load_tensors` / `llama_context:` 这一整套细行，
// 而精简构建只剩 `load_model: loading model`、`threadpool init`、
// `load_model: initializing`、`model loaded`、`listening on http` 五六行。
// 两张格式的锚点放在一张表里取最高值，哪种运行时就都能推进。
var loadStages = []struct {
	kw    string
	pct   int
	phase string
}{
	// 精简日志（随发行版分发的 llama.cpp 构建走这条）
	{"server_setup", 6, "spawn"},
	{"load_model: loading model", 18, "metadata"},
	{"threadpool init", 30, "metadata"},
	{"load_model: initializing", 55, "context"},
	{"server_run_i: model loaded", 88, "serving"},
	{"listening on http", 96, "serving"},
	// 完整日志（官方构建）
	{"llama_model_loader", 22, "metadata"},
	{"load_tensors", 45, "tensors"},
	{"offloaded", 65, "tensors"},
	{"llama_context:", 80, "context"},
	{"model loaded", 88, "serving"},
	{"server is listening", 96, "serving"},
}

// phaseForPct 把百分比映射回阶段名，让时间兜底的曲线也能给出合理的
// 阶段文案，不至于 49% 还写着「读取模型信息」。
func phaseForPct(p int) string {
	switch {
	case p < 12:
		return "spawn"
	case p < 35:
		return "metadata"
	case p < 58:
		return "tensors"
	case p < 86:
		return "context"
	case p < 100:
		return "serving"
	}
	return "ready"
}

// progressFromLogs 扫描最近的日志，返回已达到的最高阶段。
func progressFromLogs(inst *Instance) (int, string) {
	pct, phase := 0, ""
	for _, l := range inst.logs.Tail(600) {
		for _, st := range loadStages {
			if st.pct > pct && strings.Contains(l, st.kw) {
				pct, phase = st.pct, st.phase
			}
		}
	}
	return pct, phase
}

// probeReady 用 /v1/models 判断进程是否真的能服务请求。
// 不校验 id：模型名由 llama.cpp 自己从模型文件里取，我们不去规定它。
func (m *Manager) probeReady(port int) bool {
	resp, err := m.httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/v1/models", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false
	}
	return len(body.Data) > 0
}

// Stop 结束一个实例。key 可以是实例 ID，也可以是模型名（同名多份时取最近启动的）。
// 进程被杀掉后等待退出信号，最多 3 秒。
func (m *Manager) Stop(key string) error {
	m.mu.Lock()
	inst := m.resolveLocked(key)
	if inst == nil {
		m.mu.Unlock()
		return fmt.Errorf("实例 %q 不存在", key)
	}
	if inst.State == StateStopped {
		m.mu.Unlock()
		return nil
	}
	inst.State = StateStopping
	pid := inst.PID
	m.mu.Unlock()

	if pid > 0 {
		killTree(pid)
	}
	timedOut := false
	select {
	case <-inst.exited:
	case <-time.After(3 * time.Second):
		timedOut = true
	}

	m.mu.Lock()
	inst.State = StateStopped
	inst.Progress = 0
	inst.Phase = ""
	if timedOut {
		inst.LastError = fmt.Sprintf("停止超时：进程 pid=%d 可能仍在运行，请手动结束它", pid)
	}
	m.mu.Unlock()
	if timedOut {
		fmt.Fprintf(inst.logs, "[use] 停止超时，pid=%d 可能仍在运行\n", pid)
	} else {
		fmt.Fprintf(inst.logs, "[use] 已停止\n")
	}
	return nil
}

// Remove 停止并移除实例记录，ID 可以立刻复用。
func (m *Manager) Remove(key string) error {
	m.mu.Lock()
	inst := m.resolveLocked(key)
	if inst != nil {
		// 先打标记再动手：加载协程看到它就不再改状态、也不再按 PID 杀进程，
		// 否则"卸载后立刻重载"时，旧协程可能把新实例的状态写成 crashed，
		// 或者拿着一个已经被新实例复用的 PID 去杀进程。
		inst.removed = true
	}
	m.mu.Unlock()
	if inst == nil {
		return fmt.Errorf("实例 %q 不存在", key)
	}
	if err := m.Stop(inst.ID); err != nil {
		return err
	}
	m.mu.Lock()
	// 只删自己这条：同一 ID 可能已经被新记录占用。
	if cur, ok := m.instances[inst.ID]; ok && cur == inst {
		delete(m.instances, inst.ID)
	}
	m.mu.Unlock()
	return nil
}

// Shutdown 在程序退出时清理所有子进程。
func (m *Manager) Shutdown() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.instances))
	for id, inst := range m.instances {
		// stopping 也要算进来：上一次卸载没退干净的话，退出时正是收尾的机会。
		if inst.State != StateStopped && inst.State != StateCrashed {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_ = m.Stop(id)
		}(id)
	}
	wg.Wait()
}

// Logs 返回最近 n 行日志。
func (m *Manager) Logs(key string, n int) ([]string, error) {
	m.mu.Lock()
	inst := m.resolveLocked(key)
	m.mu.Unlock()
	if inst == nil {
		return nil, fmt.Errorf("实例 %q 不存在", key)
	}
	return inst.logs.Tail(n), nil
}

// pickPort 返回一个可用端口：指定端口要确认没被占，否则让内核分配。
func pickPort(pref int) (int, error) {
	if pref > 0 {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", pref))
		if err != nil {
			return 0, fmt.Errorf("端口 %d 已被占用", pref)
		}
		_ = l.Close()
		return pref, nil
	}
	for i := 0; i < 10; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			continue
		}
		port := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		return port, nil
	}
	return 0, errors.New("无法分配可用端口")
}

// trimShardSuffix 去掉分片文件名的分片号，两种常见写法都认：
//
//	xxx-00001-of-00003  → xxx
//	xxx-00001           → xxx
//
// 只认五位数字，避免把名字里的普通数字（qwen3-4b、v2）当成片号削掉。
func trimShardSuffix(base string) string {
	digits := func(s string) bool {
		if len(s) != 5 {
			return false
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	if i := strings.LastIndex(base, "-of-"); i > 0 && digits(base[i+4:]) {
		base = base[:i]
	}
	if i := strings.LastIndex(base, "-"); i > 0 && digits(base[i+1:]) {
		base = base[:i]
	}
	return base
}

// modelIDFromPath 从模型文件路径得到模型名。
//
// 名字由这一条规则决定，不接受外部指定，用户也改不了：
// 去掉扩展名和分片后缀 → 不能出现在 URL 和请求体里的字符一律换成 '-'
// → 连续的 '-' 压成一个 → 去掉首尾的 '-' 和 '.' → 统一小写。
//
// 同一个文件永远得到同一个名字。极端情况下（文件名几乎全是中文），
// 归一化会得到空串，那时退回原始文件名，否则这个模型就再也加载不了。
func modelIDFromPath(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = trimShardSuffix(base)

	var b strings.Builder
	b.Grow(len(base))
	dash := false
	for _, r := range base {
		safe := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
		if safe {
			if r == '-' {
				if dash {
					continue
				}
				dash = true
			} else {
				dash = false
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		if dash {
			continue
		}
		dash = true
		b.WriteByte('-')
	}
	if id := strings.Trim(b.String(), "-."); id != "" {
		return id
	}
	return strings.TrimSpace(base)
}

// BeginRequest 给实例记一个在途请求，返回实际要转发的端口和"减回去"的函数。
//
// 端口由这里给出而不是用调用方手里的快照：从"挑实例"到"记在途"之间，
// 这条记录可能已经被卸载、ID 又被新记录占用，快照里的端口就指向一个死进程了。
// key 应该是实例 ID：同名多份时按模型名会落到"最近启动"的那份，不一定是要转发的那个。
func (m *Manager) BeginRequest(key string) (int, func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst := m.instances[key]
	if inst == nil {
		return 0, nil, false
	}
	if inst.Draining || inst.removed || inst.State != StateReady {
		// 正在腾位/正在卸载/已经不在的实例都不接新活。
		return 0, nil, false
	}
	inst.Inflight++
	return inst.Port, func() {
		m.mu.Lock()
		inst.Inflight--
		if inst.Inflight < 0 {
			inst.Inflight = 0
		}
		m.mu.Unlock()
	}, true
}

// Drain 让一个实例"停止接新活，把手上已有的请求跑完"。
// 等它真的空了才好卸载；期间新请求会被拒（BeginRequest 返回 false）。
// ctx 结束（客户端走了、程序要退）就撤销标记，宁可先不腾位也不强杀。
func (m *Manager) Drain(ctx context.Context, key string) error {
	m.mu.Lock()
	inst := m.resolveLocked(key)
	if inst == nil {
		m.mu.Unlock()
		return fmt.Errorf("实例 %q 不存在", key)
	}
	inst.Draining = true
	m.mu.Unlock()

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.Lock()
		n := inst.Inflight
		state := inst.State
		m.mu.Unlock()
		if n == 0 || state != StateReady {
			return nil
		}
		select {
		case <-ctx.Done():
			m.mu.Lock()
			inst.Draining = false
			m.mu.Unlock()
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// ModelIDForPath 给外部（比如 /v1 接口）用：模型文件 → 模型名。
// 和真正加载时用的是同一个函数，客户端拿到的 id 才能对得上。
func ModelIDForPath(path string) string {
	return modelIDFromPath(path)
}

// logRing 是带行切分的环形日志缓冲。
type logRing struct {
	mu    sync.Mutex
	lines []string
	max   int
	buf   []byte
}

func newLogRing(max int) *logRing { return &logRing{max: max, lines: make([]string, 0, max)} }

// Write 把子进程输出按行切分后放进环形缓冲，实现 io.Writer。
func (l *logRing) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		// 用 bytes.IndexByte：日志量大的时候避免每次把整个缓冲转成 string。
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(l.buf[:i]), "\r")
		l.buf = l.buf[i+1:]
		l.push(line)
	}
	if len(l.buf) > 1<<16 {
		l.push(string(l.buf))
		l.buf = nil
	}
	return len(p), nil
}

func (l *logRing) push(line string) {
	if len(l.lines) >= l.max {
		copy(l.lines, l.lines[1:])
		l.lines[len(l.lines)-1] = line
		return
	}
	l.lines = append(l.lines, line)
}

// Tail 返回最近 n 行；n 小于等于 0 时返回全部。
func (l *logRing) Tail(n int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 || n > len(l.lines) {
		n = len(l.lines)
	}
	out := make([]string, n)
	copy(out, l.lines[len(l.lines)-n:])
	return out
}
