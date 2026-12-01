package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	appconfig "github.com/insmtx/lework/backend/config"
	"github.com/insmtx/lework/backend/internal/controlplane/accounts"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
	"github.com/insmtx/lework/backend/internal/controlplane/store"
)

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

			user, err := accounts.ResetPassword(cmd.Context(), st, args[0], newPassword)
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
