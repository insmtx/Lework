package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

// ErrInvalidRegistration 表示注册输入不满足账号创建规则（空邮箱或密码过短）。
var ErrInvalidRegistration = errors.New("invalid registration input")

// RegisterInput 是一次自助注册所需的输入与会话有效期。
type RegisterInput struct {
	Email      string
	Password   string
	UserAgent  string
	SessionTTL time.Duration
}

// RegisterResult 是注册成功后返回的账号信息与明文会话令牌。
type RegisterResult struct {
	User         store.User
	SessionToken string
}

// ValidateRegistration 校验创建账号的输入，返回去掉首尾空格的邮箱。
func ValidateRegistration(email, password string) (string, error) {
	trimmed := strings.TrimSpace(email)
	if trimmed == "" {
		return "", fmt.Errorf("%w: email is required", ErrInvalidRegistration)
	}
	if len(password) < MinPasswordLength {
		return "", fmt.Errorf("%w: password must be at least %d characters", ErrInvalidRegistration, MinPasswordLength)
	}
	return trimmed, nil
}

// Register 按开放注册规则创建普通账号并签发一条会话。
//
// 建号与会话在同一事务里落库；错误信息不包含密码。
func Register(ctx context.Context, st *store.Store, input RegisterInput) (RegisterResult, error) {
	email, err := ValidateRegistration(input.Email, input.Password)
	if err != nil {
		return RegisterResult{}, err
	}

	if _, found, err := st.UserByEmail(ctx, email); err != nil {
		return RegisterResult{}, fmt.Errorf("look up user %q: %w", email, err)
	} else if found {
		return RegisterResult{}, fmt.Errorf("%w: %q", store.ErrEmailTaken, email)
	}

	hash, err := authn.HashPassword(input.Password)
	if err != nil {
		return RegisterResult{}, fmt.Errorf("hash password: %w", err)
	}
	raw, tokenHash, err := authn.NewToken()
	if err != nil {
		return RegisterResult{}, fmt.Errorf("generate session token: %w", err)
	}

	user, _, err := st.CreateUserWithSession(ctx, store.User{
		Email:        email,
		PasswordHash: hash,
		Role:         "user",
		Status:       "active",
	}, tokenHash, input.UserAgent, input.SessionTTL)
	if err != nil {
		return RegisterResult{}, fmt.Errorf("create user %q: %w", email, err)
	}
	return RegisterResult{User: user, SessionToken: raw}, nil
}
