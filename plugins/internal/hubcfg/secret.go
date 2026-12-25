package hubcfg

import "strings"

// 凭据字段识别与脱敏：按配置项名字判断，不要求插件作者额外声明。
// 独立成纯函数供列表回显、整表保存与逐键合并共用，避免识别词表漂移。

// secretMarkers 是命中即视为凭据的字段名片段（小写子串匹配）。
var secretMarkers = []string{"token", "key", "secret", "password", "passwd", "credential"}

// IsSecretKey 判断某个配置项是否为凭据（大小写不敏感的子串匹配）。
func IsSecretKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range secretMarkers {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// MaskSecret 只露末四位：够用户确认「填的是哪把钥匙」，不足以泄露完整值。
// 空串原样返回；长度不超过 4 时不暴露任何片段。
func MaskSecret(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}
