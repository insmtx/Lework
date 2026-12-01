package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	appconfig "github.com/insmtx/lework/backend/config"
	"github.com/insmtx/lework/backend/internal/controlplane/authn"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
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

// newServeResetPasswordCommand 构造 `serve reset-password`。
//
// 只依赖 PostgreSQL：重置密码不碰事件总线，要求 NATS 只会让运维在集群故障时
// 连密码都改不了。openStore 是测试接缝，生产固定传 store.OpenPostgres。
func newServeResetPasswordCommand(openStore func(appconfig.DatabaseConfig) (*store.Store, error)) *cobra.Command {
	cfg := controlplaneconfig.Default()
	tokenFile := defaultTokenFile()
	databaseURL := ""
	password := ""

	cmd := &cobra.Command{
		Use:   "reset-password <email>",
		Short: "Reset a control plane account password",
		Long: `Reset any account password from the server host.

The account is looked up by email. Its existing sessions are revoked, so every
device must sign in again with the new password. This command needs PostgreSQL
only; it does not connect to NATS.

Pass --password for scripts, or omit it to be prompted without echo.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("config")
			file, err := loadConfigFile(path, cmd.Flags().Changed("config"))
			if err != nil {
				return err
			}
			file.applyControlPlane(&cfg, &tokenFile, cmd.Flags().Changed)
			applyClusterFlags(&cfg, "", databaseURL, cmd.Flags().Changed)
			if cfg.Database == nil || strings.TrimSpace(cfg.Database.URL) == "" {
				return errors.New("database url is required (--database-url or database.url in --config)")
			}

			newPassword := password
			if newPassword == "" {
				newPassword, err = readResetPassword(cmd)
				if err != nil {
					return err
				}
			}

			st, err := openStore(*cfg.Database)
			if err != nil {
				return fmt.Errorf("open control plane store: %w", err)
			}
			defer func() { _ = st.Close() }()

			user, err := resetUserPassword(cmd.Context(), st, args[0], newPassword)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "password reset for %s\n", user.Email)
			return err
		},
	}
	cmd.Flags().StringVar(&databaseURL, "database-url", "", "PostgreSQL URL (defaults to database.url in --config)")
	cmd.Flags().StringVar(&password, "password", "", "new password; omit to be prompted without echo")
	cmd.Flags().Lookup("password").DefValue = ""
	return cmd
}

// readResetPassword 在终端隐藏输入；非 TTY（脚本/管道）退化为读一行。
func readResetPassword(cmd *cobra.Command) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), "New password: ")
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		_, _ = fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		return string(raw), nil
	}
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}
