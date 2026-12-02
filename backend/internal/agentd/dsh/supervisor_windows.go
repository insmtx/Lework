//go:build windows

package dsh

import (
	"errors"
	"os"
	"os/exec"
)

// configureProcess 在 Windows 上无事可做：没有可用的进程组。
func configureProcess(*exec.Cmd) {}

// killProcess 只能结束 dsh 自身，Windows 子进程不会被一并回收。
func killProcess(p *os.Process) error {
	return p.Kill()
}

// isProcessGone 把已退出的进程视为停止成功，让 Stop 幂等。
func isProcessGone(err error) bool {
	return errors.Is(err, os.ErrProcessDone)
}
