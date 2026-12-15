package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Volume is a place in which Docker keeps files of containers.
type Volume struct {
	Name       string
	Mountpoint string
	Labels     map[string]string
}

// Bring makes a volume with the files of an older one. One that has files already stays as
// it is. If this is cut short, nothing of it is left but a folder that the next try removes.
func (m *Manager) Bring(ctx context.Context, name, from string, labels map[string]string) (taken bool, err error) {
	if err := m.up(); err != nil {
		return false, err
	}
	var v Volume
	if err := m.Engine.do(ctx, "POST", "/volumes/create", map[string]any{"Name": name, "Labels": labels}, &v); err != nil {
		return false, err
	}
	if !strings.HasSuffix(v.Mountpoint, "/volumes/"+name+"/_data") {
		return false, fmt.Errorf("the volume %s isn't one of Docker's own", name)
	}
	if es, err := os.ReadDir(v.Mountpoint); err != nil || len(es) > 0 {
		return false, err
	}
	tmp := filepath.Join(filepath.Dir(v.Mountpoint), "arriving")
	if err := os.RemoveAll(tmp); err != nil {
		return false, err
	}
	out, err := exec.CommandContext(ctx, "cp", "-a", "--reflink=auto", "--", from, tmp).CombinedOutput()
	if err == nil {
		out, err = exec.CommandContext(ctx, "sync", "-f", tmp).CombinedOutput()
	}
	if err == nil {
		out, err = nil, syscall.Rename(tmp, v.Mountpoint) // the place is empty, which os.Rename doesn't like
	}
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			err = errors.New(s[:min(len(s), 500)])
		}
		return false, errors.Join(fmt.Errorf("the files of %s can't be copied: %w", name, err), os.RemoveAll(tmp))
	}
	return true, nil
}
