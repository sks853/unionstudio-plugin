package engine

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// GPUInfo 是一张显卡的显存情况。
type GPUInfo struct {
	Name        string `json:"name"`
	VRAMTotalMB int    `json:"vram_total_mb"`
	VRAMFreeMB  int    `json:"vram_free_mb"`
}

// Hardware 是本机的推理硬件概况，用来给推荐参数做依据。
type Hardware struct {
	Source      string    `json:"source"` // nvidia-smi / none
	GPUs        []GPUInfo `json:"gpus"`
	VRAMTotalMB int       `json:"vram_total_mb"`
	VRAMFreeMB  int       `json:"vram_free_mb"`
	Note        string    `json:"note,omitempty"`
}

// ProbeHardware 通过 nvidia-smi 读取显存。没有 NVIDIA 驱动时返回 source=none，
// 推荐逻辑会自动退到保守值，不会因为探测失败起不来。
func ProbeHardware() Hardware {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=name,memory.total,memory.free",
		"--format=csv,noheader,nounits")
	cmd.SysProcAttr = hideWindow()
	out, err := cmd.Output()
	if err != nil {
		return Hardware{Source: "none", Note: "没有检测到可查询的 NVIDIA 显卡，按保守值推荐"}
	}
	hw := Hardware{Source: "nvidia-smi"}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// 只切前两处逗号：显卡型号里带逗号时不会把显存数字挤到别的字段上。
		parts := strings.SplitN(line, ",", 3)
		if len(parts) < 3 {
			continue
		}
		total, err1 := strconv.Atoi(strings.TrimSpace(parts[1]))
		free, err2 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err1 != nil || err2 != nil {
			continue
		}
		g := GPUInfo{Name: strings.TrimSpace(parts[0]), VRAMTotalMB: total, VRAMFreeMB: free}
		hw.GPUs = append(hw.GPUs, g)
		hw.VRAMTotalMB += total
		hw.VRAMFreeMB += free
	}
	if len(hw.GPUs) == 0 {
		return Hardware{Source: "none", Note: "nvidia-smi 没有返回显卡信息，按保守值推荐"}
	}
	return hw
}
