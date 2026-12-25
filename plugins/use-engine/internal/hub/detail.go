package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// Detail 是检索页右侧详情面板需要的全部信息，一次请求从魔搭详情接口取回。
// 里面已经带了每个量化的总大小和文件清单，正好对应界面上的量化下拉
// “Download Options” 下拉，不用再单独查 repo/files。
type Detail struct {
	Repo        string `json:"repo"`
	DisplayName string `json:"display_name"`
	// Homepage 是仓库在那家社区上的网页地址；插件来源可选提供，没有就不显示外链。
	Homepage    string   `json:"homepage,omitempty"`
	ChineseName string   `json:"chinese_name"`
	Description string   `json:"description"`
	NickName    string   `json:"nick_name"`
	OrgName     string   `json:"org_name"`
	OrgFullName string   `json:"org_full_name"`
	Avatar      string   `json:"avatar"`
	Downloads   int64    `json:"downloads"`
	Stars       int64    `json:"stars"`
	UpdatedAt   int64    `json:"updated_at"`
	License     string   `json:"license"`
	Arch        string   `json:"arch"`
	Format      string   `json:"format"`
	StorageSize int64    `json:"storage_size"`
	Certified   bool     `json:"certified"`
	Tags        []string `json:"tags"`
	Tasks       []string `json:"tasks"`
	BaseModels  []string `json:"base_models"`
	Quants      []Quant  `json:"quants"`
	Readme      string   `json:"readme"`
	// Siblings 是同一模型的其他仓库版本，详情一起带回来，
	// 界面打开就能换版本，不用再发一次请求。
	Siblings []Sibling `json:"siblings,omitempty"`
}

// Quant 是一个量化档位（Q4_K_M 等），带上该档位的所有分片。
type Quant struct {
	Name  string  `json:"name"`
	Size  int64   `json:"size"`
	Files []QFile `json:"files"`
	key   string
}

// QFile 是量化档位里的一个文件。
type QFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

const maxReadme = 200 << 10

// Detail 拉取一个仓库的详情。
func (c *Client) Detail(ctx context.Context, repo string) (*Detail, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" || !strings.Contains(repo, "/") {
		return nil, fmt.Errorf("仓库名不合法: %s", repo)
	}
	parts := strings.Split(repo, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	u := fmt.Sprintf("%s/api/v1/models/%s", apiBase, strings.Join(parts, "/"))

	resp, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("详情接口返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}

	var raw struct {
		Code int `json:"Code"`
		Data struct {
			Description     string   `json:"Description"`
			Downloads       int64    `json:"Downloads"`
			Stars           int64    `json:"Stars"`
			LastUpdatedTime int64    `json:"LastUpdatedTime"`
			License         string   `json:"License"`
			Tags            []string `json:"Tags"`
			NickName        string   `json:"NickName"`
			ChineseName     string   `json:"ChineseName"`
			ReadMeContent   string   `json:"ReadMeContent"`
			StorageSize     int64    `json:"StorageSize"`
			BaseModel       []string `json:"BaseModel"`
			Libraries       []string `json:"Libraries"`
			IsCertification any      `json:"IsCertification"`
			Tasks           []struct {
				Name        string `json:"Name"`
				ChineseName string `json:"ChineseName"`
			} `json:"Tasks"`
			Organization struct {
				Name            string `json:"Name"`
				FullName        string `json:"FullName"`
				Avatar          string `json:"Avatar"`
				IsCertification string `json:"IsCertification"`
			} `json:"Organization"`
			ModelInfos map[string]struct {
				Architecture string `json:"architecture"`
				GGUFList     []struct {
					KeyName       string `json:"key_name"`
					Quantized     string `json:"quantized"`
					FileSizeTotal int64  `json:"file_size_total"`
					FileInfo      []struct {
						Name string `json:"name"`
						Size int64  `json:"size"`
					} `json:"file_info"`
				} `json:"gguf_file_list"`
			} `json:"ModelInfos"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析详情失败: %w", err)
	}
	if raw.Code != 200 {
		return nil, fmt.Errorf("详情接口返回 code %d", raw.Code)
	}
	d := raw.Data

	out := &Detail{
		Repo:        repo,
		Homepage:    fmt.Sprintf("%s/models/%s", apiBase, strings.Join(parts, "/")),
		DisplayName: d.ChineseName,
		ChineseName: d.ChineseName,
		Description: strings.TrimSpace(d.Description),
		NickName:    d.NickName,
		OrgName:     d.Organization.Name,
		OrgFullName: d.Organization.FullName,
		Avatar:      d.Organization.Avatar,
		Downloads:   d.Downloads,
		Stars:       d.Stars,
		UpdatedAt:   d.LastUpdatedTime,
		License:     d.License,
		StorageSize: d.StorageSize,
		Tags:        d.Tags,
		BaseModels:  d.BaseModel,
	}
	if out.DisplayName == "" {
		if i := strings.LastIndex(repo, "/"); i >= 0 {
			out.DisplayName = repo[i+1:]
		}
	}
	if d.Organization.IsCertification != "" || d.IsCertification != nil {
		out.Certified = true
	}
	for _, l := range d.Libraries {
		if strings.EqualFold(l, "gguf") {
			out.Format = "GGUF"
		}
	}
	for _, t := range d.Tasks {
		if t.Name != "" {
			out.Tasks = append(out.Tasks, t.Name)
		}
	}
	if g, ok := d.ModelInfos["gguf"]; ok {
		out.Format = "GGUF"
		out.Arch = g.Architecture
		for _, q := range g.GGUFList {
			item := Quant{Name: q.Quantized, Size: q.FileSizeTotal, key: q.KeyName}
			for _, f := range q.FileInfo {
				item.Files = append(item.Files, QFile{Name: f.Name, Size: f.Size})
			}
			if item.Name == "" {
				item.Name = "未知"
			}
			out.Quants = append(out.Quants, item)
		}
	}
	if len(out.Quants) == 0 && out.Format == "GGUF" {
		// 个别仓库没登记 gguf_file_list，让前端退回 repo/files 列表。
		out.Format = "GGUF"
	}
	readme := d.ReadMeContent
	if len(readme) > maxReadme {
		readme = readme[:maxReadme] + "\n\n…（README 过长已截断）"
	}
	out.Readme = readme
	return out, nil
}
