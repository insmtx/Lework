// Package accounts 承载控制面账号的领域操作。
//
// 放在 controlplane 下而不是 cmd 里：进程入口只做 cobra 与配置装配，
// 密码策略和「改密 + 吊销会话」的顺序属于业务规则。
package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// MinPasswordLength 是账号密码的下限，与注册、自助改密保持一致。
const MinPasswordLength = 8

// ResetPassword 重设账号密码并吊销其全部会话。
//
// 管理员 CLI 是部署级能力：这里不做「谁能重置谁」的判断，OS/数据库访问权限
// 就是边界。返回账号供命令输出确认信息；密码本身不再出现在任何返回值里。
func ResetPassword(ctx context.Context, st *store.Store, email, newPassword string) (store.User, error) {
	if strings.TrimSpace(email) == "" {
		return store.User{}, errors.New("email is required")
	}
	if len(newPassword) < MinPasswordLength {
		return store.User{}, fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}

	user, found, err := st.UserByEmail(ctx, email)
	if err != nil {
		return store.User{}, fmt.Errorf("look up user %q: %w", email, err)
	}
	if !found {
		return store.User{}, fmt.Errorf("user %q: %w", email, store.ErrUserNotFound)
	}

	hash, err := authn.HashPassword(newPassword)
	if err != nil {
		return store.User{}, fmt.Errorf("hash new password: %w", err)
	}
	if err := st.ResetUserPassword(ctx, user.ID, hash); err != nil {
		return store.User{}, fmt.Errorf("reset password for %q: %w", user.Email, err)
	}
	return user, nil
}
