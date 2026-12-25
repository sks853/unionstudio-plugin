// Command hub-probe 是一个不随产品发版的自检插件，用来实测宿主通道。
//
// 它和第三方插件走完全相同的协议：平台发一行 JSON 请求，它回一行 JSON；需要
// 平台做事时通过注入的 HostClient 打宿主调用帧。用途是 hub 包的通道验收测试
// （TestHostChannelProbe），以及真机验收「没声明 bulk 就没有全部下载入口」。
// 位于 testdata 下，不会被 go build ./... 当作交付产物。
//
// 参数全部从环境变量读（平台把插件配置以 HUB_CFG_<大写键名> 传进来）：
//   - HUB_CFG_PROBE_URL：要下载的直链（必填）
//   - HUB_CFG_PROBE_REPORT：报告文件绝对路径（必填）
//   - HUB_CFG_PROBE_UNKNOWN：未知 method 名，缺省 "no.such.method"
//   - HUB_CFG_PROBE_SECRET_KEY：secret.get 的键，缺省 "token"
//   - HUB_CFG_PROBE_REPO：仓库名，缺省 "probe/repo"
//   - HUB_CFG_PROBE_FILE：文件名，缺省 "probe.txt"
//   - HUB_CFG_PROBE_DEST：正常下载的 dest，缺省 "a-b/probe.txt"
//   - HUB_CFG_PROBE_BAD_DEST：故意越界的 dest，缺省 "../escape.txt"
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"unionstudio-plugin/plugins/internal/hub"
)

// 轮询下载任务状态的节奏：每 200ms 一次，最多等 15 秒。
const (
	pollInterval = 200 * time.Millisecond
	pollTimeout  = 15 * time.Second
)

type probeSource struct {
	client *hub.HostClient

	url        string
	reportPath string
	unknown    string
	secretKey  string
	repo       string
	file       string
	dest       string
	badDest    string
	// slow 是 stats 动作的故意延迟：用来验收「单块超时」这条。
	slow time.Duration
}

func newProbe() *probeSource {
	get := func(key, def string) string {
		if v := os.Getenv("HUB_CFG_" + key); v != "" {
			return v
		}
		return def
	}
	slow := time.Duration(0)
	if v := os.Getenv("HUB_CFG_PROBE_SLOW_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			slow = time.Duration(n) * time.Millisecond
		}
	}
	return &probeSource{
		url:        os.Getenv("HUB_CFG_PROBE_URL"),
		reportPath: os.Getenv("HUB_CFG_PROBE_REPORT"),
		unknown:    get("PROBE_UNKNOWN", "no.such.method"),
		secretKey:  get("PROBE_SECRET_KEY", "token"),
		repo:       get("PROBE_REPO", "probe/repo"),
		file:       get("PROBE_FILE", "probe.txt"),
		dest:       get("PROBE_DEST", "a-b/probe.txt"),
		badDest:    get("PROBE_BAD_DEST", "../escape.txt"),
		slow:       slow,
	}
}

// ---- Source 实现：给一个假仓库，够界面走完「检索 → 详情」 ----

func (p *probeSource) ID() string         { return "probe" }
func (p *probeSource) Name() string       { return "probe" }
func (p *probeSource) Offline() bool      { return false }
func (p *probeSource) OfflineMsg() string { return "" }
func (p *probeSource) NoteNet(error)      {}
func (p *probeSource) NoteOK()            {}

func (p *probeSource) Search(context.Context, string, int, int) ([]hub.Model, int64, error) {
	return []hub.Model{{ID: p.repo, DisplayName: p.repo, Description: "探针插件：不提供真实模型", Family: p.repo}}, 1, nil
}

func (p *probeSource) Files(context.Context, string) ([]hub.File, error) {
	return []hub.File{
		{Path: "probe-1.gguf", Name: "probe-1.gguf", Size: 4 << 20},
		{Path: "probe-2.gguf", Name: "probe-2.gguf", Size: 4 << 20},
	}, nil
}

func (p *probeSource) Resolve(context.Context, string, string) (hub.Link, error) {
	return hub.Link{URL: p.url, Size: 0}, nil
}

// OpCaps 只声明 probe 自己那一个动作，不声明 bulk：
// 平台据此不给「全部下载」入口，这正是这条能力协商的验收点。
func (p *probeSource) OpCaps() []string { return []string{"probe", "stats", "inspect"} }

// ---- HostCarrier 实现：平台把宿主通道注进来 ----

func (p *probeSource) SetHostClient(c *hub.HostClient) { p.client = c }

// ---- OpHandler 实现 ----

func (p *probeSource) HandleOp(ctx context.Context, op string, args map[string]any) (hub.PluginResp, bool) {
	switch op {
	case "probe":
		return p.runProbeOp(), true
	case "stats":
		return p.runStatsOp(), true
	case "inspect":
		return p.runInspectOp(args), true
	}
	return hub.PluginResp{}, false
}

// opData 把一份数据封成成功响应；序列化不该失败，失败也按失败响应回去。
func opData(v map[string]any) hub.PluginResp {
	b, err := json.Marshal(v)
	if err != nil {
		return hub.OpFail(err.Error())
	}
	return hub.OpOKData(b)
}

// runStatsOp 给全局面板的卡片用：一个数字加一个单位。
func (p *probeSource) runStatsOp() hub.PluginResp {
	if p.slow > 0 {
		time.Sleep(p.slow)
	}
	return opData(map[string]any{"loaded": 3})
}

// runInspectOp 给模型详情页的区块用：键值表，故意包含一个不存在的字段（缺值应显示「—」）
// 和一个 HTML 片段（应按字面量显示），另外把平台注入的对象原样回报，用来核对注入。
func (p *probeSource) runInspectOp(args map[string]any) hub.PluginResp {
	get := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	return opData(map[string]any{
		"arch":     "probe-arch",
		"quant":    "probe-quant",
		"raw":      "<b>x</b>",
		"model":    get("model"),
		"instance": get("instance"),
		"slot":     get("slot"),
	})
}

// runProbeOp 是原来那条自检：先确认宿主通道在，再走一遍 7 步并把报告落盘。
func (p *probeSource) runProbeOp() hub.PluginResp {
	if p.client == nil {
		return hub.OpFail("宿主通道没有注入")
	}
	report := p.runProbe()

	if p.reportPath != "" {
		b, err := json.Marshal(report)
		if err != nil {
			return hub.OpFail("报告不是合法 JSON：" + err.Error())
		}
		if err := os.WriteFile(p.reportPath, b, 0o644); err != nil {
			report["err"] = "写报告失败：" + err.Error()
		}
	}

	b, err := json.Marshal(report)
	if err != nil {
		return hub.OpFail(err.Error())
	}
	return hub.OpOKData(b)
}

// runProbe 按顺序走完 7 步自检，每步结果写进报告；通道出错不中断，把错误记进对应字段。
func (p *probeSource) runProbe() map[string]any {
	report := map[string]any{
		"resolve_url": p.url,
	}

	// 1. config.get：必须是平台返回的原样内容。
	cfg, err := p.client.Config()
	if err != nil {
		report["config"] = map[string]string{}
		report["err"] = err.Error()
	} else {
		report["config"] = cfg
	}

	// 2. secret.get。
	secret, err := p.client.Secret(p.secretKey)
	if err != nil {
		report["secret"] = ""
		report["err"] = err.Error()
	} else {
		report["secret"] = secret
	}

	// 3. log.write：固定标记 "probe-log-line"，字段里的令牌交给宿主打码。
	if err := p.client.Log("info", "probe-log-line", map[string]any{
		"token": "secret-should-be-masked",
	}); err != nil {
		report["log_ok"] = false
		report["err"] = err.Error()
	} else {
		report["log_ok"] = true
	}

	// 4. progress.report。
	if err := p.client.Progress("probe", 1, 3); err != nil {
		report["progress_ok"] = false
		report["err"] = err.Error()
	} else {
		report["progress_ok"] = true
	}

	// 5. 越界 dest 应被拒，错误码应是 BAD_PARAMS。
	_, err = p.client.EnqueueDownload(hub.EnqueueParams{
		Repo: p.repo, File: p.file, Dest: p.badDest,
	})
	var he *hub.HostError
	switch {
	case errors.As(err, &he):
		report["bad_dest_code"] = he.Code
		report["bad_dest_message"] = he.Message
	case err != nil:
		report["bad_dest_code"] = ""
		report["bad_dest_message"] = err.Error()
	default:
		report["bad_dest_code"] = ""
		report["bad_dest_message"] = ""
	}

	// 6. 未知 method 应回 UNSUPPORTED。
	err = p.client.Call(p.unknown, nil, nil)
	if errors.As(err, &he) {
		report["unknown_code"] = he.Code
	} else if err != nil {
		report["unknown_code"] = ""
		report["err"] = err.Error()
	} else {
		report["unknown_code"] = ""
	}

	// 7. 正常下载：拿 id，轮询到任务不再 running，再列任务清单。
	enq, err := p.client.EnqueueDownload(hub.EnqueueParams{
		Repo: p.repo, File: p.file, Dest: p.dest,
	})
	if err != nil {
		report["job_id"] = ""
		report["job_state"] = "failed"
		report["job_dest"] = ""
		report["job_total"] = int64(0)
		report["err"] = err.Error()
	} else {
		report["job_id"] = enq.ID
		job := p.waitJob(enq.ID)
		report["job_state"] = job.State
		report["job_dest"] = job.Dest
		report["job_total"] = job.Total
	}

	list, err := p.client.DownloadList()
	if err != nil {
		report["job_count"] = 0
		report["err"] = err.Error()
	} else {
		report["job_count"] = len(list.Jobs)
	}

	return report
}

// waitJob 轮询任务状态，直到结束或超时；查不到任务就带着错误码返回。
func (p *probeSource) waitJob(id string) hub.Job {
	deadline := time.Now().Add(pollTimeout)
	for {
		job, err := p.client.DownloadStatus(id)
		if err != nil {
			return hub.Job{ID: id, State: "failed", Err: err.Error()}
		}
		if job.State != "running" || time.Now().After(deadline) {
			return job
		}
		time.Sleep(pollInterval)
	}
}

func main() {
	if err := hub.ServePlugin(newProbe(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
