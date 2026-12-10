//go:build linux

package proc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// stat lee /proc/<pid>/stat y devuelve el nombre y los campos que siguen al
// "(comm)": state, ppid, pgrp, session, tty_nr, tpgid, ...
func stat(pid int) (string, []string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", nil, err
	}
	s := string(data)
	// comm puede contener espacios y paréntesis.
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return "", nil, fmt.Errorf("stat inválido para %d", pid)
	}
	fields := strings.Fields(s[close+1:])
	if len(fields) < 2 {
		return "", nil, fmt.Errorf("stat inválido para %d", pid)
	}
	return s[open+1 : close], fields, nil
}

func Info(pid int) (Proc, error) {
	name, fields, err := stat(pid)
	if err != nil {
		return Proc{}, err
	}
	ppid, _ := strconv.Atoi(fields[1])
	return Proc{PID: pid, PPID: ppid, Name: name}, nil
}

// ptsPath traduce el tty_nr de /proc/<pid>/stat (el dev_t del terminal de
// control) a la ruta del dispositivo, solo si es un pseudo-terminal o una
// consola virtual; "" para cualquier otro (serie, consola del sistema...).
func ptsPath(ttyNr uint64) string {
	// Decodificación de dev_t como gnu_dev_major/gnu_dev_minor.
	major := (ttyNr>>8)&0xfff | (ttyNr>>32)&0xfffff000
	minor := ttyNr&0xff | (ttyNr>>12)&0xffffff00
	switch {
	case major >= 136 && major <= 143: // /dev/pts/N, 256 por major
		return fmt.Sprintf("/dev/pts/%d", (major-136)*256+minor)
	case major == 4 && minor > 0 && minor < 64: // /dev/ttyN (consolas virtuales)
		return fmt.Sprintf("/dev/tty%d", minor)
	}
	return ""
}

func ttyOf(pid int) (string, bool) {
	_, f, err := stat(pid)
	if err != nil || len(f) < 6 {
		return "", false
	}
	pgrp, _ := strconv.ParseInt(f[2], 10, 64)
	ttyNr, _ := strconv.ParseUint(f[4], 10, 64)
	tpgid, _ := strconv.ParseInt(f[5], 10, 64)
	path := ptsPath(ttyNr)
	if path == "" {
		return "", false
	}
	// En primer plano solo si su grupo de procesos es el del terminal: si la
	// persona lo dejó en segundo plano (Ctrl+Z) o abrió otra cosa en esa
	// terminal, no se escribe.
	return path, tpgid > 0 && tpgid == pgrp
}

func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
