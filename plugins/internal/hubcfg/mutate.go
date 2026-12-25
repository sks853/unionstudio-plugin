package hubcfg

import "strings"

// 本文件是仓库插件列表的纯变更规则，供独立 use-hub 进程与（未来收敛的）
// use-engine 写接口共用，避免配置合并、启停与删除语义在两处漂移。
// 持久化、校验与来源进程重建由调用方在变更后统一完成。
// 安装登记（含升级保留字段）见 install.go 的 ApplyInstall。

// MergeConfig 把一次插件参数提交合并进已有配置：
//   - 键统一小写并去除首尾空白，空键忽略；
//   - 空字符串或包含 "***" 的值视为「没改动」（前端回传的是打码占位），保留原值；
//   - 其余值覆盖或新增。
//
// 返回的是新 map，不修改入参 existing。
func MergeConfig(existing map[string]string, incoming map[string]string) map[string]string {
	merged := make(map[string]string, len(existing)+len(incoming))
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range incoming {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		if v == "" || strings.Contains(v, "***") {
			continue
		}
		merged[k] = v
	}
	return merged
}

// SetDisabled 设置指定插件的停用状态；找不到 id 返回 false。
func SetDisabled(plugins *[]Plugin, id string, disabled bool) bool {
	for i := range *plugins {
		if (*plugins)[i].ID == id {
			(*plugins)[i].Disabled = disabled
			return true
		}
	}
	return false
}

// RemovePlugin 从列表删除指定插件，返回被删条目；找不到时 ok=false。
// 删除顺序保持其余条目相对次序不变。
func RemovePlugin(plugins *[]Plugin, id string) (removed Plugin, ok bool) {
	idx := -1
	for i := range *plugins {
		if (*plugins)[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Plugin{}, false
	}
	removed = (*plugins)[idx]
	*plugins = append((*plugins)[:idx], (*plugins)[idx+1:]...)
	return removed, true
}
