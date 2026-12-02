package dsh

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/insmtx/lework/backend/internal/agentd/servicefile"
	"github.com/insmtx/lework/backend/internal/agentd/supervisor"
)

// dsh web 的就绪标记与监听地址。其它输出行一律忽略，只有带这个前缀的行
// 才被当作可连接的端点。
const (
	defaultBinary    = "dsh"
	defaultPort      = 4098
	dshHost          = "127.0.0.1"
	readyPrefix      = "dsh web: "
	defaultReadiness = 30 * time.Second
	stopTimeout      = 5 * time.Second
	stderrLimit      = 4096
)

// modeManaged 表示 supervisor 自己拉起的子进程正在服务；本实现从不附着到
// 用户已启动的 DSH，因此不会出现 attached。
const modeManaged = "managed"

// SupervisorConfig 描述 supervisor 可以拉起的 dsh web 进程。
type SupervisorConfig struct {
	// Binary 是 dsh 可执行文件的名字或绝对路径。
	Binary string
	// Port 是 dsh web 监听的本地端口。
	Port int
	// Home 是 DSH_HOME；为空时使用 DefaultHome。
	Home string
	// SeedFrom 是首次启动时复制的配置目录；为空跳过播种。
	SeedFrom string
	// Env 是追加到子进程环境的 KEY=VALUE。
	Env []string
}

// Supervisor 串行化 dsh web 的启动。所有操作共用同一把锁，因此并发 Ensure
// 不会竞态出两个进程。
type Supervisor struct {
	mu sync.Mutex

	cfg    SupervisorConfig
	status supervisor.Status

	cmd              *exec.Cmd
	exited           chan error
	readinessTimeout time.Duration
}

// NewSupervisor 保存配置，方法本身不拉起进程。
func NewSupervisor(cfg SupervisorConfig) *Supervisor {
	if cfg.Binary == "" {
		cfg.Binary = defaultBinary
	}
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if len(cfg.Env) > 0 {
		cfg.Env = append([]string(nil), cfg.Env...)
	}
	return &Supervisor{cfg: cfg}
}

// Ensure 让 dsh web 可用并返回状态。已经跟踪到运行中的进程时直接返回，
// 绝不重复拉起。
//
// ctx 只约束启动等待；进程本身比本次调用活得久，由 Stop 结束。
func (s *Supervisor) Ensure(ctx context.Context) (supervisor.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureLocked(ctx)
}

// Restart 先停止已跟踪的进程，再重新 Ensure。
func (s *Supervisor) Restart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.stopLocked(ctx); err != nil {
		return err
	}
	_, err := s.ensureLocked(ctx)
	return err
}

// Stop 结束已跟踪的进程、删除 service file 并清空状态。重复调用是安全的。
func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopLocked(ctx)
}

// Status 返回最近一次观察到的状态，不触碰进程。
func (s *Supervisor) Status() supervisor.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// ensureLocked 在持有 s.mu 时执行 Ensure。
func (s *Supervisor) ensureLocked(ctx context.Context) (supervisor.Status, error) {
	if s.cmd != nil {
		return s.status, nil
	}

	home := strings.TrimSpace(s.cfg.Home)
	if home == "" {
		defaultHome, err := DefaultHome()
		if err != nil {
			return s.fail(err), err
		}
		home = defaultHome
	}
	// 只在显式配置了源目录时播种；SeedHome 对空 source 会用相对当前目录的
	// 路径去 stat，可能误读工作区里的同名文件。
	if s.cfg.SeedFrom != "" {
		if err := SeedHome(home, s.cfg.SeedFrom); err != nil {
			err = fmt.Errorf("播种 dsh home: %w", err)
			return s.fail(err), err
		}
	}

	// 进程必须比本次调用活得久：调用方的 ctx 只约束启动等待，即便它被取消
	// 也不应 SIGKILL 已启动的引擎。取消由 Stop 负责。
	cmd := exec.CommandContext(context.WithoutCancel(ctx), s.cfg.Binary,
		"web", "--no-open", "--host", dshHost, "--port", strconv.Itoa(s.cfg.Port))
	cmd.Env = append(os.Environ(), "DSH_HOME="+home)
	cmd.Env = append(cmd.Env, s.cfg.Env...)
	configureProcess(cmd)

	// dsh 可能在就绪后继续写 stdout，必须持续排空，否则管道写满会阻塞子进程。
	stdout, stdoutWriter := io.Pipe()
	cmd.Stdout = stdoutWriter
	stderr := &tailBuffer{max: stderrLimit}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdoutWriter.Close()
		err = fmt.Errorf("启动 dsh web: %w", err)
		return s.fail(err), err
	}

	// Wait 必须由同一个人负责回收；等待结束后关闭管道让扫描协程看到 EOF。
	exited := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		_ = stdoutWriter.Close()
		exited <- waitErr
	}()

	readyURL := make(chan string, 1)
	go scanReadyURL(stdout, readyURL)

	timer := time.NewTimer(s.readiness())
	defer timer.Stop()

	var cause error
	select {
	case raw := <-readyURL:
		token, tokenErr := tokenFromURL(raw)
		if tokenErr != nil {
			cause = tokenErr
			break
		}
		info := servicefile.DshInfo{
			URL:     raw,
			Token:   token,
			Port:    s.cfg.Port,
			PID:     cmd.Process.Pid,
			Updated: time.Now().UTC(),
		}
		if err := servicefile.WriteDsh(info); err != nil {
			cause = fmt.Errorf("发布 dsh service file: %w", err)
			break
		}
		s.cmd, s.exited = cmd, exited
		s.status = supervisor.Status{Running: true, Mode: modeManaged, BaseURL: raw}
		return s.status, nil
	case waitErr := <-exited:
		// 已退出就没有可等待的进程，置空避免清理阶段再次阻塞。
		exited = nil
		if waitErr != nil {
			cause = fmt.Errorf("dsh web 未就绪即退出: %w", waitErr)
		} else {
			cause = errors.New("dsh web 未输出就绪地址即退出")
		}
	case <-timer.C:
		cause = fmt.Errorf("dsh web 在 %s 内未就绪", s.readiness())
	case <-ctx.Done():
		cause = fmt.Errorf("等待 dsh web 就绪: %w", ctx.Err())
	}

	if err := s.killAndWait(ctx, cmd, exited); err != nil {
		cause = errors.Join(cause, err)
	}
	if tail := stderr.String(); tail != "" {
		cause = fmt.Errorf("%w（stderr: %s）", cause, tail)
	}
	if err := servicefile.RemoveDsh(); err != nil {
		cause = errors.Join(cause, err)
	}
	return s.fail(cause), cause
}

// stopLocked 先清空跟踪状态再结束进程，停止失败也不会留下半死进程被当成
// 运行中。
func (s *Supervisor) stopLocked(ctx context.Context) error {
	cmd, exited := s.cmd, s.exited
	s.cmd, s.exited = nil, nil
	s.status = supervisor.Status{}

	var errs []error
	if cmd != nil && cmd.Process != nil {
		if err := killProcess(cmd.Process); err != nil && !isProcessGone(err) {
			errs = append(errs, fmt.Errorf("结束 dsh 进程: %w", err))
		}
		waitCtx, cancel := context.WithTimeout(ctx, stopTimeout)
		select {
		case <-exited:
		case <-waitCtx.Done():
			errs = append(errs, fmt.Errorf("等待 dsh 进程退出: %w", waitCtx.Err()))
		}
		cancel()
	}
	if err := servicefile.RemoveDsh(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// killAndWait 结束启动失败的命令并回收，避免留下僵尸进程。
func (s *Supervisor) killAndWait(ctx context.Context, cmd *exec.Cmd, exited chan error) error {
	if exited == nil || cmd.Process == nil {
		return nil
	}
	var errs []error
	if err := killProcess(cmd.Process); err != nil && !isProcessGone(err) {
		errs = append(errs, fmt.Errorf("结束 dsh 进程: %w", err))
	}
	// 清理不能被已经取消的调用方 ctx 打断。
	waitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	select {
	case <-exited:
	case <-waitCtx.Done():
		errs = append(errs, fmt.Errorf("等待 dsh 进程退出: %w", waitCtx.Err()))
	}
	return errors.Join(errs...)
}

// readiness 返回启动等待预算；测试通过缩短字段避免真的等 30 秒。
func (s *Supervisor) readiness() time.Duration {
	if s.readinessTimeout <= 0 {
		return defaultReadiness
	}
	return s.readinessTimeout
}

// fail 记录错误并返回快照，使 Ensure 的返回值和 Status() 保持一致。
func (s *Supervisor) fail(err error) supervisor.Status {
	s.status = supervisor.Status{Error: err.Error()}
	return s.status
}

// scanReadyURL 排空 stdout，并在首次看到就绪行时把 URL 交给 Ensure。
func scanReadyURL(stdout io.Reader, out chan<- string) {
	scanner := bufio.NewScanner(stdout)
	sent := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if sent || !strings.HasPrefix(line, readyPrefix) {
			continue
		}
		select {
		case out <- strings.TrimSpace(strings.TrimPrefix(line, readyPrefix)):
			sent = true
		default:
		}
	}
}

// tokenFromURL 取就绪地址里的 token；错误信息不回显 URL，避免凭证进日志。
func tokenFromURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("解析 dsh 就绪地址: %w", err)
	}
	token := u.Query().Get("token")
	if token == "" {
		return "", errors.New("dsh 就绪地址缺少 token")
	}
	return token, nil
}

// tailBuffer 只保留 stderr 末尾，失败时给出原因又不会无限增长。
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = b.buf[len(b.buf)-b.max:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}
