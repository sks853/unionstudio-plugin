// Package usecontract 是 USE 按业务域拆成多个 USP 常驻插件后，域与域之间的
// 进程间契约：插件寻址、宿主 plugin.call 的操作名、跨进程 DTO 与共享数据约定。
//
// 边界划分：
//
//   - 浏览器/界面数据面：走内核 /plugin/<id>/ HTTP 反代，各域保留自己的 REST API，
//     字段以 USE docs/http-api.md 为准，本包不重复定义页面接口。
//   - 插件间控制面短调用：走宿主 plugin.call（调用链最多 3 层、常驻单次 60s）。
//     只放“取目录、查摘要、发通知”这类毫秒级操作；模型加载等长任务一律“发起后
//     轮询”，不在一次 call 里等待。
//   - 大文件/下载/模型字节流：不经过 plugin.call，走各自磁盘目录与 HTTP。
//
// 数据目录：US_DATA_DIR 与 US_SHARED_DIR 都按插件 id 隔离，不存在所有域可写的
// 同一个共享目录。因此“模型目录/下载目录”这类共享配置以 use-models 为权威来源，
// 其它域通过 OpModelsPaths 读取；组装器也可通过插件 values 注入相同默认值。
package usecontract

// 契约版本。op 或 DTO 发生不兼容变更时升主版本；调用方可在握手/目录阶段核对。
const ContractVersion = "use-contract/v1"

// 域插件 id。与各自 plugin.json 的 id、内核菜单页前缀 /p/pl-<id>-<menu> 一致。
const (
	// RuntimeID 是模型调度域：llama 子进程、实例、OpenAI 兼容网关、硬件与运行时配置，
	// 并承载全局面板（dash）聚合页。
	RuntimeID = "use-runtime"
	// ModelsID 是本地模型域：模型目录、扫描、GGUF 元数据、收藏与加载参数。
	ModelsID = "use-models"
	// HubID 是模型仓库域：仓库容器、社区来源（modelscope 等）与下载队列。
	HubID = "use-hub"
)

// PortNameHTTP 是三个 service 插件统一的 HTTP 端口名；组装 values 键为 port_http。
const PortNameHTTP = "http"

// 组装器默认分配的回环端口（可被 assembly.json/values 覆盖）。
const (
	DefaultRuntimePort = 8101
	DefaultModelsPort  = 8102
	DefaultHubPort     = 8103
)

// hub → models 的控制面操作。
//
// 授权：use-hub 清单 calls 放行 use-models；models 未安装/未启用时 hub 必须降级
// （下载到 hub 自己的数据目录），不把 models 设成硬 requires，避免仓库域被模型库拖死。
const (
	// OpModelsPaths 返回模型目录与下载目录（Paths）。无参数。
	OpModelsPaths = "models.paths"
	// OpModelsRescan 通知模型域：有新文件落盘，请求增量扫描。参数 RescanRequest，
	// 返回 RescanResult。扫描是异步的，调用方不等待扫描完成。
	OpModelsRescan = "models.rescan"
)

// Paths 是目录权威信息。下载目录必须是某个模型目录本身或其子目录，
// 否则下载完成的文件不会被模型扫描收录（这是 USE 既有约束）。
type Paths struct {
	// ModelDirs 是 GGUF 搜索目录（绝对路径）。
	ModelDirs []string `json:"model_dirs"`
	// DownloadDir 是仓库下载落盘根目录；为空时调用方回退到第一个模型目录，
	// 再为空则回退到本插件 US_DATA_DIR/downloads。
	DownloadDir string `json:"download_dir"`
}

// RescanRequest 是下载完成/文件入库后的增量扫描通知。
type RescanRequest struct {
	// Paths 是需要优先扫描的具体文件或目录；为空表示按已配置模型目录全量增量探测。
	Paths []string `json:"paths,omitempty"`
	// Reason 仅用于日志与排障，例如 "hub-download-complete"。
	Reason string `json:"reason,omitempty"`
}

// RescanResult 表示扫描是否已被受理（异步），不代表扫描已结束。
type RescanResult struct {
	Queued bool `json:"queued"`
	// ModelDirs 是受理时模型域实际监控的目录，便于调用方核对落盘位置。
	ModelDirs []string `json:"model_dirs,omitempty"`
}

// models → runtime 的控制面操作（第二刀接入，先冻结命名，避免前后端各自拼写）。
const (
	// OpRuntimeInstances 返回当前实例摘要列表。无参数，返回 InstancesResult。
	OpRuntimeInstances = "runtime.instances"
	// OpRuntimeLoad 发起一次加载（不等待加载完成）。参数为既有 POST /api/instances
	// 的最小子集；返回实例 id 与初始状态，加载进度由界面轮询 HTTP 状态。
	OpRuntimeLoad = "runtime.load"
	// OpRuntimeUnload 请求卸载实例。参数 {id}。
	OpRuntimeUnload = "runtime.unload"
)

// InstanceSummary 是模型域展示“已加载”所需的最小实例信息，刻意不复制引擎内部结构。
type InstanceSummary struct {
	ID        string `json:"id"`
	ModelPath string `json:"model_path"`
	State     string `json:"state"`
	Ready     bool   `json:"ready"`
}

// InstancesResult 是 OpRuntimeInstances 的返回。
type InstancesResult struct {
	Instances []InstanceSummary `json:"instances"`
}

// hub → dash(runtime) 的下载任务摘要（第三刀聚合用）。
const (
	// OpHubJobs 返回下载任务计数与最近任务，供全局面板“下载任务”卡片聚合。
	OpHubJobs = "hub.jobs"
)

// JobSummary 是下载聚合卡片需要的最小字段。
type JobSummary struct {
	ID       string `json:"id"`
	Repo     string `json:"repo,omitempty"`
	File     string `json:"file,omitempty"`
	State    string `json:"state"`
	Progress int    `json:"progress"`
}

// JobsResult 是 OpHubJobs 的返回。Recent 不带 omitempty：
// 空队列也稳定输出 []，避免调用方拿到缺字段/null 后还要分支。
type JobsResult struct {
	Active int          `json:"active"`
	Done   int          `json:"done"`
	Failed int          `json:"failed"`
	Recent []JobSummary `json:"recent"`
}
