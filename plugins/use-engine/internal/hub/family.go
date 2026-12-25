package hub

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// 仓库名末尾表示“发布形式”的后缀：同一份权重被转成 GGUF、AWQ、FP8 等格式后
// 往往会另开一个仓库，名字只差这一段。
var fmtTails = []string{
	"-gguf", "-ggml", "-awq", "-gptq", "-fp8", "-fp16", "-bf16", "-int4", "-int8",
	"-mlx", "-bnb", "-4bit", "-8bit", "-safetensors",
}

// 末尾直接跟量化标记的情况，例如 xxx-Q4_K_M、xxx-q8_0、xxx-IQ4_XS。
var quantTail = regexp.MustCompile(`-(?:i?q\d+(?:_[a-z0-9]+)*|f16|f32)$`)

// FamilyBase 把仓库名归一成“同一个模型”的名字：
// Qwen4-35B-A3B、Qwen4-35B-A3B-GGUF、Qwen4-35B-A3B-Q4_K_M 都归到 qwen4-35b-a3b。
// 只认结尾的格式与量化标记，不猜中间的型号词，宁可少合并也不要把两个模型并成一个。
func FamilyBase(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	for {
		prev := n
		for _, s := range fmtTails {
			if strings.HasSuffix(n, s) && len(n) > len(s) {
				n = strings.TrimSuffix(n, s)
			}
		}
		if q := quantTail.FindString(n); q != "" && len(n) > len(q) {
			n = strings.TrimSuffix(n, q)
		}
		if n == prev {
			return n
		}
	}
}

// RepoFamily 返回家族名，用于按模型聚合。
// 不带组织前缀：同一份权重常被多个发布者各开一个仓库（官方 safetensors、unsloth 的 GGUF、
// 各家量化组的 FP8/AWQ），按名字聚成一条更像模型商店里的「一个模型多个下载选项」。
func RepoFamily(repo string) string {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if i := strings.Index(repo, "/"); i >= 0 && i < len(repo)-1 {
		repo = repo[i+1:]
	}
	return FamilyBase(repo)
}

// Sibling 是同一模型的另一个仓库版本。
type Sibling struct {
	Repo      string   `json:"repo"`
	GGUF      bool     `json:"gguf"`
	Downloads int64    `json:"downloads"`
	Tasks     []string `json:"tasks"`
}

// Siblings 找出与 repo 同属一个模型的其他仓库，可加载的 GGUF 排在最前。
// 用途：用户点进的是原始权重仓库时，直接告诉他这模型有哪个 GGUF 版本能下，
// 而不是让他自己回去改搜索词。
func (c *Client) Siblings(ctx context.Context, repo string) (string, []Sibling, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	i := strings.Index(repo, "/")
	if i <= 0 {
		return "", nil, fmt.Errorf("仓库名应为 组织/模型 形式")
	}
	base := FamilyBase(repo[i+1:])
	if base == "" {
		return "", nil, nil
	}

	// 同一份权重常被各发布者加上 -Strata、-NVFP4、-W4A8 之类的定制后缀另开仓库，
	// 直接按 base 搜常常只搜到同变体的原始权重；没搜到可加载的 GGUF 就再去掉结尾的词，
	// 最多退三层，把各层找到的版本合并起来。
	terms := []string{base}
	parts := strings.Split(base, "-")
	for k := 1; k <= 3 && len(parts)-k >= 2; k++ {
		terms = append(terms, strings.Join(parts[:len(parts)-k], "-"))
	}
	seen := map[string]bool{strings.ToLower(repo): true}
	out := make([]Sibling, 0, 8)
	for _, term := range terms {
		models, _, err := c.Search(ctx, term, 50, 1)
		if err != nil {
			if len(out) > 0 {
				break
			}
			return term, nil, err
		}
		collectSiblings(&out, seen, models, term)
		if hasGGUF(out) {
			break
		}
	}
	sortSiblings(out)
	if len(out) > 8 {
		out = out[:8]
	}
	return base, out, nil
}

// collectSiblings 把检索结果里与 root 同族的仓库收进 out。
func collectSiblings(out *[]Sibling, seen map[string]bool, models []Model, root string) {
	for _, m := range models {
		j := strings.Index(m.ID, "/")
		if j <= 0 {
			continue
		}
		fb := FamilyBase(m.ID[j+1:])
		if fb != root && !strings.HasPrefix(fb, root+"-") {
			continue
		}
		k := strings.ToLower(m.ID)
		if seen[k] {
			continue
		}
		seen[k] = true
		*out = append(*out, Sibling{
			Repo:      m.ID,
			GGUF:      IsGGUF(m.ID, m.Tags),
			Downloads: m.Downloads,
			Tasks:     m.Tasks,
		})
	}
}

func hasGGUF(list []Sibling) bool {
	for _, s := range list {
		if s.GGUF {
			return true
		}
	}
	return false
}

func sortSiblings(out []Sibling) {
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].GGUF != out[b].GGUF {
			return out[a].GGUF
		}
		return out[a].Downloads > out[b].Downloads
	})
}
