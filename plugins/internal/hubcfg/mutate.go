package hubcfg

import "strings"

// 本文件是仓库插件列表的纯变更规则，供独立 use-hub 进程与（未来收敛的）
// use-engine 写接口共用，避免配置合并、启停与删除语义在两处漂移。
// 持久化、校验与来源进程重建由调用方在变更后统一完成。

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

// UpsertPlugin 按 ID 覆盖已安装插件的包描述字段，或在不存在时追加。
// 升级时保留用户已填配置与停用状态（只更新包元数据）；返回是否为已存在条目。
// 调用方需先填好 Dir/Kind/Entry/Name/TimeoutSec 等来自清单的字段。
func UpsertPlugin(plugins *[]Plugin, next Plugin) (replaced bool) {
	for i := range *plugins {
		if (*plugins)[i].ID != next.ID {
			continue
		}
		keptConfig := (*plugins)[i].Config
		keptDisabled := (*plugins)[i].Disabled
		if next.Config == nil {
			next.Config = map[string]string{}
		}
		if keptConfig != nil {
			// 以清单/新条目配置为底，叠加用户既有值，避免升级清空令牌。
			merged := make(map[string]string, len(next.Config)+len(keptConfig))
			for k, v := range next.Config {
				merged[k] = v
			}
			for k, v := range keptConfig {
				merged[k] = v
			}
			next.Config = merged
		}
		next.Disabled = keptDisabled
		(*plugins)[i] = next
		return true
	}
	if next.Config == nil {
		next.Config = map[string]string{}
	}
	*plugins = append(*plugins, next)
	return false
}
