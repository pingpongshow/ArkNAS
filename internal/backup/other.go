//go:build !linux

package backup

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// The rest of the program can be built and tested elsewhere.

type Copying struct {
	Dir     string
	Prev    string
	Units   []Unit
	Leave   []string
	Avoid   []string
	Damaged []string
	Skip    func(rel string, dir bool) bool
	Step    func(Step)
	Full    func() bool
}

var elsewhere = errors.New("backups can be made only on Linux")

func (*Copying) Make(context.Context, string, func() time.Time) (*Version, error) {
	return nil, elsewhere
}

func Prove(context.Context, string, uint32, uint32, time.Duration, func(Step)) (Proof, error) {
	return Proof{}, elsewhere
}

func (*Back) Bring(context.Context) (Result, error) { return Result{}, elsewhere }

func Fits(string) error { return elsewhere }

func weigh(context.Context, string) (files, bytes int64, err error) { return 0, 0, elsewhere }

func room(string) (free, size int64) { return 0, 0 }

func group(*exec.Cmd) {}

func end(c *exec.Cmd, _ syscall.Signal) { c.Process.Kill() }
