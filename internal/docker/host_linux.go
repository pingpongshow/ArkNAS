package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/mnt"
)

// Linux is the running system.
type Linux struct {
	Storage *api.Client
	Run     string // for the file that Docker reads, such as /run/arknas/docker
}

const unit = "arknas-docker.service"

// Ready asks the storage service.
func (l *Linux) Ready(path string) (bool, string) {
	var p api.Place
	if err := l.Storage.Do("GET", "/place?path="+url.QueryEscape(path), nil, &p); err != nil {
		return false, err.Error()
	}
	if p.Ready && p.Real != filepath.Clean(path) { // what is there could have been put there by another container
		return false, "a part of this path is a link. Use " + p.Real
	}
	return p.Ready, p.Why
}

// Pool says why name isn't a known pool that is open now.
func (l *Linux) Pool(name string) error {
	var p api.Place
	if err := l.Storage.Do("GET", "/place?path="+url.QueryEscape("/mnt/"+name), nil, &p); err != nil {
		return err
	}
	if p.Pool != name {
		return fmt.Errorf("there is no pool named %s", name)
	}
	if !p.Ready {
		return errors.New(p.Why)
	}
	return nil
}

func (l *Linux) Running() (bool, string) {
	b, _ := exec.Command("systemctl", "show", "-p", "ActiveState", "-p", "InvocationID", unit).Output()
	_, run, _ := strings.Cut(string(b), "InvocationID=")
	run, _, _ = strings.Cut(run, "\n")
	return strings.Contains("\n"+string(b), "\nActiveState=active\n"), run
}

// Up starts Docker.
func (l *Linux) Up(s Daemon) error {
	home := Home(s.Pool)
	at := "/mnt/" + s.Pool
	source := mnt.Table()[at]
	if source == "" {
		return fmt.Errorf("nothing is mounted at %s", at)
	}
	if err := os.Mkdir(home, 0o710); err != nil && !os.IsExist(err) {
		return err
	}
	driver := ""
	if s.Copy != "" { // a trial, with Unraid's images
		y := s.layer()
		b, _ := json.Marshal(y)
		if err := errors.Join(write(layerFile, b), y.On()); err != nil {
			return err
		}
		if driver = Driver(home); driver == "" {
			return errors.New("there are no images of Unraid that can be used")
		}
	} else if err := os.Remove(layerFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	c := map[string]any{
		"data-root": home, "exec-root": l.Run + "/exec", "pidfile": l.Run + "/pid", "hosts": []string{"unix://" + Socket},
		"containerd": "/run/containerd/containerd.sock", "log-driver": "json-file", "log-opts": map[string]string{"max-size": fmt.Sprintf("%dm", s.LogSize), "max-file": "2"},
		"live-restore": false, "shutdown-timeout": s.StopTime + 10, "exec-opts": []string{"native.cgroupdriver=systemd"},
		"cgroup-parent": "docker.slice", // the firewall knows them by that
		// Every container is started through our own program, which asks first whether its
		// folders can be used. That also holds for those that Docker starts by itself.
		"default-runtime": "arknas", "runtimes": map[string]any{"arknas": map[string]string{"path": "/usr/lib/arknas/runc"}, "nvidia": map[string]string{"path": "/usr/lib/arknas/runc-nvidia"}},
	}
	if driver != "" {
		c["storage-driver"] = driver
	} else if !strings.HasPrefix(source, "/") { // ZFS. Docker makes a dataset for each layer, so they get a place of their own
		set := source + "/arknas-docker"
		if _, err := run("zfs", "list", "-H", "-o", "name", set); err != nil {
			if _, err := run("zfs", "create", "-o", "mountpoint=none", "-o", "canmount=off", set); err != nil {
				return err
			}
		}
		c["storage-driver"], c["storage-opts"] = "zfs", []string{"zfs.fsname=" + set}
	} else {
		c["storage-driver"] = "overlay2"
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	if err := write(filepath.Join(l.Run, "daemon.json"), b); err != nil {
		return err
	}
	run("systemctl", "reset-failed", unit)
	run("systemctl", "start", "docker.slice")
	_, was := run("systemctl", "is-active", "--quiet", unit) // nil if it runs already
	if _, err := run("systemctl", "start", unit); err != nil {
		why, _ := run("journalctl", "-u", unit, "-n", "20", "-o", "cat", "--no-pager")
		for _, w := range strings.Split(why, "\n") { // its own reason
			if strings.Contains(w, "failed to start daemon") {
				return errors.New(w)
			}
		}
		return err
	}
	// After a power cut Docker brings back the ports of the containers that ran, and keeps them
	// even though it removes what they were for: no container could use those ports until
	// Docker starts again. Containers that Docker starts by itself run already, so that is only
	// done if there are such ports.
	if was != nil && stuck() {
		if _, err := run("systemctl", "restart", unit); err != nil {
			return err
		}
	}
	return nil
}

// stuck says whether ports are taken for no container. One that just starts has its ports a
// moment before it runs, so only those count that stay for a while.
func stuck() bool {
	e := Dial(Socket)
	var old map[int]bool
	for i := 0; ; i++ {
		ps := proxies()
		if len(ps) == 0 {
			return false
		}
		ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
		boxes, _ := e.Boxes(ctx)
		done()
		now := leftover(ps, boxes) // all of them, if Docker doesn't answer
		if i > 0 {
			for id := range now {
				if !old[id] {
					delete(now, id)
				}
			}
		}
		if len(now) == 0 {
			return false
		}
		if i == 20 {
			return true
		}
		old = now
		time.Sleep(500 * time.Millisecond)
	}
}

// proxies are the command lines of Docker's programs that pass ports to containers.
func proxies() map[int]string {
	out := map[int]string{}
	ds, _ := os.ReadDir("/proc")
	for _, d := range ds {
		id, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if b, err := os.ReadFile("/proc/" + d.Name() + "/comm"); err == nil && strings.TrimSpace(string(b)) == "docker-proxy" {
			line, _ := os.ReadFile("/proc/" + d.Name() + "/cmdline")
			out[id] = string(line)
		}
	}
	return out
}

// Down ends Docker with all containers.
func (l *Linux) Down() error {
	if _, err := run("systemctl", "stop", unit); err != nil {
		return err
	}
	return LayerService(false) // systemd has done it already, and this says it if that didn't work
}

// Folder makes a folder and those above it, owned like the files of shares.
func (l *Linux) Folder(path string) error {
	if !within(path, "/mnt") {
		return fmt.Errorf("%s doesn't exist", path)
	}
	f, err := mnt.MakeFolder("/mnt", path)
	if err != nil {
		return err
	}
	return f.Close()
}

// Zone is the server's time zone.
func (l *Linux) Zone() string {
	if at, err := os.Readlink("/etc/localtime"); err == nil {
		if _, z, ok := strings.Cut(at, "/zoneinfo/"); ok {
			return z
		}
	}
	return "Etc/UTC"
}

// Look lets Docker's program read a group's files as a user who may do nothing.
func (l *Linux) Look(ctx context.Context, name, from string) error {
	const nobody = 65534
	dir, err := os.MkdirTemp("/tmp", "look-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for _, f := range []string{"compose.yaml", third, second, ".env"} {
		s, err := os.ReadFile(filepath.Join(from, f))
		if os.IsNotExist(err) && f != "compose.yaml" {
			continue
		} else if err != nil {
			return err
		}
		if err := errors.Join(os.WriteFile(filepath.Join(dir, f), s, 0o600), os.Chown(filepath.Join(dir, f), nobody, nobody)); err != nil {
			return err
		}
	}
	if err := os.Chown(dir, nobody, nobody); err != nil {
		return err
	}
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	c := exec.CommandContext(ctx, "docker-compose", append(append([]string{"--project-name", name}, files(dir)...), "config", "--quiet")...)
	c.Dir, c.Env = dir, []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent"}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: nobody, Gid: nobody}}
	if out, err := c.CombinedOutput(); err != nil {
		return errors.New(strings.ReplaceAll(cmpOr(strings.TrimSpace(string(out)), err.Error()), dir+"/", ""))
	}
	return nil
}

// Compose runs Docker's own program. say gets each line.
func (l *Linux) Compose(ctx context.Context, dir string, say func(string), args ...string) (string, error) {
	c := exec.CommandContext(ctx, "docker-compose", append([]string{"--ansi", "never", "--progress", "plain"}, args...)...)
	c.Dir = dir
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/root", "DOCKER_HOST=unix://" + Socket, "TZ=" + l.Zone()}
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGINT) } // it undoes what it began
	c.WaitDelay = 30 * time.Second
	var out strings.Builder
	c.Stdout = &out
	p, err := c.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	var last []string
	for s := bufio.NewScanner(p); s.Scan(); {
		t := strings.TrimSpace(s.Text())
		if t == "" || strings.HasPrefix(t, "time=") {
			continue
		}
		if say != nil {
			say(t)
		}
		if last = append(last, t); len(last) > 4 {
			last = last[1:]
		}
	}
	io.Copy(io.Discard, p)
	if err := c.Wait(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New(cmpOr(strings.Join(last, "; "), err.Error()))
	}
	return out.String(), nil
}
