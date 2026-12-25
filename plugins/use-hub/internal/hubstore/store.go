// Package hubstore 负责独立 use-hub 进程自己的仓库配置文件 hub.json。
//
// 拆分过渡期 use-engine 仍把同构字段放在扁平 engine.json 里；本包只服务
// use-hub 的独立数据目录（US_DATA_DIR），字段名与 engine.json 的 hub 段一致，
// 便于未来共享目录或一次性迁移。清洗、种子、认领与校验规则全部复用 hubcfg，
// 这里只负责文件读写、原子替换与种子编排。
package hubstore

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"unionstudio-plugin/plugins/internal/hubcfg"
)

// FileName 是 use-hub 数据目录下的配置文件名。
const FileName = "hub.json"

// DefaultSourceExe 是随组装产物发布的默认来源可执行文件名（命令形态回退用）。
const DefaultSourceExe = "unionstudio-hub-modelscope.exe"

// Settings 是 hub.json 的全部内容；JSON 键与 use-engine engine.json 的 hub 段相同。
type Settings struct {
	// Default 是默认来源 id；空表示由界面取列表第一个。
	Default string `json:"hub_default"`
	// Plugins 是容器与来源条目。
	Plugins []hubcfg.Plugin `json:"hub_plugins"`
	// Seeded 记录默认来源是否已种过（删除后不自动加回）。
	Seeded bool `json:"hub_seeded"`
	// CoreSeeded 记录默认容器是否已种过。
	CoreSeeded bool `json:"hub_core_seeded"`

	// LegacyToken 仅用于读取更老版本的顶层令牌，读到后迁入来源配置且不再写出。
	LegacyToken string `json:"modelscope_token,omitempty"`
}

// Path 返回配置文件完整路径。
func Path(dir string) string { return filepath.Join(dir, FileName) }

// Load 读取 hub.json；文件不存在时返回一份已初始化的空设置。
// 读取后会做旧令牌迁移、老条目认领与归一化，但不回写；调用方可据需要 Save。
func Load(dir string) (*Settings, error) {
	s := &Settings{Plugins: []hubcfg.Plugin{}}
	b, err := os.ReadFile(Path(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	// 容忍 UTF-8 BOM 与纯空白文件（手工建空文件不应让进程起不来）。
	text := strings.TrimPrefix(string(b), "\ufeff")
	if strings.TrimSpace(text) == "" {
		return s, nil
	}
	if err := json.Unmarshal([]byte(text), s); err != nil {
		return s, err
	}
	if s.LegacyToken != "" {
		hubcfg.MigrateTopLevelToken(s.Plugins, s.LegacyToken)
		s.LegacyToken = ""
	}
	hubcfg.MigrateAllTokens(s.Plugins)
	hubcfg.AdoptPluginDirs(&s.Plugins, dir)
	hubcfg.NormalizeSelection(&s.Plugins, &s.Default)
	return s, nil
}

// Save 归一化后原子写入，避免断电留下半个文件。
func (s *Settings) Save(dir string) error {
	hubcfg.NormalizeSelection(&s.Plugins, &s.Default)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := Path(dir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path(dir))
}

// Seed 按「先容器、后默认来源」的顺序执行一次性种子登记，返回是否有变化
// 需要落盘。随包插件文件（plugins/<id>/）与可执行文件由组装/释放流程负责，
// 这里只登记配置；缺来源包时回退为命令形态，缺容器包时只置种子标志。
func (s *Settings) Seed(dir, exeName string) bool {
	changed := false
	if hubcfg.SeedContainer(&s.Plugins, &s.CoreSeeded, dir) {
		changed = true
	}
	if hubcfg.SeedDefaultSource(&s.Plugins, &s.Seeded, &s.Default, dir, exeName) {
		changed = true
	}
	return changed
}
