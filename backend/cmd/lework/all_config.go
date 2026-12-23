package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	agentdconfig "github.com/insmtx/lework/backend/internal/agentd/config"
	controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"
)

// defaultWorkspaceBase 是节点工作目录的父目录。
//
// 目录按 OS 用户分层（<base>/<user>/workspace），给同一台机器上的多用户预留；
// 单用户时它就是一个普通目录。放在 /opt 下而不是用户主目录，避免默认项目
// 直接挂在 /root 这种带系统权限语义的位置。
var defaultWorkspaceBase = "/opt/lework"

// currentUsername、hostname 与 defaultAgentConfigPath 是测试 seam，
// 生产环境分别使用 os/user 与平台默认路径的实现。
var (
	currentUsername        = osUsername
	hostname               = os.Hostname
	defaultAgentConfigPath = defaultConfigPath
)

// osUsername 返回当前运行用户的名字，用于拼默认工作目录。
func osUsername() (string, error) {
	if name := strings.TrimSpace(os.Getenv("USER")); name != "" {
		return name, nil
	}
	entry, err := user.Current()
	if err != nil {
		return "", err
	}
	return entry.Username, nil
}

// defaultWorkspaceRoot 返回节点的默认工作目录。
//
// useHome 为真（本地桌面模式）时直接用用户主目录：它一定存在，也符合单人
// 桌面场景对“打开就能用”的预期；否则落到 /opt 下按用户分层，供服务端多用户使用。
func defaultWorkspaceRoot(useHome bool) (string, error) {
	if useHome {
		return os.UserHomeDir()
	}
	name, err := currentUsername()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", errors.New("current user is empty")
	}
	return filepath.Join(defaultWorkspaceBase, name, "workspace"), nil
}

// applyDefaultWorkspaceRoots 在未配置 workspace_roots 时补上默认目录。
//
// 组合模式与独立 `lework agent` 共用这里，useHome 由调用方按运行模式决定。
// 只在 /opt 默认目录的分支创建：本地模式的主目录本就存在，不该由进程创建；
// 显式配置的目录同样保持原样，不替用户创建、也不迁移已有目录。
func applyDefaultWorkspaceRoots(cfg *agentdconfig.Config, useHome bool) error {
	if cfg == nil || cfg.WorkspaceUnrestricted || len(cfg.WorkspaceRoots) > 0 {
		return nil
	}
	root, err := defaultWorkspaceRoot(useHome)
	if err != nil {
		return fmt.Errorf("determine default workspace root: %w", err)
	}
	// 默认目录在 /opt 下，首次启动通常还不存在；不建的话第一个会话就会被拒。
	if !useHome {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return fmt.Errorf("create default workspace root %s: %w", root, err)
		}
	}
	cfg.WorkspaceRoots = []string{root}
	return nil
}

// derivedNodeNameFallback 在取不到主机名时使用，保证组合模式仍能启动。
const derivedNodeNameFallback = "lework-local"

// agentOverrides 是命令行显式指定、优先级高于 agent.yaml 的字段。
//
// configPathExplicit 区分“用户显式传了 --agent-config”与“使用默认路径”：
// 前者指向不存在的文件必须报错，后者缺失时静默回退到派生默认值。
type agentOverrides struct {
	configPath         string
	configPathExplicit bool
	nodeName           string
	workspaceRoots     []string
	// base 是统一配置文件 agent: 段的结果；非空且没有显式 --agent-config 时
	// 优先于默认 agent.yaml，两者内容相同但省掉第二个文件。
	base *agentdconfig.Config
}

// resolveAgentConfig 按 k3s 风格的优先级生成节点 agent 配置：
// 命令行覆盖 > 显式 --agent-config > 默认路径的 agent.yaml（若存在）> 派生默认值。
//
// 派生阶段只补空字段，文件里显式写出的 control_plane_url 与 enrollment_token
// 会被原样保留。这是有意的产品决策：组合模式不覆盖用户已经配置好的地址与令牌。
func resolveAgentConfig(serveCfg controlplaneconfig.Config, ov agentOverrides) (*agentdconfig.Config, error) {
	cfg, err := baseAgentConfig(ov)
	if err != nil {
		return nil, err
	}

	// 只在需要派生的分支检查端口，避免干扰显式配置了 URL 的场景。
	if cfg.ControlPlaneURL == "" {
		url, err := deriveControlPlaneURL(serveCfg.ListenAddr)
		if err != nil {
			return nil, err
		}
		cfg.ControlPlaneURL = url
	}
	if cfg.EnrollmentToken == "" {
		cfg.EnrollmentToken = serveCfg.EnrollmentToken
	}
	if cfg.NodeName == "" {
		cfg.NodeName = resolveNodeName()
	}
	if !cfg.WorkspaceUnrestricted && len(cfg.WorkspaceRoots) == 0 && len(ov.workspaceRoots) == 0 {
		if err := applyDefaultWorkspaceRoots(cfg, serveCfg.Local); err != nil {
			return nil, fmt.Errorf("%w (pass --workspace-root to set it explicitly)", err)
		}
	}

	if ov.nodeName != "" {
		cfg.NodeName = ov.nodeName
	}
	if len(ov.workspaceRoots) > 0 {
		cfg.WorkspaceRoots = append([]string(nil), ov.workspaceRoots...)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("agent config: %w", err)
	}
	return cfg, nil
}

// baseAgentConfig 选择 agent 配置的来源：显式 --agent-config 优先，其次是
// 统一文件的 agent: 段，最后才看默认路径的 agent.yaml。
func baseAgentConfig(ov agentOverrides) (*agentdconfig.Config, error) {
	if !ov.configPathExplicit && ov.base != nil {
		copied := *ov.base
		copied.WorkspaceRoots = append([]string(nil), ov.base.WorkspaceRoots...)
		return &copied, nil
	}
	return loadBaseAgentConfig(ov)
}

// loadBaseAgentConfig 读取配置来源：显式路径必须成功，默认路径存在才读取，
// 都不满足时返回内置默认值。OpenCode 的默认值始终来自 agentdconfig，避免
// 在组合层复制一份。
func loadBaseAgentConfig(ov agentOverrides) (*agentdconfig.Config, error) {
	if ov.configPathExplicit {
		if ov.configPath == "" {
			return nil, errors.New("agent config path is empty")
		}
		return loadAgentConfigFile(ov.configPath)
	}

	path := ov.configPath
	if path == "" {
		path = defaultAgentConfigPath()
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := agentdconfig.Default()
			return &cfg, nil
		}
		return nil, fmt.Errorf("stat agent config %s: %w", path, err)
	}
	return loadAgentConfigFile(path)
}

// loadAgentConfigFile 读取 agent.yaml 并补充 agentd 内置默认值。
func loadAgentConfigFile(path string) (*agentdconfig.Config, error) {
	cfg, err := agentdconfig.Load(path)
	if err != nil {
		return nil, fmt.Errorf("load agent config: %w", err)
	}
	return cfg, nil
}

// loadAgentConfigWithDefaults 读取独立 agent 的配置：显式路径必须存在且带
// agent 段；默认路径缺失或只有 controlplane: 段时回退内置默认值。
//
// 独立 agent 没有配置文件也要能启动，默认值必须在进程入口补，配置包自己
// 不知道路径。
func loadAgentConfigWithDefaults(path string, explicit bool) (*agentdconfig.Config, error) {
	if explicit {
		return loadAgentConfig(path)
	}
	file, err := loadConfigFile(path, false)
	if err != nil {
		return nil, err
	}
	base, err := file.agentBase()
	if err != nil {
		return nil, err
	}
	if base != nil {
		return base, nil
	}
	// lework.yaml 存在但只有 controlplane: 段时，仍要回退默认路径的 agent.yaml，
	// 否则 serve 的配置会让同机 agent 悄悄丢失自己的 node_name 与凭证路径。
	if agentPath := defaultAgentConfigPath(); agentPath != path {
		if _, statErr := os.Stat(agentPath); statErr == nil {
			return loadAgentConfigFile(agentPath)
		}
	}
	cfg := agentdconfig.Default()
	return &cfg, nil
}

// deriveControlPlaneURL 把控制面的监听地址换算成节点 agent 拨打的 WSS 地址。
//
// 组合模式要求监听端口固定：端口为 0 时控制面会随机分配端口，agent 无法
// 通过派生地址稳定连回自身，因此直接拒绝而不是生成一个连不上的 URL。
func deriveControlPlaneURL(listenAddr string) (string, error) {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", fmt.Errorf("derive control plane url from listen address %q: %w", listenAddr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("derive control plane url from listen address %q: %w", listenAddr, err)
	}
	if n == 0 {
		return "", fmt.Errorf("--listen port must be fixed in combined mode, got %q", listenAddr)
	}
	return "ws://" + controlplaneconfig.DialAddrFor(listenAddr) + "/api/agent/connect", nil
}

// defaultAgentControlPlaneURL 是独立 agent 的默认拨号地址：指向生产控制面，
// 本机开发用 --control-plane-url 覆盖。组合模式仍按 --listen 派生。
const defaultAgentControlPlaneURL = "ws://le.ckeyer.com/api/agent/connect"

// resolveNodeName 返回本机主机名，取不到时退回固定名称。
func resolveNodeName() string {
	name, err := hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return derivedNodeNameFallback
	}
	return name
}
