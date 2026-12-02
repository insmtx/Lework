package main

import (
	"context"
	"fmt"
	"os"

	"github.com/ygpkg/yg-go/logs"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	"github.com/insmtx/lework/backend/internal/agentd/dsh"
	"github.com/insmtx/lework/backend/internal/agentd/engine"
	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
)

// dshRuntime 是 DSH 引擎拨号前的启动信息。client/backend 只在 startDsh 中
// dsh web 就绪并认证成功后填充。
type dshRuntime struct {
	supervisor *dsh.Supervisor
	// url 是构造出的 loopback 端点；token 由 dsh web 启动后经 service file 发布。
	url   string
	token string
}

// buildDshRuntime 只做探测与配置，不拉起进程。
//
// DSH 是可选增强：禁用、二进制缺失或版本不兼容时返回 nil,nil，不能阻塞
// OpenCode 主路径。显式启用时配置错误必须暴露，自动探测则视为未启用。
func buildDshRuntime(
	ctx context.Context,
	cfg *agentdconfig.Config,
	lookPath func(string) (string, error),
) (*dshRuntime, error) {
	if cfg.Dsh.Enabled != nil && !*cfg.Dsh.Enabled {
		return nil, nil
	}

	binary := cfg.Dsh.Binary
	if binary == "" {
		binary = "dsh"
	}
	resolved, err := lookPath(binary)
	if err != nil {
		if cfg.Dsh.Enabled == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: find dsh binary %q: %w", binary, err)
	}

	// 探测 lookPath 解析出的同一个可执行文件，而不是配置里的名字：注入的
	// lookPath（测试）与真实 PATH 的行为必须一致。
	compatible, reason, err := dsh.ProbeVersion(ctx, resolved)
	if err != nil {
		if cfg.Dsh.Enabled == nil {
			logs.Warnf("lework-agent: dsh disabled: %s", redact(err, cfg.EnrollmentToken))
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: probe dsh version: %w", err)
	}
	if !compatible {
		if cfg.Dsh.Enabled == nil {
			logs.Warnf("lework-agent: dsh disabled: %s", reason)
			return nil, nil
		}
		return nil, fmt.Errorf("lework-agent: dsh is not usable: %s", reason)
	}

	home := cfg.Dsh.Home
	if home == "" {
		home, err = dsh.DefaultHome()
		if err != nil {
			return nil, fmt.Errorf("lework-agent: resolve dsh home: %w", err)
		}
	}
	port := cfg.Dsh.Port
	if port == 0 {
		port = 4098
	}

	sup := dsh.NewSupervisor(dsh.SupervisorConfig{
		Binary:   binary,
		Port:     port,
		Home:     home,
		SeedFrom: cfg.Dsh.SeedFrom,
	})
	return &dshRuntime{
		supervisor: sup,
		url:        fmt.Sprintf("http://127.0.0.1:%d", port),
	}, nil
}

// startDsh 拉起 dsh web、用 service file 发布的 token 认证并启动事件后端。
// 任何失败都降级为「本节点无 DSH」，与 OpenCode 的可用性互不影响。
func (a *agentRuntime) startDsh(ctx context.Context) {
	// 重复调用直接返回；cfg/handler 缺失时也不猜，保持方法可独立调用。
	if a == nil || a.cfg == nil || a.handler == nil {
		return
	}
	if a.dsh == nil || a.dsh.supervisor == nil || a.dshBackend != nil {
		return
	}
	if _, err := a.dsh.supervisor.Ensure(ctx); err != nil {
		if ctx.Err() == nil {
			logs.Warnf("lework-agent: start dsh web: %s", redact(err, a.cfg.EnrollmentToken))
		}
		return
	}

	// service file 是 supervisor 发布端点的契约，token 只能从这里拿到。
	info, err := servicefile.ReadDsh()
	if err != nil {
		logs.Warnf("lework-agent: read dsh service endpoint: %s", redact(err, a.cfg.EnrollmentToken))
		a.abortDsh(ctx)
		return
	}

	client, err := dsh.NewClient(info.URL)
	if err != nil {
		logs.Warnf("lework-agent: build dsh client: %s", redact(err, a.cfg.EnrollmentToken, info.Token))
		a.abortDsh(ctx)
		return
	}
	if err := client.Authenticate(ctx, info.Token); err != nil {
		logs.Warnf("lework-agent: authenticate dsh: %s", redact(err, a.cfg.EnrollmentToken, info.Token))
		a.abortDsh(ctx)
		return
	}

	backend := dsh.NewBackend(client)
	if err := backend.Start(ctx); err != nil {
		_ = backend.Close()
		logs.Warnf("lework-agent: start dsh backend: %s", redact(err, a.cfg.EnrollmentToken, info.Token))
		a.abortDsh(ctx)
		return
	}

	a.dshClient = client
	a.dshBackend = backend
	// 必须在 reconnect 之前注册，hello/node.info 才能看到 dsh。
	a.handler.AddEngine(engine.DSH, backend, a.dsh.supervisor)
	logs.Infof("lework-agent: dsh engine ready")
}

// abortDsh 在握手/启动失败后停掉刚拉起的 dsh web，避免留到 Close。
func (a *agentRuntime) abortDsh(ctx context.Context) {
	if err := a.dsh.supervisor.Stop(ctx); err != nil {
		logs.Warnf("lework-agent: stop failed dsh web: %s", redact(err, a.cfg.EnrollmentToken))
	}
}

// stopDsh 关闭 backend、停止受管的 dsh web，并按 PID 静默清理发布文件。
// 可重复调用：backend/supervisor 置空或 Stop 空操作都不会报错。
func (a *agentRuntime) stopDsh() {
	if a == nil {
		return
	}
	var token string
	if a.cfg != nil {
		token = a.cfg.EnrollmentToken
	}
	if a.dshBackend != nil {
		if err := a.dshBackend.Close(); err != nil {
			logs.Warnf("lework-agent: close dsh backend: %s", redact(err, token))
		}
		a.dshBackend = nil
	}
	a.dshClient = nil
	if a.dsh != nil && a.dsh.supervisor != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := a.dsh.supervisor.Stop(ctx); err != nil {
			logs.Warnf("lework-agent: stop dsh web: %s", redact(err, token))
		}
	}
	a.unpublishDsh()
}

// unpublishDsh 只删除本进程发布的 dsh-service.json；supervisor.Stop 通常
// 已删，缺失视为正常。
func (a *agentRuntime) unpublishDsh() {
	if a == nil || a.cfg == nil {
		return
	}
	current, err := servicefile.ReadDsh()
	if err != nil || current.PID != os.Getpid() {
		return
	}
	if err := servicefile.RemoveDsh(); err != nil {
		logs.Warnf("lework-agent: remove dsh service endpoint: %s", redact(err, a.cfg.EnrollmentToken))
	}
}
