//go:build windows

package engine

import (
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

// hideWindow 让引擎子进程不弹控制台窗口。
func hideWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

// killTree 连子进程一起结束，避免 DLL 句柄残留。
func killTree(pid int) {
	cmd := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = hideWindow()
	_ = cmd.Run()
}

// ---- Job Object：USE 被强杀 / 直接关掉窗口时，把 llama-server 一起带走 ----

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procCreateJob       = kernel32.NewProc("CreateJobObjectW")
	procSetJobInfo      = kernel32.NewProc("SetInformationJobObject")
	procAssignJob       = kernel32.NewProc("AssignProcessToJobObject")
	jobOnce             sync.Once
	jobHandle           uintptr
	jobObjectInfoClass  = 9 // JobObjectExtendedLimitInformation
	jobLimitKillOnClose = 0x2000
)

type joBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type joExtendedLimit struct {
	Basic                 joBasicLimit
	IoInfo                [6]uint64
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func jobObject() uintptr {
	jobOnce.Do(func() {
		h, _, _ := procCreateJob.Call(0, 0, 0)
		if h == 0 {
			return
		}
		info := joExtendedLimit{Basic: joBasicLimit{LimitFlags: uint32(jobLimitKillOnClose)}}
		procSetJobInfo.Call(h, uintptr(jobObjectInfoClass), uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
		jobHandle = h
	})
	return jobHandle
}

// attachToJob 把子进程放进 job，进程退出时句柄回收 → 子进程随之被终止。
func attachToJob(p *os.Process) {
	h := jobObject()
	if h == 0 || p == nil {
		return
	}
	const processSetQuota = 0x0100
	ph, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(ph)
	procAssignJob.Call(h, uintptr(ph))
}
