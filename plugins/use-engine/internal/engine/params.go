package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Params 是可以按模型调整的加载参数。
// 指针字段为 nil 表示"没有指定"，交给推荐值或 llama.cpp 默认。
type Params struct {
	Context       int       `json:"context"`        // -c，总上下文
	GPULayers     LayerSpec `json:"gpu_layers"`     // -ngl：auto / max / 数字
	Parallel      int       `json:"parallel"`       // -np，并发槽位
	Batch         int       `json:"batch"`          // -b，prompt 批大小
	UBatch        int       `json:"ubatch"`         // -ub，物理批上限
	FlashAttn     string    `json:"flash_attn"`     // -fa：auto / on / off
	CacheTypeK    string    `json:"cache_type_k"`   // --cache-type-k
	CacheTypeV    string    `json:"cache_type_v"`   // --cache-type-v
	Temperature   *float64  `json:"temperature"`    // --temp
	TopP          *float64  `json:"top_p"`          // --top-p
	TopK          *int      `json:"top_k"`          // --top-k
	MinP          *float64  `json:"min_p"`          // --min-p
	RepeatPenalty *float64  `json:"repeat_penalty"` // --repeat-penalty
	Seed          *int      `json:"seed"`           // --seed，-1 表示随机
	MMProj        string    `json:"mmproj"`         // --mmproj，多模态视觉投影
	ExtraArgs     string    `json:"extra_args"`     // 追加到命令行的原始参数
}

// LayerSpec 是 -ngl 的取值：auto / max / 具体层数。
// 既接受 "24" 也接受 24，避免调用方传数字时被整段判成"JSON 不合法"。
type LayerSpec string

// UnmarshalJSON 同时接受 "24" 和 24 两种写法，空值与 null 归一成空串。
func (s *LayerSpec) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = LayerSpec(strings.TrimSpace(v))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = LayerSpec(n.String())
	return nil
}

// KV 类型允许取值。
var cacheTypes = map[string]bool{
	"f16": true, "f32": true, "q8_0": true, "q5_1": true, "q5_0": true,
	"q4_1": true, "q4_0": true, "iq4_nl": true, "bf16": true,
}

func f64(v float64) *float64 { return &v }
func iptr(v int) *int        { return &v }

// Recommend 依据模型体积、层数与可用显存给出一组推荐参数。
// sizeBytes 是模型文件大小，blocks 是 transformer 层数，trainCtx 是训练上下文上限。
func Recommend(sizeBytes int64, blocks, trainCtx int, hw Hardware) Params {
	if blocks <= 0 {
		blocks = 32
	}
	if trainCtx <= 0 {
		trainCtx = 32768
	}
	// 每 token 的 KV 开销：每层 K/V 各 n_embd 个半精度元素，
	// 这里用 2048 维的通用估计，与界面上的估算口径保持一致。
	kvPerToken := float64(blocks) * 8192
	sizeMB := float64(sizeBytes) / 1048576

	p := Params{
		GPULayers:     LayerSpec("auto"),
		Parallel:      1,
		Batch:         512,
		UBatch:        128,
		FlashAttn:     "auto",
		CacheTypeK:    "f16",
		CacheTypeV:    "f16",
		Temperature:   f64(0.7),
		TopP:          f64(0.9),
		TopK:          iptr(40),
		MinP:          f64(0.05),
		RepeatPenalty: f64(1.1),
		Seed:          iptr(-1),
	}

	usable := float64(hw.VRAMFreeMB) - sizeMB - 640 // 给驱动和其他进程留余量
	if hw.VRAMFreeMB <= 0 {
		// 拿不到显存信息：保守一点，全部交给 llama.cpp 判断。
		p.Context = clampCtx(minInt(trainCtx, 4096), 2048)
		return p
	}
	if usable <= 0 {
		// 显存放不下权重：不卸载层，只留小上下文，靠 CPU+内存跑。
		p.Context = clampCtx(minInt(trainCtx, 4096), 2048)
		return p
	}

	p.GPULayers = "max"
	maxByVRAM := int(usable * 1048576 / kvPerToken)
	p.Context = clampCtx(minInt(minInt(trainCtx, 32768), maxByVRAM), 2048)

	switch {
	case usable >= 6144:
		p.Batch, p.UBatch = 2048, 512
	case usable >= 2048:
		p.Batch, p.UBatch = 1024, 256
	default:
		p.Batch, p.UBatch = 512, 128
	}
	if usable < 2048 {
		p.CacheTypeK, p.CacheTypeV = "q8_0", "q8_0"
	}
	return p
}

func clampCtx(v, floor int) int {
	if v < floor {
		return floor
	}
	if v > 1048576 {
		return 1048576
	}
	return v / 1024 * 1024
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// FindMMProj 在模型同目录里找一个视觉投影文件；只有唯一命中时才自动带出，
// 目录里有多个 mmproj 时让用户自己选，避免猜错。
func FindMMProj(modelPath string) string {
	dir := filepath.Dir(modelPath)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var hits []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasSuffix(name, ".gguf") && strings.Contains(name, "mmproj") {
			hits = append(hits, filepath.Join(dir, e.Name()))
		}
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return ""
}

// Normalize 校验并补齐参数，返回改造后的副本。
func (p Params) Normalize(modelPath string) (Params, error) {
	if p.Context < 0 || p.Context > 1048576 {
		return p, errors.New("上下文长度必须在 0..1048576 之间")
	}
	if p.Parallel <= 0 {
		p.Parallel = 1
	}
	if p.Parallel > 64 {
		return p, errors.New("并行数必须在 1..64 之间")
	}
	if p.GPULayers == "" {
		p.GPULayers = "auto"
	}
	p.GPULayers = LayerSpec(strings.ToLower(string(p.GPULayers)))
	switch p.GPULayers {
	case "auto", "max":
	default:
		if n, err := strconv.Atoi(string(p.GPULayers)); err != nil || n < 0 || n > 999 {
			return p, errors.New("GPU 层数只能是 auto、max 或 0..999 的数字")
		}
	}
	if p.Batch < 0 || p.Batch > 8192 {
		return p, errors.New("批大小必须在 0..8192 之间")
	}
	if p.UBatch < 0 || p.UBatch > 8192 {
		return p, errors.New("物理批上限必须在 0..8192 之间")
	}
	if p.Batch > 0 && p.UBatch > p.Batch {
		return p, fmt.Errorf("物理批上限（%d）不能大于批大小（%d）", p.UBatch, p.Batch)
	}
	switch strings.ToLower(p.FlashAttn) {
	case "", "auto", "on", "off":
		p.FlashAttn = strings.ToLower(p.FlashAttn)
	default:
		return p, errors.New("flash-attn 只能是 auto、on 或 off")
	}
	for _, ct := range []struct {
		name string
		val  *string
	}{{"cache_type_k", &p.CacheTypeK}, {"cache_type_v", &p.CacheTypeV}} {
		v := strings.ToLower(strings.TrimSpace(*ct.val))
		if v == "" {
			v = "f16"
		}
		if !cacheTypes[v] {
			return p, fmt.Errorf("%s 不支持取值 %q", ct.name, v)
		}
		*ct.val = v
	}
	if p.Temperature != nil && (*p.Temperature < 0 || *p.Temperature > 2) {
		return p, errors.New("温度必须在 0..2 之间")
	}
	if p.TopP != nil && (*p.TopP < 0 || *p.TopP > 1) {
		return p, errors.New("top-p 必须在 0..1 之间")
	}
	if p.TopK != nil && (*p.TopK < 0 || *p.TopK > 1000) {
		return p, errors.New("top-k 必须在 0..1000 之间")
	}
	if p.MinP != nil && (*p.MinP < 0 || *p.MinP > 1) {
		return p, errors.New("min-p 必须在 0..1 之间")
	}
	if p.RepeatPenalty != nil && (*p.RepeatPenalty < 0 || *p.RepeatPenalty > 3) {
		return p, errors.New("重复惩罚必须在 0..3 之间")
	}
	if p.Seed != nil && *p.Seed < -1 {
		return p, errors.New("seed 必须是 -1 或非负整数")
	}
	p.MMProj = strings.TrimSpace(p.MMProj)
	if p.MMProj != "" {
		abs, err := filepath.Abs(p.MMProj)
		if err != nil {
			return p, errors.New("视觉投影文件路径非法")
		}
		if !strings.EqualFold(filepath.Ext(abs), ".gguf") {
			return p, errors.New("视觉投影文件必须是 .gguf")
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return p, fmt.Errorf("视觉投影文件不存在: %s", abs)
		}
		p.MMProj = abs
	}
	p.ExtraArgs = strings.TrimSpace(p.ExtraArgs)
	return p, nil
}

// gpuAllLayers 是 -ngl 的「全部卸载」取值：llama.cpp 用大于层数的数表示不限。
const gpuAllLayers = "999"

// buildArgs 把参数翻译成 llama-server 的命令行。
func buildArgs(inst *Instance, p Params, port int) []string {
	args := []string{
		"-m", inst.ModelPath,
		"-np", strconv.Itoa(p.Parallel),
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		// llama-server 默认拿模型文件的绝对路径当模型名，客户端看到的
		// 就是一串路径；这里把名字显式告诉它，用的是模型自己的名字
		// （文件名去掉扩展名），不额外起第二个名字。
		"--alias", inst.ModelName,
	}
	// 0 表示「不指定」，交给 llama.cpp 自己的默认值；写成 -c 0 会被当成零上下文。
	if p.Context > 0 {
		args = append(args, "-c", strconv.Itoa(p.Context))
	}
	switch p.GPULayers {
	case "max":
		args = append(args, "-ngl", gpuAllLayers)
	case "auto", "":
	default:
		args = append(args, "-ngl", string(p.GPULayers))
	}
	if p.Batch > 0 {
		args = append(args, "-b", strconv.Itoa(p.Batch))
	}
	if p.UBatch > 0 {
		args = append(args, "-ub", strconv.Itoa(p.UBatch))
	}
	if p.FlashAttn == "on" || p.FlashAttn == "off" {
		args = append(args, "-fa", p.FlashAttn)
	}
	if p.CacheTypeK != "" && p.CacheTypeK != "f16" {
		args = append(args, "--cache-type-k", p.CacheTypeK)
	}
	if p.CacheTypeV != "" && p.CacheTypeV != "f16" {
		args = append(args, "--cache-type-v", p.CacheTypeV)
	}
	if p.MMProj != "" {
		args = append(args, "--mmproj", p.MMProj)
	}
	if p.Temperature != nil {
		args = append(args, "--temp", formatFloat(*p.Temperature))
	}
	if p.TopP != nil {
		args = append(args, "--top-p", formatFloat(*p.TopP))
	}
	if p.TopK != nil {
		args = append(args, "--top-k", strconv.Itoa(*p.TopK))
	}
	if p.MinP != nil {
		args = append(args, "--min-p", formatFloat(*p.MinP))
	}
	if p.RepeatPenalty != nil {
		args = append(args, "--repeat-penalty", formatFloat(*p.RepeatPenalty))
	}
	if p.Seed != nil {
		args = append(args, "--seed", strconv.Itoa(*p.Seed))
	}
	if p.ExtraArgs != "" {
		args = append(args, splitArgs(p.ExtraArgs)...)
	}
	return args
}

// splitArgs 按空白拆分追加参数，但成对引号里的空格不拆：
// --lora "<适配器目录>/a.bin" 必须是一段，不能被拆成两段。
// 引号本身不进参数；没有配对的引号按普通字符处理，不让一次手滑吞掉后面全部内容。
func splitArgs(s string) []string {
	var (
		out   []string
		cur   strings.Builder
		quote byte
		has   bool
	)
	flush := func() {
		if has {
			out = append(out, cur.String())
			cur.Reset()
			has = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			has = true
		case c == '"' || c == '\'':
			quote = c
			has = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		default:
			cur.WriteByte(c)
			has = true
		}
	}
	flush()
	return out
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
