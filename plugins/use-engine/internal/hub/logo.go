package hub

import (
	"context"
	"fmt"
	"strings"
)

// OrgAvatar 取发布方（组织或用户）的商标地址。
//
// 检索接口本身不带头像，头像只挂在模型详情里，所以先按组织名搜一个它的仓库，
// 再取那个仓库的详情。调用方负责缓存——同一个组织只该问一次。
func (c *Client) OrgAvatar(ctx context.Context, owner string) (string, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" || strings.ContainsAny(owner, `/\?&= `) {
		return "", fmt.Errorf("组织名不合法")
	}
	list, _, err := c.Search(ctx, owner, 30, 1)
	if err != nil {
		return "", err
	}
	for _, m := range list {
		i := strings.Index(m.ID, "/")
		if i <= 0 || !strings.EqualFold(m.ID[:i], owner) {
			continue
		}
		d, err := c.Detail(ctx, m.ID)
		if err != nil {
			continue
		}
		if strings.TrimSpace(d.Avatar) != "" {
			return d.Avatar, nil
		}
	}
	return "", fmt.Errorf("没有找到 %s 的商标", owner)
}
