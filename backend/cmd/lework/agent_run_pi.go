package main

import (
	"context"
	"fmt"

	"github.com/ygpkg/yg-go/logs"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/pi"
)

// piRuntime 是 PI 引擎的进程本地运行时。PI 没有全局常驻进程，后端按需为
// 每个会话拉起子进程，因此构造期只需要探测二进制并准备审批扩展。
type piRuntime struct {
	backend    *pi.Backend
	supervisor *pi.Supervisor
}

// buildPiRuntime 探测 PI 二进制并构造后端。
//
// PI 是可选增强：禁用、二进制缺失或版本不兼容时返回 nil,nil，不能阻塞
// OpenCode 主路径；显式启用时配置错误必须暴露。
func buildPiRuntime(
	ctx context.Context,
	cfg *agentdconfig.Config,
	lookPath func(string) (string, error),
) (*piRuntime, error) {
	if cfg.Pi.Enabled != nil && !*cfg.Pi.Enabled {
		return nil, nil
	}
	binary := cfg.Pi.Binary
	if binary == "" {
		binary = "pi"
	}
	resolved, err := lookPath(binary)
	if err != nil {
		if cfg.Pi.Enabled == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: find pi binary %q: %w", binary, err)
	}

	compatible, reason, err := pi.ProbeVersion(ctx, resolved)
	if err != nil {
		if cfg.Pi.Enabled == nil {
			logs.Warnf("lework-agent: pi disabled: %s", redact(err, cfg.EnrollmentToken))
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: probe pi version: %w", err)
	}
	if !compatible {
		if cfg.Pi.Enabled == nil {
			logs.Warnf("lework-agent: pi disabled: %s", reason)
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: pi is not usable: %s", reason)
	}

	extensionPath, err := pi.EnsureExtension()
	if err != nil {
		return nil, fmt.Errorf("lework-agent: prepare pi approval extension: %w", err)
	}
	sessionDir := cfg.Pi.SessionDir
	if sessionDir == "" {
		sessionDir, err = pi.DefaultSessionDir()
		if err != nil {
			return nil, fmt.Errorf("lework-agent: resolve pi session dir: %w", err)
		}
	}
	backend, err := pi.NewBackend(pi.Config{
		Binary:        resolved,
		SessionDir:    sessionDir,
		ExtensionPath: extensionPath,
		Env:           envSlice(cfg.Pi.Env),
	})
	if err != nil {
		return nil, fmt.Errorf("lework-agent: build pi backend: %w", err)
	}
	return &piRuntime{backend: backend, supervisor: pi.NewSupervisor()}, nil
}

// stopPi 关闭所有 PI 会话子进程。可重复调用。
func (a *agentRuntime) stopPi() {
	if a == nil || a.pi == nil {
		return
	}
	var token string
	if a.cfg != nil {
		token = a.cfg.EnrollmentToken
	}
	if a.pi.backend != nil {
		if err := a.pi.backend.Close(); err != nil {
			logs.Warnf("lework-agent: close pi backend: %s", redact(err, token))
		}
	}
	a.pi = nil
}
