package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// 魔塔（ModelScope）的内置来源实现。它是默认启用的第一个来源，
// 逻辑和以前一致：公开接口 + 可选 Token，失败快速冷却。

const (
	apiBase  = "https://modelscope.cn"
	userAgen = "UnionStudioEngine (+local)"
)

// Client 访问魔塔的公开接口；Token 可选，只用于受限仓库。
type Client struct {
	HTTP  *http.Client
	Token string

	// host 是平台注入的宿主通道；bulk 要靠它把文件交给下载队列。
	// 它由 ServePlugin 在分发前设置，之后只读。
	host *HostClient

	// 连续失败后进一小段冷却期：没网时用户点两下检索，不该每次都等满超时。
	mu           sync.Mutex
	offlineUntil time.Time
	offlineMsg   string
}

// New 创建一个魔塔来源；token 为空时只走公开接口。
func New(token string) *Client {
	// 离线场景下要「快速失败」：拨号 5 秒、首包 12 秒，兜底 25 秒。
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	return &Client{
		HTTP:  &http.Client{Timeout: 25 * time.Second, Transport: tr},
		Token: strings.TrimSpace(token),
	}
}

// ID 是来源的稳定标识。
func (c *Client) ID() string { return "modelscope" }

// Name 是界面上的展示名。
func (c *Client) Name() string { return "魔塔社区" }

// Offline 报告当前是否处于「刚失败过」的冷却期，状态页据此显示离线。
func (c *Client) Offline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.offlineUntil)
}

// OfflineMsg 返回最近一次网络失败的原因，供界面提示。
func (c *Client) OfflineMsg() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.offlineMsg
}

// NoteNet 由下载器在遇到网络错误时调用。
func (c *Client) NoteNet(err error) {
	if err == nil {
		return
	}
	c.markOffline(err)
}

// NoteOK 表示一次成功，清掉冷却。
func (c *Client) NoteOK() { c.markOnline() }

func (c *Client) markOffline(err error) {
	c.mu.Lock()
	c.offlineUntil = time.Now().Add(20 * time.Second)
	c.offlineMsg = shortErr(err)
	c.mu.Unlock()
}

func (c *Client) markOnline() {
	c.mu.Lock()
	c.offlineUntil = time.Time{}
	c.offlineMsg = ""
	c.mu.Unlock()
}

// isNetErr 判断错误是不是「根本连不上」，而不是「连上了但返回 4xx/5xx」。
func isNetErr(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	var de *net.DNSError
	if errors.As(err, &de) {
		return true
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		return true
	}
	s := err.Error()
	for _, k := range []string{"no such host", "connection refused", "network is unreachable",
		"i/o timeout", "TLS handshake timeout", "context deadline exceeded",
		"connection reset", "proxyconnect"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// shortErr 去掉 *url.Error 外面那层「Get https://…」，只留真正的网络原因。
func shortErr(err error) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}

func (c *Client) get(ctx context.Context, u string) (*http.Response, error) {
	if c.Offline() {
		return nil, ErrOffline
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgen)
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if isNetErr(err) {
			c.markOffline(err)
			return nil, fmt.Errorf("%w（%s）", ErrOffline, shortErr(err))
		}
		return nil, err
	}
	c.markOnline()
	return resp, nil
}

// Search 按关键词检索模型，返回这一页的结果和总数。
// 魔塔这版公开接口的分页参数是 snake_case（page_size/page_number），
// 写成 PageSize/PageNumber 会被直接忽略、永远只回 10 条。
func (c *Client) Search(ctx context.Context, q string, size, page int) ([]Model, int64, error) {
	// 魔塔检索接口单页最多 50 条，超过直接 400。
	if size <= 0 || size > 50 {
		size = 30
	}
	if page <= 0 {
		page = 1
	}
	u := fmt.Sprintf("%s/openapi/v1/models?search=%s&page_size=%d&page_number=%d",
		apiBase, url.QueryEscape(strings.TrimSpace(q)), size, page)
	resp, err := c.get(ctx, u)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("魔塔检索失败（HTTP %d）", resp.StatusCode)
	}
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Models     []Model `json:"models"`
			TotalCount int64   `json:"total_count"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, 0, fmt.Errorf("解析检索结果失败: %w", err)
	}
	if !body.Success {
		return nil, 0, fmt.Errorf("魔塔检索返回失败")
	}
	for i := range body.Data.Models {
		if id := body.Data.Models[i].ID; strings.Contains(id, "/") {
			body.Data.Models[i].Family = RepoFamily(id)
		}
	}
	return body.Data.Models, body.Data.TotalCount, nil
}

// Files 列出仓库里的全部文件。
func (c *Client) Files(ctx context.Context, repo string) ([]File, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if !strings.Contains(repo, "/") {
		return nil, fmt.Errorf("仓库名应为 组织/模型 形式")
	}
	u := fmt.Sprintf("%s/api/v1/models/%s/repo/files?Revision=master&Recursive=true", apiBase, repo)
	resp, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取文件列表失败（HTTP %d）", resp.StatusCode)
	}
	var body struct {
		Code int `json:"Code"`
		Data struct {
			Files []struct {
				Name   string `json:"Name"`
				Path   string `json:"Path"`
				Size   int64  `json:"Size"`
				Type   string `json:"Type"`
				Sha256 string `json:"Sha256"`
				IsLFS  bool   `json:"IsLFS"`
			} `json:"Files"`
		} `json:"Data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("解析文件列表失败: %w", err)
	}
	out := make([]File, 0, len(body.Data.Files))
	for _, f := range body.Data.Files {
		if f.Type != "" && f.Type != "blob" {
			continue
		}
		p := f.Path
		if p == "" {
			p = f.Name
		}
		out = append(out, File{Path: p, Name: f.Name, Size: f.Size, IsLFS: f.IsLFS, Sha256: f.Sha256})
	}
	return out, nil
}

// Resolve 返回魔塔的下载地址。仓库是私有的就带上 Token 请求头。
//
// 地址末尾不带任何缓存参数：魔塔返回 302 到 CDN，平台自己跟随重定向，
// 这样断点续传与普通下载走同一条路径。
func (c *Client) Resolve(ctx context.Context, repo, file string) (Link, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	file = strings.TrimSpace(file)
	if repo == "" || file == "" {
		return Link{}, fmt.Errorf("仓库和文件名不能为空")
	}
	if c.Offline() {
		return Link{}, ErrOffline
	}
	u := fmt.Sprintf("%s/api/v1/models/%s/repo?Revision=master&FilePath=%s",
		apiBase, repo, url.QueryEscape(file))
	link := Link{URL: u, Headers: map[string]string{"User-Agent": userAgen}}
	if c.Token != "" {
		link.Headers["Authorization"] = "Bearer " + c.Token
	}
	return link, nil
}

// ---- 自定义动作：bulk（全部下载） ----

// bulkMaxFiles 是一次最多提交多少个文件。仓库里常有几十个分片，这个上限只为
// 拦住「把整棵树当文件列表」的实现，别让一次误点把下载队列塞爆。
const bulkMaxFiles = 200

// SetHostClient 由 ServePlugin 注入宿主通道：插件不碰磁盘，下载一律交给平台。
func (c *Client) SetHostClient(h *HostClient) { c.host = h }

// OpCaps 声明本插件的自定义动作。平台据此在仓库详情页给出「全部下载」。
func (c *Client) OpCaps() []string { return []string{"bulk"} }

// HandleOp 处理自定义动作。本期只有 bulk：把仓库里的文件逐个交给平台下载。
//
// 单个文件失败不能拖垮整件事：成功的进 jobs（带任务 id），失败的进 errors
// （带文件名与原因），两边都逐条列出来，界面才说得清「提交了几个、哪几个没成」。
func (c *Client) HandleOp(ctx context.Context, op string, args map[string]any) (PluginResp, bool) {
	if op != "bulk" {
		return PluginResp{}, false
	}
	repo := strings.Trim(strings.TrimSpace(argString(args["repo"])), "/")
	if !strings.Contains(repo, "/") {
		return OpFail("仓库名应为 组织/模型 形式"), true
	}
	all, err := c.Files(ctx, repo)
	if err != nil {
		return OpFail(err.Error()), true
	}
	picked, unknown := splitFiles(all, argStrings(args["files"]))
	if len(picked) == 0 && len(unknown) == 0 {
		return OpFail("这个仓库里没有可下载的文件"), true
	}
	if len(picked) > bulkMaxFiles {
		picked = picked[:bulkMaxFiles]
	}
	if c.host == nil {
		// 没有通道就一个文件也提交不了，这是整件事做不成，不是某个文件失败。
		return OpFail("平台没有给这个插件下载通道"), true
	}

	type item struct {
		File string `json:"file"`
		ID   string `json:"id"`
	}
	type badItem struct {
		File  string `json:"file"`
		Error string `json:"error"`
	}
	jobs := make([]item, 0, len(picked))
	fails := make([]badItem, 0, len(unknown))
	for _, name := range unknown {
		fails = append(fails, badItem{File: name, Error: "仓库里没有这个文件"})
	}
	for _, f := range picked {
		res, err := c.host.EnqueueDownload(EnqueueParams{
			Repo: repo, File: f.Path, Size: f.Size, SHA256: f.Sha256,
		})
		if err != nil {
			fails = append(fails, badItem{File: f.Path, Error: err.Error()})
			continue
		}
		jobs = append(jobs, item{File: f.Path, ID: res.ID})
	}

	out, err := json.Marshal(map[string]any{
		"repo":      repo,
		"total":     len(picked),
		"submitted": len(jobs),
		"jobs":      jobs,
		"errors":    fails,
	})
	if err != nil {
		return OpFail("提交结果不能序列化：" + err.Error()), true
	}
	return OpOKData(out), true
}

// splitFiles 按调用方给的文件名挑出要下载的文件；没给就整仓下载。
//
// 只认仓库清单里真实存在的路径：调用方给的字符串会原样变成落盘路径的一部分，
// 不核对就等于把「写哪儿」交给了请求方。对不上的名字单独回一份，
// 否则用户以为点了就下，界面上却什么都没有。
func splitFiles(all []File, want []string) (picked []File, unknown []string) {
	if len(want) == 0 {
		return all, nil
	}
	byPath := make(map[string]File, len(all))
	for _, f := range all {
		byPath[f.Path] = f
	}
	picked = make([]File, 0, len(want))
	seen := map[string]bool{}
	for _, w := range want {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		if f, ok := byPath[w]; ok {
			picked = append(picked, f)
			continue
		}
		unknown = append(unknown, w)
	}
	return picked, unknown
}

// argString 从动作参数里取一个字符串，类型不对就当没给。
func argString(v any) string {
	s, _ := v.(string)
	return s
}

// argStrings 取一组字符串参数：JSON 解出来是 []any，逐个挑字符串。
func argStrings(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
