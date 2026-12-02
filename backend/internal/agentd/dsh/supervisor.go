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
	scannerLimit     = 1 << 20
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

// Supervisor 串行化 dsh web 的启动与停止。startMu 覆盖整段启动等待，mu 只
// 保护 cmd/status/exited，因此 Status 不会被一次慢启动阻塞。
type Supervisor struct {
	startMu sync.Mutex

	mu     sync.Mutex
	cfg    SupervisorConfig
	status supervisor.Status
	cmd    *exec.Cmd
	exited chan error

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

// Ensure 让 dsh web 可用并返回状态。已经跟踪到存活进程时直接返回，绝不重复
// 拉起；进程已退出则清理陈旧状态后重新拉起。
//
// ctx 只约束启动等待；进程本身比本次调用活得久，由 Stop 结束。
func (s *Supervisor) Ensure(ctx context.Context) (supervisor.Status, error) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return s.ensure(ctx)
}

// Restart 先停止已跟踪的进程，再重新 Ensure。
func (s *Supervisor) Restart(ctx context.Context) error {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	if err := s.stop(ctx); err != nil {
		return err
	}
	_, err := s.ensure(ctx)
	return err
}

// Stop 结束已跟踪的进程、删除 service file 并清空状态。重复调用是安全的。
// 它与 Ensure 共用 startMu，因此可能等待一次进行中的启动结束后才执行。
func (s *Supervisor) Stop(ctx context.Context) error {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return s.stop(ctx)
}

// Status 返回最近一次观察到的状态，只读短状态，不触碰进程。
func (s *Supervisor) Status() supervisor.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// ensure 在持有 startMu 时执行一次 Ensure。慢启动期间不持 mu，Status 仍可读。
func (s *Supervisor) ensure(ctx context.Context) (supervisor.Status, error) {
	// 幂等路径：已跟踪的进程若已退出，running 会清掉陈旧状态与 service
	// file 并返回 false，让本次调用重新拉起，而不是永久返回死进程快照。
	if status, running := s.running(); running {
		return status, nil
	}

	home := strings.TrimSpace(s.cfg.Home)
	if home == "" {
		defaultHome, err := DefaultHome()
		if err != nil {
			return s.failStart(err)
		}
		home = defaultHome
	}
	// 只在显式配置了源目录时播种；SeedHome 对空 source 会用相对当前目录的
	// 路径去 stat，可能误读工作区里的同名文件。
	if s.cfg.SeedFrom != "" {
		if err := SeedHome(home, s.cfg.SeedFrom); err != nil {
			return s.failStart(fmt.Errorf("播种 dsh home: %w", err))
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
		return s.failStart(fmt.Errorf("启动 dsh web: %w", err))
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
		// 就绪行与退出可能同时就绪；发布前再确认进程还活着，否则会把已死
		// 进程的地址写进 service file。
		select {
		case waitErr := <-exited:
			exited = nil
			cause = earlyExitError(waitErr)
		default:
			if err := s.publish(raw, cmd.Process.Pid); err != nil {
				cause = err
			} else {
				s.mu.Lock()
				s.cmd, s.exited = cmd, exited
				s.status = supervisor.Status{Running: true, Mode: modeManaged, BaseURL: raw}
				status := s.status
				s.mu.Unlock()
				return status, nil
			}
		}
	case waitErr := <-exited:
		// 已退出就没有可等待的进程，置空避免清理阶段再次阻塞。
		exited = nil
		cause = earlyExitError(waitErr)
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

// running 在 mu 下判断是否有存活进程。已退出时顺手清理陈旧状态与 service
// file，返回 false 让调用方重新拉起。
func (s *Supervisor) running() (supervisor.Status, bool) {
	s.mu.Lock()
	cmd, exited := s.cmd, s.exited
	if cmd == nil {
		status := s.status
		s.mu.Unlock()
		return status, false
	}
	select {
	case <-exited:
		s.cmd, s.exited = nil, nil
		s.status = supervisor.Status{}
		s.mu.Unlock()
		_ = servicefile.RemoveDsh()
		return supervisor.Status{}, false
	default:
		status := s.status
		s.mu.Unlock()
		return status, true
	}
}

// stop 清空跟踪状态后结束进程并删除 service file，停止失败也不会留下半死进
// 程被当成运行中。
func (s *Supervisor) stop(ctx context.Context) error {
	s.mu.Lock()
	cmd, exited := s.cmd, s.exited
	s.cmd, s.exited = nil, nil
	s.status = supervisor.Status{}
	s.mu.Unlock()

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

// publish 校验 token 并原子写入 service file；只有它成功后才记录运行状态。
func (s *Supervisor) publish(raw string, pid int) error {
	token, err := tokenFromURL(raw)
	if err != nil {
		return err
	}
	info := servicefile.DshInfo{
		URL:     raw,
		Token:   token,
		Port:    s.cfg.Port,
		PID:     pid,
		Updated: time.Now().UTC(),
	}
	if err := servicefile.WriteDsh(info); err != nil {
		return fmt.Errorf("发布 dsh service file: %w", err)
	}
	return nil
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

// earlyExitError 把子进程退出翻译成可读错误；退出码 0 也意味着没有就绪地址。
func earlyExitError(waitErr error) error {
	if waitErr != nil {
		return fmt.Errorf("dsh web 未就绪即退出: %w", waitErr)
	}
	return errors.New("dsh web 未输出就绪地址即退出")
}

// failStart 在拉起前失败时清理上次崩溃可能留下的 service file，再记录错误。
func (s *Supervisor) failStart(err error) (supervisor.Status, error) {
	if rmErr := servicefile.RemoveDsh(); rmErr != nil {
		err = errors.Join(err, rmErr)
	}
	return s.fail(err), err
}

// fail 记录错误并返回快照，使 Ensure 的返回值和 Status() 保持一致。
func (s *Supervisor) fail(err error) supervisor.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = supervisor.Status{Error: err.Error()}
	return s.status
}

// scanReadyURL 排空 stdout，并在首次看到就绪行时把 URL 交给 Ensure。
func scanReadyURL(stdout io.Reader, out chan<- string) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), scannerLimit)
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
	// 扫描因单行超长等原因提前结束时也要继续排空，否则管道写端会卡死。
	if scanner.Err() != nil {
		_, _ = io.Copy(io.Discard, stdout)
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
