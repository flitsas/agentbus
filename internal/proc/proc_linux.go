//go:build linux

package proc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func Info(pid int) (Proc, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return Proc{}, err
	}
	s := string(data)
	// Formato: pid (comm) estado ppid ...; comm puede contener espacios y paréntesis.
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return Proc{}, fmt.Errorf("stat inválido para %d", pid)
	}
	fields := strings.Fields(s[close+1:])
	if len(fields) < 2 {
		return Proc{}, fmt.Errorf("stat inválido para %d", pid)
	}
	ppid, _ := strconv.Atoi(fields[1])
	return Proc{PID: pid, PPID: ppid, Name: s[open+1 : close]}, nil
}

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
