package api

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/array"
	"arrayinspect/internal/lan"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/pool"
	"arrayinspect/internal/share"
)

// file is storage.toml, written so that people can read and change it.
type file struct {
	Schema     int          `toml:"schema"`
	Autostart  bool         `toml:"autostart"`
	Writes     string       `toml:"writes,omitempty"`
	Parity     parity       `toml:"parity_check"`
	Disks      Care         `toml:"disks"`
	Pools      pool.Care    `toml:"pools"`
	Shares     share.Care   `toml:"shares"`
	Mover      mover.Care   `toml:"mover"`
	SMB        lan.SMB      `toml:"smb"`
	NFS        lan.NFS      `toml:"nfs"`
	Filesystem string       `toml:"filesystem,omitempty"`
	Direct     []lan.Direct `toml:"direct,omitempty"`
	Alone      bool         `toml:"direct_off,omitempty"`
	Expert     Expert       `toml:"expert,omitempty"`
}

type parity struct {
	Every   string `toml:"every"`
	Weekday string `toml:"weekday,omitempty"`
	Day     int    `toml:"day,omitempty"`
	Month   int    `toml:"month,omitempty"`
	From    string `toml:"from"`
	To      string `toml:"to"`
	Correct bool   `toml:"correct"`
}

// Defaults check parity on the first of every month, at night, without changing it.
var Defaults = Settings{Autostart: true, Writes: array.WritesUsual, Parity: array.Schedule{Every: "month", Day: 1, From: 60, To: 7 * 60}, Disks: usual(), Pools: pool.Usual, Shares: share.Care{Include: []string{}, Exclude: []string{}, Empty: []string{}}, Mover: mover.Usual, SMB: lan.Usual.SMB, NFS: lan.Usual.NFS, Filesystem: "xfs", Direct: []lan.Direct{}}

// Weekday understands a day's name, or its first three letters.
func Weekday(s string) (time.Weekday, error) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(s, d.String()) || strings.EqualFold(s, d.String()[:3]) {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%q isn't a weekday", s)
}

// Clock turns a time such as "01:30" into minutes after midnight, and Hours does the opposite.
func Clock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a time such as 01:30", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func Hours(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// ReadSettings gives the defaults if there is no file. A file with a mistake isn't
// used at all, and the error says what is wrong.
func ReadSettings(path string) (Settings, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Defaults, nil
	} else if err != nil {
		return Defaults, err
	}
	f := file{Autostart: Defaults.Autostart, Parity: write(Defaults).Parity, Disks: usual(), Pools: pool.Usual, Shares: share.Care{Include: []string{}, Exclude: []string{}, Empty: []string{}}, Mover: mover.Usual, SMB: lan.Usual.SMB, NFS: lan.Usual.NFS}
	m, err := toml.Decode(string(b), &f)
	if err != nil {
		return Defaults, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if u := m.Undecoded(); len(u) > 0 {
		return Defaults, fmt.Errorf("%s: %q isn't a setting", filepath.Base(path), u[0].String())
	}
	if f.Schema != 1 {
		return Defaults, fmt.Errorf("%s: schema %d is from another version", filepath.Base(path), f.Schema)
	}
	p := f.Parity
	s := Settings{f.Autostart, cmp.Or(f.Writes, array.WritesUsual), array.Schedule{Every: p.Every, Day: p.Day, Month: time.Month(p.Month), Correct: p.Correct}, f.Disks, f.Pools, f.Shares, f.Mover, f.SMB, f.NFS, cmp.Or(f.Filesystem, "xfs"), append([]lan.Direct{}, f.Direct...), f.Alone, f.Expert}
	var e1, e2, e3 error
	if p.Every == "week" {
		s.Parity.Weekday, e1 = Weekday(p.Weekday)
	}
	s.Parity.From, e2 = Clock(p.From)
	s.Parity.To, e3 = Clock(p.To)
	if err := errors.Join(e1, e2, e3); err != nil {
		return Defaults, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if err := errors.Join(s.Parity.Valid(), s.Disks.Valid(), s.Pools.Valid(), s.Shares.Valid(), s.Mover.Valid(), s.SMB.Valid(), s.NFS.Valid(), lan.ValidDirect(s.Direct), filesystem(s.Filesystem), array.ValidWrites(s.Writes), s.Expert.Valid()); err != nil {
		return Defaults, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return s, nil
}

func filesystem(s string) error {
	if !slices.Contains([]string{"xfs", "btrfs", "luks:xfs", "luks:btrfs", "zfs", "luks:zfs"}, s) {
		return fmt.Errorf("%q isn't a filesystem for disks of the array", s)
	}
	return nil
}

func write(s Settings) file {
	p := s.Parity
	f := file{1, s.Autostart, s.Writes, parity{Every: p.Every, From: Hours(p.From), To: Hours(p.To), Correct: p.Correct}, s.Disks, s.Pools, s.Shares, s.Mover, s.SMB, s.NFS, s.Filesystem, s.Direct, s.Alone, s.Expert}
	switch p.Every {
	case "week":
		f.Parity.Weekday = strings.ToLower(p.Weekday.String())
	case "year", "quarter":
		f.Parity.Month = int(p.Month)
		fallthrough
	case "month":
		f.Parity.Day = p.Day
	}
	return f
}

// WriteSettings replaces the file in one step.
func WriteSettings(path string, s Settings) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(write(s)); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
