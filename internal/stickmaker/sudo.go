//go:build unix

package stickmaker

import (
	"os"
	"os/exec"
)

// sudo asks for the password itself. This program never sees it.
func sudo(args []string) error {
	me, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command("sudo", append([]string{"--", me}, args...)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}
