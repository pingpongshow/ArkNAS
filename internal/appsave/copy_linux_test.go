package appsave

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func inode(t *testing.T, p string) uint64 {
	var s syscall.Stat_t
	if err := syscall.Lstat(p, &s); err != nil {
		t.Fatal(err)
	}
	return s.Ino
}

// A second backup takes what didn't change from the first, and only writes what did.
func TestTreeShares(t *testing.T) {
	root := t.TempDir()
	app, to := filepath.Join(root, "docker", "app"), filepath.Join(root, "backups")
	os.MkdirAll(filepath.Join(app, "db"), 0o755)
	os.MkdirAll(filepath.Join(app, "models", "big"), 0o755)
	os.WriteFile(filepath.Join(app, "db", "data"), bytes.Repeat([]byte("d"), 1<<20), 0o600)
	os.WriteFile(filepath.Join(app, "config"), []byte("one"), 0o640)
	os.WriteFile(filepath.Join(app, "models", "big", "m"), []byte("model"), 0o600)
	os.Symlink("config", filepath.Join(app, "link"))
	os.WriteFile(filepath.Join(root, "docker", "icon.png"), []byte("png"), 0o644)
	old := time.Now().Add(-time.Hour)
	for _, f := range []string{"db/data", "config", "models/big/m"} {
		os.Chtimes(filepath.Join(app, f), old, old)
	}
	skip := skipping([]string{filepath.Join(root, "docker", "app", "models")}, app)
	ctx := context.Background()
	one, two := filepath.Join(to, "1"), filepath.Join(to, "2")
	os.MkdirAll(one, 0o700)
	os.MkdirAll(two, 0o700)
	c, err := Tree{}.Copy(ctx, app, one, "001-app", "", skip, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if c.Written < 1<<20 {
		t.Error("the first one writes everything", c)
	}
	if _, err := os.Stat(filepath.Join(one, "001-app", "app", "models")); err == nil {
		t.Error("a folder that is left out is there")
	}
	if _, err := (Tree{}).Copy(ctx, filepath.Join(root, "docker", "icon.png"), one, "002-icon.png", "", nil, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	// One file changes.
	os.WriteFile(filepath.Join(app, "config"), []byte("two"), 0o640)
	c, err = Tree{}.Copy(ctx, app, two, "001-app", "../1/001-app", skip, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if c.Written != 3 || c.Bytes < 1<<20 {
		t.Error("only what changed is written", c)
	}
	if _, err := (Tree{}).Copy(ctx, filepath.Join(root, "docker", "icon.png"), two, "002-icon.png", "../1/002-icon.png", nil, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(one, "001-app", "app"), filepath.Join(two, "001-app", "app")
	if inode(t, a+"/db/data") != inode(t, b+"/db/data") || inode(t, a+"/config") == inode(t, b+"/config") {
		t.Error("an unchanged file isn't shared, or a changed one is")
	}
	if inode(t, one+"/002-icon.png/icon.png") != inode(t, two+"/002-icon.png/icon.png") {
		t.Error("a single file isn't shared")
	}
	if _, err := os.Stat(filepath.Join(two, "latest")); err == nil {
		t.Error("a link for people is left")
	}
	// Removing the first leaves the second whole, and it can be brought back.
	os.RemoveAll(one)
	back := filepath.Join(root, "back", "app")
	os.MkdirAll(filepath.Dir(back), 0o755)
	if err := (Tree{}).Bring(ctx, b, back, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if d, _ := os.ReadFile(back + "/db/data"); len(d) != 1<<20 {
		t.Error("not brought back", len(d))
	}
	if d, _ := os.ReadFile(back + "/config"); string(d) != "two" {
		t.Error(string(d))
	}
	if l, _ := os.Readlink(back + "/link"); l != "config" {
		t.Error("the link", l)
	}
	if s, _ := os.Stat(back + "/config"); s == nil || s.Mode().Perm() != 0o640 {
		t.Error("its rights", s)
	}
}
