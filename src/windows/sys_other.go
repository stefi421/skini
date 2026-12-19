//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func command(n string, a ...string) *exec.Cmd {
	c := exec.Command(n, a...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return c
}
func killTree(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }
func knownFolder(k string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, map[string]string{"downloads": "Downloads", "desktop": "Desktop", "videos": "Videos", "music": "Music"}[k])
}
func pickFolder() (string, error)                   { return "", errors.New("samo na Windows-u") }
func clipboardText() string                         { return "" }
func showInFolder(p string) error                   { return nil }
func hide(string)                                   {}
func alert(s string)                                { fmt.Println(s) }
func openWindow(url, dir string) (*exec.Cmd, error) { fmt.Println(url); return nil, nil }

func openFile(string) error { return nil }
