//go:build darwin

package proc

import (
	"bytes"
	"syscall"

	"golang.org/x/sys/unix"
)

func Info(pid int) (Proc, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return Proc{}, err
	}
	name := kp.Proc.P_comm[:]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	return Proc{PID: pid, PPID: int(kp.Eproc.Ppid), Name: string(name)}, nil
}

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
