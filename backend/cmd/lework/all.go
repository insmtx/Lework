package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ygpkg/yg-go/logs"

	"github.com/insmtx/lework/backend/internal/agentd/credential"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
)

// allOptions 汇总裸 lework 的全部输入，便于测试直接构造。
type allOptions struct {
	serve     controlplaneconfig.Config
	tokenPath string
	explicit  string
	agent     agentOverrides
}

// runAllCommand 是 runAll 的测试 seam：测试替换它即可验证 root 的接线，
// 无需真正打开存储或启动 OpenCode 子进程。
var runAllCommand = runAll

// runAll 在同一进程内启动控制面与节点 agent，直到信号取消或任一服务失败。
//
// 注册令牌只写进内存配置，日志仅打印 agent 拨打的地址，绝不输出令牌本身。
func runAll(parent context.Context, opts allOptions) error {
	token, err := controlplaneconfig.ResolveToken(opts.explicit, opts.tokenPath)
	if err != nil {
		return fmt.Errorf("resolve enrollment token: %w", err)
	}
	opts.serve.EnrollmentToken = token
	opts.serve.ServerVersion = version

	agentCfg, err := resolveAgentConfig(opts.serve, opts.agent)
	if err != nil {
		return err
	}
	// 组合模式没有 agent.yaml 路径，凭证落到平台配置目录；进程入口负责解析
	// 默认值，配置包本身无从得知入口参数。
	if agentCfg.CredentialFile == "" {
		agentCfg.CredentialFile = credential.DefaultPath("")
	}

	// 组合模式同样发布控制面地址，让本机 `lework ctl` 无参数可用；写失败
	// 只记警告，不阻塞服务启动。
	if err := servicefile.WriteControlPlane(agentCfg.ControlPlaneURL); err != nil {
		logs.Warnf("lework: publish control plane address: %s", redact(err, token))
	}

	cp, err := openControlPlane(opts.serve)
	if err != nil {
		return err
	}

	ar, err := buildAgent(parent, agentCfg)
	if err != nil {
		// 控制面已经打开存储，构造 agent 失败时必须先把资源还回去。
		_ = cp.Close()
		return err
	}

	ctx, stopSignals := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	logs.Infof("lework: agent will dial %s", agentCfg.ControlPlaneURL)

	announceStartup(os.Stdout, opts.serve)

	return runServices(ctx, []backendService{
		{name: "controlplane", run: cp.Run, close: cp.Close},
		{name: "agent", run: ar.Run, close: ar.Close},
	})
}
