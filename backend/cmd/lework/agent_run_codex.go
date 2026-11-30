package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/insmtx/lework/backend/internal/agentd/codex"
	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

// codexRuntime 是 Codex 引擎拨号前的启动信息。client/backend 只在 Run 中
// app-server 就绪并握手成功后填充。
type codexRuntime struct {
	client     *codex.Client
	backend    *codex.Backend
	supervisor *codex.Supervisor
	url        string
	token      string
}

// buildCodexRuntime 装配一个可选的 Codex app-server。禁用或二进制缺失时返回
// nil,nil：Codex 是增强项，不能阻塞 OpenCode 主路径。
func buildCodexRuntime(
	ctx context.Context,
	cfg *agentdconfig.Config,
	lookPath func(string) (string, error),
) (*codexRuntime, error) {
	binary := cfg.Codex.Binary
	if binary == "" {
		binary = "codex"
	}
	// 启用判定也走注入的 lookPath：Enabled=nil 时按二进制是否可发现，
	// 保证测试不依赖开发机 PATH。显式 false 不触发任何查找。
	if cfg.Codex.Enabled != nil && !*cfg.Codex.Enabled {
		return nil, nil
	}
	// 提前检查一次，让显式启用的配置错误在 buildAgent 阶段暴露，而不是等到
	// Run 深处；自动探测失败则直接视为未启用。
	if _, err := lookPath(binary); err != nil {
		if cfg.Codex.Enabled == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: find codex binary %q: %w", binary, err)
	}

	port := cfg.Codex.Port
	if port == 0 {
		port = 4097
	}

	candidate, err := codexTokenCandidate()
	if err != nil {
		return nil, err
	}
	tokenPath, err := servicefile.CodexTokenPath()
	if err != nil {
		return nil, fmt.Errorf("lework-agent: resolve codex token path: %w", err)
	}
	// app-server 启动时读同一个文件，所以必须在 Ensure 之前落盘。
	token, err := servicefile.LoadOrCreateCodexToken(candidate)
	if err != nil {
		return nil, fmt.Errorf("lework-agent: load codex token: %w", err)
	}

	url := fmt.Sprintf("ws://127.0.0.1:%d", port)
	sup := codex.NewSupervisor(codex.SupervisorConfig{
		Binary:    binary,
		Port:      port,
		TokenFile: tokenPath,
		Env:       envSlice(cfg.Codex.Env),
	}, nil)
	return &codexRuntime{supervisor: sup, url: url, token: token}, nil
}

// codexTokenCandidate 生成 32 字节随机 token，无填充 base64url 便于放进文件与
// 环境变量。
func codexTokenCandidate() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate codex token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
