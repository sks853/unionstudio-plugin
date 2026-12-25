package hub

import (
	"encoding/json"
	"fmt"
)

// 宿主调用通道的线上格式（v1）。
//
// 平台与插件之间始终只有一条管道：一次调用起一个进程，双方各读写管道里的整行。
// 插件需要平台做事时，就往 stdout 打一帧带 host 字段的请求，平台办完把结果写回
// 插件的 stdin；不带 host 字段的行仍是本次调用的最终响应。
//
// 这个文件只放「两边都要用」的结构与常量：宿主侧实现在 host.go，插件侧实现在
// serve.go。改这里等于改协议，两边必须同时对齐。

// HostProtocol 是宿主调用帧的版本号，与插件协议版本号各记各的。
const HostProtocol = 1

// 错误码固定集合。插件按码分支，不去解析 message；新增码要同时改两边与文档。
const (
	CodeUnsupported  = "UNSUPPORTED"
	CodeBadParams    = "BAD_PARAMS"
	CodeAuthRequired = "AUTH_REQUIRED"
	CodeAuthExpired  = "AUTH_EXPIRED"
	CodeRateLimited  = "RATE_LIMITED"
	CodeNotFound     = "NOT_FOUND"
	CodeUpstream     = "UPSTREAM"
	CodeTimeout      = "TIMEOUT"
	CodeInternal     = "INTERNAL"
)

// 宿主能力白名单。不在这张表里的 method 一律回 UNSUPPORTED。
const (
	MethodDownloadEnqueue = "download.enqueue"
	MethodDownloadStatus  = "download.status"
	MethodDownloadList    = "download.list"
	MethodDownloadCancel  = "download.cancel"
	MethodLogWrite        = "log.write"
	MethodNotify          = "notify"
	MethodProgressReport  = "progress.report"
	MethodConfigGet       = "config.get"
	MethodSecretGet       = "secret.get"
)

// HostError 是宿主拒绝一次调用的结构化原因。
//
// 它同时是插件侧拿到的 error：插件用 errors.As 取到码与 retry 建议，
// 不需要去猜一句话里的意思。
type HostError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Retry 表示「同样参数再来一次有可能成功」：上游抖动、临时失败。
	Retry bool `json:"retry"`
	// RetryAfter 只在 RATE_LIMITED 时出现，单位秒。
	RetryAfter int `json:"retry_after,omitempty"`
}

// Error 让 HostError 能当普通 error 用。
func (e *HostError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + "：" + e.Message
}

// NewHostError 造一个宿主错误；format 允许写成 fmt 格式串。
func NewHostError(code, format string, a ...any) *HostError {
	msg := format
	if len(a) > 0 {
		msg = fmt.Sprintf(format, a...)
	}
	return &HostError{Code: code, Message: msg}
}

// HostFrame 是插件发给宿主的一帧（stdout 的一行）。
type HostFrame struct {
	V      int             `json:"v,omitempty"`
	ID     string          `json:"id"`
	Host   string          `json:"host"`
	Params json.RawMessage `json:"params,omitempty"`
}

// HostReply 是宿主回给插件的一条（stdin 的一行）。
type HostReply struct {
	V      int        `json:"v"`
	ID     string     `json:"id"`
	OK     bool       `json:"ok"`
	Result any        `json:"result,omitempty"`
	Error  *HostError `json:"error,omitempty"`
}

// EnqueueParams 是 download.enqueue 的参数。
//
// 没有 source 字段：来源由宿主注入成「当前这个插件」，插件指定不了别的来源。
type EnqueueParams struct {
	Repo string `json:"repo"`
	File string `json:"file"`
	// Dest 是下载目录内的相对路径，留空表示按仓库名建一层子目录。
	Dest   string `json:"dest,omitempty"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// EnqueueResult 是 download.enqueue 的结果。
type EnqueueResult struct {
	ID string `json:"id"`
}

// JobIDParams 是 download.status / download.cancel 的参数。
type JobIDParams struct {
	ID string `json:"id"`
}

// JobListResult 是 download.list 的结果。
type JobListResult struct {
	Jobs []Job `json:"jobs"`
}

// LogParams 是 log.write 的参数。
type LogParams struct {
	Level  string         `json:"level"`
	Msg    string         `json:"msg"`
	Fields map[string]any `json:"fields,omitempty"`
}

// NotifyParams 是 notify 的参数。
type NotifyParams struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// ProgressParams 是 progress.report 的参数。
type ProgressParams struct {
	Phase string `json:"phase"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// SecretParams 是 secret.get 的参数。
type SecretParams struct {
	Key string `json:"key"`
}

// SecretResult 是 secret.get 的结果。
type SecretResult struct {
	Value string `json:"value"`
}

// Host 的能力表：method → 是否允许。白名单是唯一入口，Handle 只按它分发。
var hostMethods = map[string]bool{
	MethodDownloadEnqueue: true,
	MethodDownloadStatus:  true,
	MethodDownloadList:    true,
	MethodDownloadCancel:  true,
	MethodLogWrite:        true,
	MethodNotify:          true,
	MethodProgressReport:  true,
	MethodConfigGet:       true,
	MethodSecretGet:       true,
}

// KnownHostMethod 判断一个 method 是否在白名单里。未知 method 只能回 UNSUPPORTED，
// 不能当成参数错误或内部错误——插件据此知道自己写错名字还是参数写错。
func KnownHostMethod(method string) bool {
	return hostMethods[method]
}
