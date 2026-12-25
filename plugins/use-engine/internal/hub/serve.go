package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// ServePlugin 让一个 Go 写的来源直接充当插件。
//
// 平台每做一次操作就起一个进程、写一行 JSON、读一行 JSON 就结束，所以这里
// 也只处理这一次请求：读一行、调来源、写一行，然后返回。
// 用 Go 写插件，main 里一行就够：
//
//	func main() {
//		hub.ServePlugin(hub.New(os.Getenv("HUB_TOKEN")), os.Stdin, os.Stdout)
//	}
//
// 出错也照样输出一行 JSON，让平台把原因显示到界面上；一个空输出换来的只是
// 「插件没有输出」这种没用的提示。
//
// 同一个 reader 先用来读请求行，再交给 HostClient 读宿主回复：管道是流式的，
// reader 缓冲区里可能已经攒下回复字节，另起一个 bufio.Reader 会把这部分吞掉。
func ServePlugin(src Source, r io.Reader, w io.Writer) error {
	reader := bufio.NewReaderSize(r, 64<<10)

	line, rerr := readPluginLine(reader)
	if rerr != nil && strings.TrimSpace(line) == "" {
		return writePluginResp(w, pluginResp{Error: "没有收到请求"})
	}
	var req pluginReq
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return writePluginResp(w, pluginResp{Error: "请求不是合法 JSON：" + err.Error()})
	}

	client := &HostClient{reader: reader, writer: w}
	// 需要调宿主的来源在这里拿到通道；不需要的老来源不受影响。
	if carrier, ok := src.(HostCarrier); ok {
		carrier.SetHostClient(client)
	}
	return writePluginResp(w, dispatchPlugin(src, req))
}

// HostClient 是插件侧调用宿主的通道。
//
// 一条管道上的请求与回复严格一问一答：Call 内部用 mutex 串行化，id 自增，
// 帧写出去后就在同一个 reader 上等这一帧的回复。不要并发调用，也不要在
// 一次 Call 没回来之前再发起第二次。
type HostClient struct {
	reader *bufio.Reader
	writer io.Writer
	mu     sync.Mutex
	next   int
}

// Call 调一次宿主能力。params 会被序列化成帧的 params 字段；out 非空时把
// 结果反序列化进去。宿主拒绝（OK=false）时返回 *HostError，调用方可以用
// errors.As 取出 Code；回复不是合法 JSON 或通道提前关闭时返回普通 error，
// 这类错误说明通道已经坏了，插件应当放弃本次调用。
func (c *HostClient) Call(method string, params any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.next++
	id := "h" + strconv.Itoa(c.next)

	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("宿主调用参数不是合法 JSON：%w", err)
		}
		raw = b
	}
	frame := HostFrame{V: HostProtocol, ID: id, Host: method, Params: raw}
	if err := writePluginLine(c.writer, frame); err != nil {
		return fmt.Errorf("宿主调用写出失败：%w", err)
	}

	line, err := readPluginLine(c.reader)
	if err != nil && strings.TrimSpace(line) == "" {
		return fmt.Errorf("宿主通道已关闭，没有收到回复：%w", err)
	}
	var reply HostReply
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		return fmt.Errorf("宿主回复不是合法 JSON：%w", err)
	}
	if !reply.OK {
		if reply.Error != nil {
			return reply.Error
		}
		return NewHostError(CodeInternal, "宿主返回了失败，但没有给出错误码")
	}
	if out == nil || reply.Result == nil {
		return nil
	}
	// Result 已经按 any 解过一层（map[string]any / []any），重新序列化再
	// 解进 out，才能落到调用方声明的具体结构上。
	b, err := json.Marshal(reply.Result)
	if err != nil {
		return fmt.Errorf("宿主结果不能重新序列化：%w", err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("宿主结果与目标类型不符：%w", err)
	}
	return nil
}

// EnqueueDownload 把一个文件交给平台下载，返回任务 id。
func (c *HostClient) EnqueueDownload(p EnqueueParams) (EnqueueResult, error) {
	var res EnqueueResult
	if err := c.Call(MethodDownloadEnqueue, p, &res); err != nil {
		return EnqueueResult{}, err
	}
	return res, nil
}

// DownloadStatus 查一条本插件发起的下载任务的最新状态。
func (c *HostClient) DownloadStatus(id string) (Job, error) {
	var job Job
	if err := c.Call(MethodDownloadStatus, JobIDParams{ID: id}, &job); err != nil {
		return Job{}, err
	}
	return job, nil
}

// DownloadList 列出本插件发起的全部下载任务。
func (c *HostClient) DownloadList() (JobListResult, error) {
	var res JobListResult
	if err := c.Call(MethodDownloadList, nil, &res); err != nil {
		return JobListResult{}, err
	}
	return res, nil
}

// Progress 上报一次进度。total 为 0 表示不知道总量，只报到目前的 done。
func (c *HostClient) Progress(phase string, done, total int64) error {
	return c.Call(MethodProgressReport, ProgressParams{Phase: phase, Done: done, Total: total}, nil)
}

// Log 写一条平台日志。令牌类字段由宿主统一打码，插件不用自己处理。
func (c *HostClient) Log(level, msg string, fields map[string]any) error {
	return c.Call(MethodLogWrite, LogParams{Level: level, Msg: msg, Fields: fields}, nil)
}

// Config 取本插件自己的配置项，原样交回。
func (c *HostClient) Config() (map[string]string, error) {
	var m map[string]string
	if err := c.Call(MethodConfigGet, nil, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

// Secret 取本插件声明过的令牌；键没声明过会回 NOT_FOUND。
func (c *HostClient) Secret(key string) (string, error) {
	var res SecretResult
	if err := c.Call(MethodSecretGet, SecretParams{Key: key}, &res); err != nil {
		return "", err
	}
	return res.Value, nil
}

// HostCarrier 由需要调宿主的来源实现，ServePlugin 发现它就把通道注进去。
type HostCarrier interface {
	SetHostClient(*HostClient)
}

// PluginResp 是 pluginResp 的导出别名。
//
// pluginResp 本身留在包内，平台内部组装响应时不暴露它的字段；外部包实现
// OpHandler 需要在返回类型上写出这个名字，所以这里给一个别名，构造仍走下面
// 的导出辅助函数，避免外部包去拼未导出结构。
type PluginResp = pluginResp

// OpOKData 构造一个带自定义数据的成功响应。
func OpOKData(data json.RawMessage) PluginResp {
	return pluginResp{OK: true, Data: data}
}

// OpFail 构造一个失败响应。
func OpFail(msg string) PluginResp {
	return pluginResp{Error: msg}
}

// dispatchPlugin 把一次请求翻译成对来源的调用。
func dispatchPlugin(src Source, req pluginReq) pluginResp {
	// 平台侧有自己的超时（默认 30 秒），这里不再叠一层，免得两边打架。
	ctx := context.Background()
	switch req.Op {
	case "describe":
		return pluginResp{OK: true, Name: src.Name(), Capabilities: pluginCapabilities(src)}

	case "search":
		models, total, err := src.Search(ctx, req.Query, req.Size, req.Page)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, Models: models, Total: total}

	case "files":
		files, err := src.Files(ctx, req.Repo)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, Files: files}

	case "resolve":
		link, err := src.Resolve(ctx, req.Repo, req.File)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, URL: link.URL, Headers: link.Headers, Size: link.Size}

	case "detail":
		d, ok := src.(Detailer)
		if !ok {
			return pluginResp{Error: "来源没有实现 detail"}
		}
		detail, err := d.Detail(ctx, req.Repo)
		if err != nil {
			return pluginFail(err)
		}
		b, err := json.Marshal(detail)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, Detail: b}

	case "siblings":
		d, ok := src.(Detailer)
		if !ok {
			return pluginResp{Error: "来源没有实现 siblings"}
		}
		_, list, err := d.Siblings(ctx, req.Repo)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, Siblings: list}

	case "logo":
		d, ok := src.(Detailer)
		if !ok {
			return pluginResp{Error: "来源没有实现 logo"}
		}
		url, err := d.OrgAvatar(ctx, req.Owner)
		if err != nil {
			return pluginFail(err)
		}
		return pluginResp{OK: true, Logo: url}
	}

	// 来源自己实现的自定义动作：平台只转发参数，不解释含义。
	if h, ok := src.(OpHandler); ok {
		if resp, handled := h.HandleOp(ctx, req.Op, req.Args); handled {
			return resp
		}
	}
	return pluginResp{Error: "不支持的操作：" + req.Op}
}

// pluginCapabilities 按来源真实实现的能力上报，平台据此决定详情页怎么降级。
func pluginCapabilities(src Source) []string {
	caps := []string{"search", "files", "resolve"}
	if _, ok := src.(Detailer); ok {
		caps = append(caps, "detail", "siblings", "logo")
	}
	if c, ok := src.(OpCapper); ok {
		caps = append(caps, c.OpCaps()...)
	}
	return caps
}

// OpCapper 由带自定义动作的来源实现：把动作名报给平台。
// 平台据此在界面上给出对应入口——声明了 bulk，仓库详情页才会出现「全部下载」。
type OpCapper interface {
	OpCaps() []string
}

// pluginFail 区分「连不上」和「其它错误」：前者置 offline，平台会冷却 20 秒，
// 后者只是这一次没成，别让整个来源被标成离线。
func pluginFail(err error) pluginResp {
	if errors.Is(err, ErrOffline) {
		return pluginResp{Error: err.Error(), Offline: true}
	}
	return pluginResp{Error: err.Error()}
}

// writePluginResp 输出一行 JSON 并换行，平台按行读。
func writePluginResp(w io.Writer, resp pluginResp) error {
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}
