//go:build !windows

package engine

import (
	"os"
	"syscall"
)

func hideWindow() *syscall.SysProcAttr { return nil }

// attachToJob 在非 Windows 上不需要 job object，交给正常的退出清理。
func attachToJob(p *os.Process) {}

func killTree(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
