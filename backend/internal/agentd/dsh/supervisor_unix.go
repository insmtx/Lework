//go:build !windows

package dsh

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureProcess 让 dsh 与它拉起的子进程同处一个进程组，Stop 可以整组回收。
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcess 杀掉整个进程组，避免 dsh 的子进程变成孤儿。
func killProcess(p *os.Process) error {
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}

// isProcessGone 把已退出的进程视为停止成功，让 Stop 幂等。
func isProcessGone(err error) bool {
	return errors.Is(err, syscall.ESRCH)
}
