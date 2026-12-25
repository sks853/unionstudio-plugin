package engine

import (
	"fmt"
	"strconv"
	"strings"
)

// 显存估算用的常数。这里只求"不必然 OOM"，不追求精确：
// 真正的分配还是 llama.cpp 说了算，我们只是提前把明显放不下的情况变得能跑。
const (
	vramOverheadMB = 640 // CUDA 上下文 + 计算缓冲的保守估计
	// 每层每 token 的 K/V 字节数：按 f16、隐藏维 2048 估（2048 × 2(K/V) × 2 字节）。
	kvBytesPerTokenPerLayer = 8192
	minFitCtx               = 2048 // 再小就没有实用价值，宁可减层走 CPU
)

// Level 是显存预留档位。只有下面五个取值，不接受任意百分比：
// 加载时先按可用显存的这个比例留出余量，剩下的才用来放权重和 KV。
type Level string

const (
	LevelNone     Level = "none"     // 0%
	LevelLoose    Level = "loose"    // 10%
	LevelNormal   Level = "normal"   // 35%
	LevelCautious Level = "cautious" // 40%
	LevelStrict   Level = "strict"   // 50%
)

var levelPercent = map[Level]int{
	LevelNone:     0,
	LevelLoose:    10,
	LevelNormal:   35,
	LevelCautious: 40,
	LevelStrict:   50,
}

var levelName = map[Level]string{
	LevelNone:     "无限制",
	LevelLoose:    "宽松",
	LevelNormal:   "正常",
	LevelCautious: "谨慎",
	LevelStrict:   "严格",
}

// ValidLevel 判断一个字符串是不是这五档之一。
func ValidLevel(s string) bool {
	_, ok := levelPercent[Level(strings.ToLower(strings.TrimSpace(s)))]
	return ok
}

// ParseLevel 把配置里的字符串转成档位；空值或未知值一律落到宽松。
func ParseLevel(s string) Level {
	l := Level(strings.ToLower(strings.TrimSpace(s)))
	if _, ok := levelPercent[l]; ok {
		return l
	}
	return LevelLoose
}

// Percent 返回这一档要预留的显存比例。
func (l Level) Percent() int {
	if p, ok := levelPercent[l]; ok {
		return p
	}
	return levelPercent[LevelLoose]
}

// Name 是给日志看的中文名。
func (l Level) Name() string {
	if n, ok := levelName[l]; ok {
		return n
	}
	return levelName[LevelLoose]
}

// Fit 是一次加载的显存预算结论。
type Fit struct {
	Known     bool      `json:"known"`      // 有没有拿到显存数据
	FreeMB    int       `json:"free_mb"`    // 判断时看到的可用显存
	ReserveMB int       `json:"reserve_mb"` // 按档位预留掉的显存
	NeedMB    int       `json:"need_mb"`    // 按请求的上下文估算的总占用
	GPULayers LayerSpec `json:"gpu_layers"` // 建议的 -ngl
	Context   int       `json:"context"`    // 建议的 -c
	Level     Level     `json:"level"`
	Degraded  bool      `json:"degraded"` // 是否降级（缩上下文或减层）
	Note      string    `json:"note"`
}

// PlanFit 依据模型体积、层数、想用的上下文、当前可用显存和预留档位，
// 给出一组能落地的参数。
//
// 策略是"宽松"的：先试图全量上 GPU；放不下就先把上下文缩到放得下的程度
// （这一步不损失 GPU 层数，最划算）；连权重都放不下才按比例减少层数，剩下的
// 交给 CPU。任何情况下都不在这里拒绝加载——能不能起来交给 llama.cpp 判断。
//
// wanted 是调用方原本的 -ngl：用户手填了具体层数就原样尊重，只回报不修改。
func PlanFit(sizeBytes int64, blocks, wantCtx int, hw Hardware, wanted LayerSpec, level Level) Fit {
	fit := Fit{
		GPULayers: wanted,
		Context:   wantCtx,
		FreeMB:    hw.VRAMFreeMB,
		Known:     hw.VRAMFreeMB > 0,
		Level:     level,
	}
	if !fit.Known {
		fit.Note = "拿不到显存数据，按原参数加载"
		return fit
	}
	if blocks <= 0 {
		blocks = 32 // 读不到层数时按常见规模估，宁可估小一点
	}
	if wantCtx <= 0 {
		wantCtx = 4096
		fit.Context = wantCtx
	}
	weightMB := float64(sizeBytes) / 1048576 * 1.05 // 权重 + 少量对齐/元数据
	kvMB := func(ctx int) float64 {
		return float64(blocks) * kvBytesPerTokenPerLayer * float64(ctx) / 1048576
	}
	// 这一档最多能动用多少显存：可用显存扣掉按档位预留的部分。
	reserveMB := float64(fit.FreeMB) * float64(level.Percent()) / 100
	capMB := float64(fit.FreeMB) - reserveMB
	fit.ReserveMB = int(reserveMB)
	fixedMB := float64(vramOverheadMB)
	needMB := int(weightMB + kvMB(wantCtx) + fixedMB)
	fit.NeedMB = needMB

	// 手填了具体层数：不擅自改，只把估算结果说出来，方便对照日志排查。
	if spec := string(wanted); spec != "" && spec != "auto" && spec != "max" {
		fit.Note = fmt.Sprintf("%s档（预留 %d%%＝%d MB）：显存 %d MB 可用、估算需要 %d MB；手填的 -ngl %s 保持不变",
			level.Name(), level.Percent(), fit.ReserveMB, fit.FreeMB, needMB, spec)
		return fit
	}

	if float64(needMB) <= capMB {
		fit.GPULayers = "max"
		fit.Note = fmt.Sprintf("%s档（预留 %d%%＝%d MB）：显存 %d MB 可用、估算需要 %d MB，全量放 GPU",
			level.Name(), level.Percent(), fit.ReserveMB, fit.FreeMB, needMB)
		return fit
	}

	// 第二步：缩上下文。层数不动，只让 KV 缓存小下来，推理速度基本不受影响。
	avail := capMB - weightMB - fixedMB
	if avail >= kvMB(minFitCtx) {
		byVRAM := int(avail * 1048576 / float64(blocks*kvBytesPerTokenPerLayer))
		if byVRAM > wantCtx {
			byVRAM = wantCtx
		}
		byVRAM = byVRAM / 1024 * 1024
		if byVRAM < minFitCtx {
			byVRAM = minFitCtx
		}
		fit.GPULayers = "max"
		fit.Context = byVRAM
		fit.Degraded = true
		fit.Note = fmt.Sprintf("%s档（预留 %d%%＝%d MB）：显存 %d MB 可用、全量需要 %d MB，上下文由 %d 收到 %d 以放下全部层",
			level.Name(), level.Percent(), fit.ReserveMB, fit.FreeMB, needMB, wantCtx, byVRAM)
		return fit
	}

	// 第三步：连权重都放不下，按比例减少 GPU 层数，其余层留在内存里跑 CPU。
	perLayer := weightMB / float64(blocks)
	budget := capMB - fixedMB - kvMB(minFitCtx)
	n := 0
	if budget > 0 && perLayer > 0 {
		n = int(budget / perLayer)
	}
	if n > blocks {
		n = blocks
	}
	if n < 0 {
		n = 0
	}
	ctx := wantCtx
	if ctx > minFitCtx {
		ctx = minFitCtx
	}
	fit.GPULayers = LayerSpec(strconv.Itoa(n))
	fit.Context = ctx
	fit.Degraded = true
	if n == 0 {
		fit.Note = fmt.Sprintf("%s档（预留 %d%%＝%d MB）：显存 %d MB 可用、全量需要 %d MB，放不下权重：改为全 CPU 推理（会慢，但能跑）",
			level.Name(), level.Percent(), fit.ReserveMB, fit.FreeMB, needMB)
	} else {
		fit.Note = fmt.Sprintf("%s档（预留 %d%%＝%d MB）：显存 %d MB 可用、全量需要 %d MB，只放得下 %d/%d 层，其余走 CPU",
			level.Name(), level.Percent(), fit.ReserveMB, fit.FreeMB, needMB, n, blocks)
	}
	return fit
}

// 每次加载都实时探一次，不做缓存：连续加载时缓存会低估已占用，
// 反而可能放过一个本来必然 OOM 的请求。
