package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// resetPasswordMinLength 与注册、改密的规则保持一致。
const resetPasswordMinLength = 8

// resetUserPassword 重设账号密码并吊销其全部会话。
//
// 管理员 CLI 是部署级能力：这里不做「谁能重置谁」的判断，OS/数据库访问权限
// 就是边界。返回账号供命令输出确认信息；密码本身不再出现在任何返回值里。
func resetUserPassword(ctx context.Context, st *store.Store, email, newPassword string) (store.User, error) {
	if strings.TrimSpace(email) == "" {
		return store.User{}, errors.New("email is required")
	}
	if len(newPassword) < resetPasswordMinLength {
		return store.User{}, fmt.Errorf("password must be at least %d characters", resetPasswordMinLength)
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
	if err := st.UpdateUserPassword(ctx, user.ID, hash); err != nil {
		return store.User{}, fmt.Errorf("update password for %q: %w", user.Email, err)
	}
	// 重置意味着旧密码可能已泄露：所有设备都必须重新登录。
	if err := st.DeleteUserSessions(ctx, user.ID); err != nil {
		return store.User{}, fmt.Errorf("revoke sessions for %q: %w", user.Email, err)
	}
	return user, nil
}
