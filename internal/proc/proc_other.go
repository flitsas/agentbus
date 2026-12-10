//go:build !linux && !darwin && !windows

package proc

import "errors"

func Info(pid int) (Proc, error) { return Proc{}, errors.New("no soportado en este sistema") }

func Alive(pid int) bool { return true }

func ttyOf(pid int) (string, bool) { return "", false }
