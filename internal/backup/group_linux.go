package backup

import (
	"os/exec"
	"syscall"
)

// group puts a program and all that it starts together, so that nothing of it stays.
func group(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

func end(c *exec.Cmd, s syscall.Signal) { syscall.Kill(-c.Process.Pid, s) }
