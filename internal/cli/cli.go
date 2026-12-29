// Package cli does from a command line everything that the web page can do with
// the storage. It asks the storage daemon, shows the plan, and waits for a yes.
package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/pool"
	"arrayinspect/internal/unlock"
)

const help = `Usage: arknas COMMAND [SLOT] [CHOICES]

See what is there
  array status             The array, its disks and what it's doing
  array watch              The same, again whenever something changes
  disk list                Drives that aren't in the array (wakes sleeping ones)
  disk health [SERIAL]     The health of every drive, or all that is known about one
  pool list                The pools, and drives that look like a part of one
  ready FOLDER             Whether programs may use a folder below /mnt now. An error means no
  parity history           Earlier parity checks
  array journal            Every change and its steps
  pool journal [NAME]      What was done with the pools, and when
  diagnostics              A report for someone who helps, without private details

Change something. Each command first shows what it would do, and asks.
  array start [--maintenance]      array stop
  array import --from FOLDER       Take over an Unraid array; FOLDER is a copy of its config folder
  array rescan                     Look for the disks again
  array settle                     Look into a change that was cut short
  array allow-writes               After several disks failed
  parity check [--correct]         parity pause | resume | cancel
  parity swap SLOT --disk SERIAL   A larger disk becomes parity, the old parity replaces a disk
  parity swap --stop
  disk add [SLOT] --disk SERIAL    disk format SLOT [--fs xfs|btrfs|zfs|luks:xfs|luks:btrfs|luks:zfs]
  disk replace SLOT --disk SERIAL  disk unassign SLOT
  disk rebuild SLOT                disk restore SLOT --disk SERIAL
  disk check SLOT                  disk repair SLOT [--discard]
  disk remove SLOT --erase SERIAL  disk remove --stop
  disk clear --disk SERIAL         disk clear --stop --disk SERIAL
  disk test SLOT | --disk SERIAL [--long]             disk test --stop SLOT | --disk SERIAL
  disk accept SERIAL               Its present numbers of errors are normal from now on
  pool import [--from FOLDER] [NAME]  Use the pools of an Unraid system; without FOLDER, the pool NAME found on the drives
  pool open NAME | close NAME      pool forget NAME
      [--degraded]  Open it although a drive is missing
      [--force]     Open it although the system that used it last didn't close it
  pool create NAME --disk SERIAL ... [--fs btrfs|zfs|xfs] [--profile PROFILE] [--encrypt]
      Profiles: single, raid1, raid1c3, raid10 (btrfs); mirror, raidz1, raidz2, raidz3 (zfs)
  pool add NAME --disk SERIAL ... [--profile PROFILE]
  pool replace NAME --old SERIAL --disk SERIAL
  pool remove NAME --old SERIAL [--profile PROFILE]
  pool convert NAME --profile PROFILE
  pool move NAME --disk SERIAL     Copy an XFS pool to another drive. Once more, without --disk: switch over.
                                   pool move --stop NAME
  pool scrub NAME                  Compare every file with its checksum. pool scrub --stop NAME
  pool trim NAME                   Tell its SSDs which space is free
  config new --place "parity=SERIAL" --place "disk 1=SERIAL" ... [--trust] [--lose SLOT]
  config restore
  unlock | lock                    Encrypted disks
  disk encrypt SLOT                Encrypt a disk with everything on it, and use it meanwhile
  disk decrypt SLOT                Take its encryption away. Both go on after a restart
  key change                       A new key for all encrypted disks of the array
  pool key NAME                    A new key for a pool
  pool encrypt NAME                Encrypt a pool with everything on it, and use it meanwhile
  pool decrypt NAME                Take its encryption away. Both go on after a restart
  pool header restore NAME --old DRIVE --from FILE   Bring back the header of a pool's drive
  key list                         The ways to open storage without its passphrase
  key add NAME [--usb STICK] [--helper URL] [--pin]   Set one up. All of its parts are needed then
  key remove NAME                  End one. key sticks lists the USB sticks
  key lock NAME MINUTES|never [--anyway]   Restart, so that the storage is locked, after so many
                                   minutes without an answer from TangE. --anyway: also during a
                                   parity check or rebuild
  key open [--passphrase|--pin]    Open what is waiting for a key
  header backup SLOT FILE          header restore SLOT --from FILE
  share list                       Every share, where its files are, and whether it can be used
  share set NAME [CHOICES]         Make a share, or change one. Files that are there stay where they are
      [--primary array|pool:NAME] [--secondary array|pool:NAME|none] [--mover to-secondary|to-primary|off]
      [--allocation high-water|most-free|fill-up] [--split any|manual|N] [--min-free 50GB]
      [--include disk1,disk2 | --exclude disk3] [--comment TEXT]
      [--smb no|yes|hidden] [--access public|secure|private] [--write USERS] [--read USERS]   For Windows and Macs.
      public: everybody may change files. secure: everybody may read. private: only those users
      [--time-machine yes|no] [--time-machine-size 500GB] [--names auto|exact|lower]
      [--nfs no|yes] [--nfs-access public|secure|private] [--nfs-write COMPUTERS] [--nfs-read COMPUTERS]
      [--nfs-owners yes|no] [--nfs-root yes|no]
  share rename NAME NEW            share remove NAME   Only an empty one
  mover start [SHARE]              Move files between a share's two places now
  mover status [--json]            mover stop
  share import --from FOLDER       Take over the share settings of an Unraid system
  user list                        Who may use shares over the network, or the server's pages
  user add NAME [--comment TEXT] [--role admin|viewer|share] [--shares yes|no]
  user set NAME                    The same for someone who is there already
  user password NAME               user remove NAME
  user import --from FOLDER        Take over the users of an Unraid system, with their passwords
  user second remove NAME          Let someone sign in without their authenticator app, if it's lost
  server settings                  The ports of the pages, how long sign-ins last, and the clock
  server settings set [--https on|off] [--https-port N] [--http-port N|off] [--idle MINUTES]
      [--time-zone Europe/Berlin] [--time-servers NAMES|usual]
  server certificate               Which one the pages use. server certificate remove ends your own
  server certificate set --from CERTIFICATE --key-file KEY
  server backup FILE [--encrypt]   All settings, also the users' passwords. Not the files of shares
  server restore --from FILE       Take them back, and restart. The array's layout stays if there is one
  settings                         Show how the array starts and when parity is checked
  settings set [--autostart yes|no] [--writes usual|fast|awake] [--check off|week|month|quarter|year] [--weekday DAY]
      [--day N] [--month N] [--start HH:MM] [--stop-at HH:MM] [--correct yes|no]
      [--sleep MINUTES|never] [--short-test DAYS|never] [--long-test DAYS|never]
      [--scrub DAYS|never] [--trim DAYS|never] [--trim-encrypted yes|no] [--pools-at HH:MM] [--full PERCENT]   For pools
      [--share-include DISKS | --share-exclude DISKS]   The array's disks that shares may use
      [--mover-every hour|day|WEEKDAY|never] [--mover-at HH:MM]   When files are moved
      [--mover-above PERCENT] [--mover-older DAYS]   Only from pools that are fuller, and only older files
      [--mover-during-check yes|no] [--mover-compare yes|no]   While parity is checked; read all again before deleting
      [--smb-service yes|no] [--workgroup NAME] [--mac yes|no] [--discovery yes|no]
      [--nfs-service yes|no] [--nfs-3 yes|no]

Choices for every command
  --erase SERIAL      What is on this disk may be lost
  --key-file FILE     Read the key from a file instead of asking. --new-key-file for a new one
  --plan              Only show what would be done
  --yes               Don't ask
  --json              Answers for programs
SLOT is a name such as "disk 1", "parity" or "parity 2".
`

type options struct {
	api.Ask
	plan, yes, json bool
	encrypt         bool // a new pool
	pin, typed      bool // for opening storage
	anyway          bool // lock it even during a parity check
	usb, helper     string
	print           string
	rest            []string
	set             map[string]string // for settings
}

// Main is the whole program.
func Main() {
	if err := Run(api.Dial(socket()), os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "arknas:", err)
		os.Exit(1)
	}
}

func socket() string {
	if s := os.Getenv("ARKNAS_SOCKET"); s != "" {
		return s
	}
	return api.Socket
}

// parse finds the command, whose name may have several words and an option, and its
// choices. Everything it doesn't understand is an error.
func parse(a []string) (string, *options, error) {
	o := &options{set: map[string]string{}}
	var words []string
	flags := map[string]bool{}
	for i := 0; i < len(a); i++ {
		k, v, has := strings.Cut(a[i], "=")
		if !strings.HasPrefix(k, "--") {
			words = append(words, a[i])
			continue
		}
		value := func() (string, error) {
			if has {
				return v, nil
			}
			if i++; i >= len(a) {
				return "", fmt.Errorf("%s needs a value", k)
			}
			return a[i], nil
		}
		text := map[string]*string{"--disk": &o.Disk, "--from": &o.From, "--fs": &o.FS, "--erase": &o.Erase, "--slot": &o.Slot, "--old": &o.Old, "--profile": &o.Profile,
			"--usb": &o.usb, "--helper": &o.helper, "--fingerprint": &o.print}
		settings := []string{"--autostart", "--writes", "--check", "--weekday", "--day", "--month", "--start", "--stop-at", "--sleep", "--short-test", "--long-test", "--scrub", "--trim", "--trim-encrypted", "--pools-at", "--full", "--share-include", "--share-exclude", "--mover-every", "--mover-at", "--mover-above", "--mover-older", "--mover-during-check", "--mover-compare",
			"--primary", "--secondary", "--mover", "--allocation", "--split", "--min-free", "--include", "--exclude", "--comment", "--role", "--shares",
			"--smb", "--access", "--write", "--read", "--time-machine", "--time-machine-size", "--names", "--nfs", "--nfs-access", "--nfs-write", "--nfs-read", "--nfs-owners", "--nfs-root",
			"--smb-service", "--workgroup", "--mac", "--discovery", "--nfs-service", "--nfs-3",
			"--https", "--https-port", "--http-port", "--idle", "--time-zone", "--time-servers"}
		var err error
		switch {
		case text[k] != nil:
			if *text[k], err = value(); k == "--disk" {
				o.Drives = append(o.Drives, o.Disk)
			} else if k == "--erase" {
				o.Lost = append(o.Lost, o.Erase)
			}
		case k == "--key-file" || k == "--new-key-file":
			if v, err = value(); err == nil {
				var b []byte
				if b, err = os.ReadFile(v); err == nil && len(b) == 0 {
					err = fmt.Errorf("%s is empty", v)
				}
				if k == "--key-file" {
					o.KeyFile = b
				} else {
					o.NewKeyFile = b
				}
			}
		case k == "--lose":
			if v, err = value(); err == nil {
				o.Lose = append(o.Lose, v)
			}
		case k == "--place":
			if v, err = value(); err == nil {
				s, d, ok := strings.Cut(v, "=")
				if !ok {
					return "", nil, errors.New(`--place looks like "disk 1=SERIAL". Put ! after the serial number if the disk may be erased`)
				}
				p := array.Place{Slot: s, Disk: strings.TrimSuffix(d, "!")}
				if strings.HasSuffix(d, "!") {
					p.Erase = p.Disk
				}
				o.Places = append(o.Places, p)
			}
		case slices.Contains(settings, k) || k == "--correct" && has:
			v, err = value()
			o.set[k] = v
		case has:
			err = fmt.Errorf("%s doesn't take a value", k)
		case k == "--correct":
			o.Correct = true
			o.set[k] = "yes"
		case k == "--discard":
			o.Discard = true
		case k == "--trust":
			o.Trust = true
		case k == "--encrypt":
			o.encrypt = true
		case k == "--pin":
			o.pin = true
		case k == "--anyway":
			o.anyway = true
		case k == "--passphrase":
			o.typed = true
		case k == "--degraded":
			o.Degraded = true
		case k == "--force":
			o.Force = true
		case k == "--long":
			o.Test = "extended"
		case k == "--plan":
			o.plan = true
		case k == "--yes":
			o.yes = true
		case k == "--json":
			o.json = true
		case k == "--stop" || k == "--maintenance":
			flags[k] = true
		default:
			err = fmt.Errorf("%s isn't known. \"arknas help\" lists everything", k)
		}
		if err != nil {
			return "", nil, err
		}
	}
	known := []string{"array watch", "array journal", "pool journal", "disk list", "disk health", "disk accept", "pool list", "ready", "parity history", "diagnostics", "header backup", "key list", "key add", "key remove", "key lock", "key open", "key sticks", "settings", "settings set", "share list", "share set", "share rename", "share remove", "share import", "mover start", "mover stop", "mover status", "user list", "user add", "user set", "user password", "user remove", "user import", "user second remove", "server settings", "server settings set", "server certificate", "server certificate set", "server certificate remove", "server backup", "server restore", "help"}
	for _, c := range append(array.Commands(), array.CmdStatus) {
		known = append(known, string(c))
	}
	for _, c := range pool.Commands() {
		known = append(known, string(c))
	}
	for n := min(3, len(words)); n > 0; n-- {
		c := strings.Join(words[:n], " ")
		for _, f := range []string{"--stop", "--maintenance"} {
			if flags[f] && slices.Contains(known, c+" "+f) {
				c, flags[f] = c+" "+f, false
			}
		}
		if slices.Contains(known, c) {
			for f, left := range flags {
				if left {
					return "", nil, fmt.Errorf("%s doesn't fit to \"%s\"", f, c)
				}
			}
			o.rest = words[n:]
			return c, o, nil
		}
	}
	if len(words) == 0 {
		return "help", o, nil
	}
	return "", nil, fmt.Errorf("there is no command %q. \"arknas help\" lists all", strings.Join(words, " "))
}

func Run(c *api.Client, a []string, in io.Reader, out io.Writer) error {
	cmd, o, err := parse(a)
	if err != nil {
		return err
	}
	show := func(path string, v any, print func()) error {
		if err := c.Do("GET", path, nil, v); err != nil {
			return err
		}
		if o.json {
			return pretty(out, v)
		}
		print()
		return nil
	}
	want := 0
	switch cmd {
	case "mover start", "disk health", "disk accept", "ready", "key add", "key remove", "share set", "share remove", "user add", "user set", "user password", "user remove", "user second remove", "server backup":
		want = 1
	case "header backup", "share rename", "key lock":
		want = 2
	case "settings set":
	default:
		if slices.Contains(pool.Commands(), pool.Command(cmd)) || cmd != string(array.CmdStatus) && slices.Contains(array.Commands(), array.Command(cmd)) {
			want = 1
		}
	}
	if len(o.rest) == 2 && want == 1 { // disk replace disk 1
		o.rest = []string{o.rest[0] + " " + o.rest[1]}
	}
	if len(o.rest) == 3 && want == 2 {
		o.rest = []string{o.rest[0] + " " + o.rest[1], o.rest[2]}
	}
	if len(o.rest) > want {
		return fmt.Errorf("%q wasn't expected here", o.rest[want])
	}
	switch cmd {
	case "help":
		fmt.Fprint(out, help)
		return nil
	case string(array.CmdStatus):
		var v api.Array
		return show("/array", &v, func() { status(out, v) })
	case "array watch":
		return watch(c, o, out)
	case "array journal":
		var v []api.Event
		return show("/array/journal", &v, func() {
			for _, r := range v {
				what := r.Kind
				if r.Command != "" {
					what += " " + r.Command
				}
				if r.Step > 0 {
					what += " step " + strconv.Itoa(r.Step)
				}
				fmt.Fprintf(out, "%s  %-5d %s  %s\n", when(r.Time), r.Op, what, r.Text)
			}
		})
	case "pool journal":
		var v []pool.Event
		return show("/pools/journal", &v, func() {
			for _, e := range v {
				if len(o.rest) > 0 && e.Pool != o.rest[0] {
					continue
				}
				fmt.Fprintf(out, "%s  %-12s %s%s\n", when(e.Time), e.Pool, e.Command, e.Text)
				for _, s := range e.Steps {
					fmt.Fprintln(out, "    "+s)
				}
				if e.Error != "" {
					fmt.Fprintln(out, "    failed: "+e.Error)
				}
			}
		})
	case "disk list":
		var v []api.Disk
		return show("/disks", &v, func() { drives(out, v) })
	case "disk health", "disk accept":
		return vitals(c, cmd == "disk accept", o, out)
	case "pool list":
		var v []api.Pool
		return show("/pools", &v, func() { pools(out, v) })
	case "ready":
		var v api.Place
		if len(o.rest) != 1 {
			return errors.New("say which folder, such as \"arknas ready /mnt/cache/appdata\"")
		}
		if err := show("/place?path="+url.QueryEscape(o.rest[0]), &v, func() {
			if v.Ready {
				fmt.Fprintln(out, v.Path, "can be used")
			}
		}); err != nil || v.Ready {
			return err
		}
		return fmt.Errorf("%s can't be used now: %s", v.Path, v.Why)
	case "parity history":
		var v []api.Check
		return show("/array/checks", &v, func() {
			for _, r := range v {
				fmt.Fprintln(out, history(r))
			}
		})
	case "diagnostics":
		var b []byte
		if err := c.Do("GET", "/array/diagnostics", nil, &b); err != nil {
			return err
		}
		_, err := out.Write(b)
		return err
	case "header backup":
		if len(o.rest) != 2 {
			return errors.New("say which disk, and the file for the backup")
		}
		// Settings are kept on the boot stick, and a header is too large for that. It also
		// has to be somewhere else than the server.
		if at, err := filepath.Abs(o.rest[1]); err == nil && strings.HasPrefix(at, "/etc/arknas/") {
			return errors.New("that folder is only for settings. Keep the backup away from this server, for example on another computer")
		}
		var b []byte
		from := "/array/header/"
		if _, err := array.ParseSlot(o.rest[0]); err != nil {
			from = "/pools/header/"
		}
		if err := c.Do("GET", from+url.PathEscape(o.rest[0]), nil, &b); err != nil {
			return err
		}
		f, err := os.OpenFile(o.rest[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // never over an older one
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(out, "The backup is in %s. Keep it away from this server. Together with the key it opens the disk.\n", o.rest[1])
		return nil
	case "key sticks":
		var v []unlock.Stick
		return show("/unlock/sticks", &v, func() { sticks(out, v) })
	case "key list", "key add", "key remove", "key lock", "key open":
		r := bufio.NewReader(in)
		return keys(c, cmd, o, func(q string) (string, error) {
			k, err := secret(q, in, r, out)
			if err == nil && k == "" {
				err = errors.New("nothing was entered")
			}
			return k, err
		}, out)
	case "share list", "share set", "share rename", "share remove", "share import":
		return shares(c, cmd, o, in, out)
	case "user list", "user add", "user set", "user password", "user remove", "user import":
		r := bufio.NewReader(in)
		return people(c, cmd, o, func(q string) (string, error) { return secret(q, in, r, out) }, r, out)
	case "user second remove", "server settings", "server settings set", "server certificate", "server certificate set", "server certificate remove", "server backup", "server restore":
		r := bufio.NewReader(in)
		return machine(manager(), cmd, o, func(q string) (string, error) { return secret(q, in, r, out) }, r, out)
	case "mover start", "mover stop", "mover status":
		return moveFiles(c, cmd, o, out)
	case "settings", "settings set":
		return settings(c, cmd == "settings set", o, out)
	}
	return change(c, cmd, o, in, out)
}

func pretty(out io.Writer, v any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// change shows a plan, asks, and follows it to its end.
func change(c *api.Client, cmd string, o *options, in io.Reader, out io.Writer) error {
	about := slices.Contains(pool.Commands(), pool.Command(cmd))
	if !about && (o.Degraded || o.Force || o.encrypt || o.Old != "" || o.Profile != "") {
		return errors.New("--degraded, --force, --encrypt, --old and --profile are only for pools")
	}
	if about {
		o.Disk, o.Erase = "", ""
	} else {
		o.Drives, o.Lost = nil, nil
	}
	if len(o.rest) == 1 && about {
		o.Pool = o.rest[0]
	} else if len(o.rest) == 1 {
		o.Slot = o.rest[0]
	}
	o.Command = cmd
	r := bufio.NewReader(in)
	ask := func(q string) (string, error) {
		k, err := secret(q, in, r, out)
		if err == nil && k == "" {
			err = errors.New("nothing was entered")
		}
		return k, err
	}
	var err error
	format := cmd == string(array.CmdDiskFormat) && strings.HasPrefix(o.FS, "luks:")
	keyed := slices.Contains([]array.Command{array.CmdUnlock, array.CmdChangeKey, array.CmdHeaderRestore}, array.Command(cmd))
	if keyed && o.KeyFile == nil {
		if o.Key, err = ask("Present key: "); err != nil {
			return err
		}
	}
	if o.encrypt && o.KeyFile == nil {
		if o.Key, err = twice(ask, "Key for the new pool: "); err != nil {
			return err
		}
	} else if !o.encrypt && cmd == string(pool.CmdCreate) && o.KeyFile != nil {
		return errors.New("add --encrypt if the new pool should be encrypted")
	}
	var p api.Plan
	err = c.Do("POST", "/array/plans", o.Ask, &p)
	disk := cmd == string(array.CmdDiskEncrypt) || cmd == string(array.CmdDiskDecrypt)
	if (cmd == string(pool.CmdEncrypt) || disk) && o.KeyFile == nil && err != nil && strings.Contains(err.Error(), "a key is needed") {
		if o.Key, err = twice(ask, "Key for it: "); err == nil {
			err = c.Do("POST", "/array/plans", o.Ask, &p)
		}
	} else if (about || disk) && o.KeyFile == nil && err != nil && strings.Contains(err.Error(), "key is needed") {
		if o.Key, err = ask("Its key: "); err == nil {
			err = c.Do("POST", "/array/plans", o.Ask, &p)
		}
	}
	if format && o.KeyFile == nil && err != nil && strings.Contains(err.Error(), "needs a key") {
		if o.Key, err = twice(ask, "Key for encrypted disks: "); err == nil {
			err = c.Do("POST", "/array/plans", o.Ask, &p)
		}
	}
	if (cmd == string(array.CmdChangeKey) || cmd == string(pool.CmdKey)) && o.NewKeyFile == nil && err != nil && strings.Contains(err.Error(), "give both") {
		if o.NewKey, err = twice(ask, "New key: "); err == nil {
			err = c.Do("POST", "/array/plans", o.Ask, &p)
		}
	}
	if err != nil {
		return err
	}
	if o.plan && o.json {
		return pretty(out, p)
	}
	if !o.json {
		list := func(head string, ls []string) {
			if len(ls) > 0 {
				fmt.Fprintln(out, head)
			}
			for i, l := range ls {
				fmt.Fprintf(out, "  %d. %s.\n", i+1, strings.TrimSuffix(l, "."))
			}
		}
		list("This would be done:", p.Steps)
		list("This will be lost:", p.Erases)
		list("Good to know:", p.Risks)
		if p.Seconds > 0 {
			fmt.Fprintf(out, "It takes roughly %s.\n", (time.Duration(p.Seconds) * time.Second).String())
		}
	}
	if o.plan {
		return nil
	}
	if !o.yes {
		fmt.Fprint(out, "Go ahead? Type yes: ")
		l, _ := r.ReadString('\n')
		if strings.TrimSpace(strings.ToLower(l)) != "yes" {
			return errors.New("nothing was changed")
		}
	}
	op, err := c.Run(p.Token)
	if err != nil {
		return err
	}
	if o.json {
		err = pretty(out, op)
	}
	if op.State == "failed" {
		return errors.New(op.Error)
	}
	if o.json {
		return err
	}
	if about {
		fmt.Fprintln(out, "Done.")
		var v []api.Pool
		if err := c.Do("GET", "/pools", nil, &v); err != nil {
			return err
		}
		pools(out, v)
		return nil
	}
	var v api.Array
	if err := c.Do("GET", "/array", nil, &v); err != nil {
		return err
	}
	fmt.Fprintf(out, "Done. The array is %s.\n", v.State)
	if v.Work != nil {
		fmt.Fprintf(out, "A %s is running. \"arknas array watch\" follows it.\n", v.Work.What)
	}
	return nil
}

// secret asks for a key without showing it.
func secret(q string, in io.Reader, r *bufio.Reader, out io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok {
		if i, err := f.Stat(); err == nil && i.Mode()&os.ModeCharDevice != 0 {
			tty := func(a string) error {
				c := exec.Command("stty", a)
				c.Stdin = f
				return c.Run()
			}
			fmt.Fprint(out, q)
			if err := tty("-echo"); err != nil {
				return "", errors.New("this terminal can't hide what is typed. Use --key-file")
			}
			stop := make(chan os.Signal, 1) // the terminal has to be right again in any case
			signal.Notify(stop, os.Interrupt)
			defer signal.Stop(stop)
			done := make(chan bool)
			defer close(done)
			go func() {
				select {
				case <-stop:
					tty("echo")
					fmt.Fprintln(out)
					os.Exit(1)
				case <-done:
				}
			}()
			defer fmt.Fprintln(out)
			defer tty("echo")
		}
	}
	l, err := r.ReadString('\n')
	if err != nil && l == "" {
		return "", errors.New("no key was given")
	}
	return strings.TrimRight(l, "\r\n"), nil
}

func twice(ask func(string) (string, error), q string) (string, error) {
	a, err := ask(q)
	if err != nil {
		return "", err
	}
	b, err := ask("Once more: ")
	if err == nil && a != b {
		err = errors.New("the two aren't the same")
	}
	return a, err
}

func watch(c *api.Client, o *options, out io.Writer) error {
	r, err := c.HTTP.Get("http://arknas" + api.Base + "/array/events")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if o.json {
		_, err := io.Copy(out, r.Body)
		return err
	}
	d := json.NewDecoder(r.Body)
	for {
		var v api.Array
		if err := d.Decode(&v); err != nil {
			return errors.New("the connection ended")
		}
		fmt.Fprintf(out, "\n%s\n", time.Now().Format("15:04:05"))
		status(out, v)
	}
}

func size(b uint64) string {
	switch {
	case b >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(b)/1e12)
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(b)/1e6)
}

func when(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }

func work(w api.Work) string {
	s := fmt.Sprintf("%s: %d%% of %s", strings.ToUpper(w.What[:1])+w.What[1:], w.Percent, size(w.Total))
	if w.Disk != "" {
		s += " on " + w.Disk
	}
	if w.Paused {
		s += ", paused"
	}
	if w.Errors > 0 {
		s += fmt.Sprintf(", %d errors", w.Errors)
	}
	switch {
	case w.Problem != "":
		s += ". It ended early: " + w.Problem
	case w.Ended:
		s += ", finished"
	}
	return s
}

func status(out io.Writer, v api.Array) {
	fmt.Fprintf(out, "The array is %s.", v.State)
	if v.Busy {
		fmt.Fprint(out, " A change is being carried out.")
	}
	fmt.Fprintln(out)
	for _, t := range []string{v.Error, v.Stick, v.Cut} {
		if t != "" {
			fmt.Fprintln(out, t)
		}
	}
	if len(v.Slots) > 0 {
		t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(t, "\nSLOT\tCONDITION\tSIZE\tDISK\tDEVICE\tERRORS\tFILES")
		for _, s := range v.Slots {
			files := s.Filesystem
			if s.Mounted != "" {
				files += " at " + s.Mounted
			} else if s.Locked {
				files = "locked"
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", s.Name, s.Condition, size(s.Bytes), s.Disk, s.Device, s.Errors, files)
		}
		t.Flush()
	}
	for _, s := range v.Slots {
		if s.Detail != "" {
			fmt.Fprintf(out, "%s: %s\n", s.Name, s.Detail)
		}
	}
	if v.Work != nil {
		fmt.Fprintln(out, "\n"+work(*v.Work))
	}
	for _, w := range v.Jobs {
		fmt.Fprintln(out, work(w))
	}
	if len(v.Notices) > 0 {
		fmt.Fprintln(out, "\nWhat isn't in order:")
		for _, n := range v.Notices {
			fmt.Fprintln(out, "- "+n.Text)
		}
	}
	if len(v.Alerts) > 0 {
		fmt.Fprintln(out, "\nLook into this:")
		for _, a := range v.Alerts {
			fmt.Fprintln(out, "- "+alert(a))
		}
	}
	if r := v.Recovery; r != nil {
		fmt.Fprintln(out, "\n"+r.Text)
		for _, x := range r.Options {
			best := ""
			if x.Best {
				best = " (recommended)"
			}
			fmt.Fprintf(out, "- %s%s\n", x.Text, best)
		}
	}
	if v.LastRun != nil {
		fmt.Fprintln(out, "\nLast parity check: "+history(*v.LastRun))
	}
}

func history(c api.Check) string {
	s := when(c.Began) + ", by " + c.By
	if c.Correct {
		s += ", correcting"
	}
	end := c.Outcome
	if end == "" {
		end = "running"
	}
	s += fmt.Sprintf(": %s at %d%%, %d errors", end, c.Percent, c.Errors)
	if c.Advice != "" {
		s += ". " + c.Advice
	}
	return s
}

func drives(out io.Writer, v []api.Disk) {
	if len(v) == 0 {
		fmt.Fprintln(out, "Every connected drive is part of the array.")
	}
	for _, d := range v {
		fmt.Fprintf(out, "%s  %s  %s  %s\n", d.Serial, d.Model, size(uint64(d.Bytes)), d.Device)
		for _, h := range d.Holds {
			fmt.Fprintln(out, "  holds "+h)
		}
		for _, r := range d.Refuse {
			fmt.Fprintln(out, "  can't be used: "+r)
		}
	}
}

// number understands a whole number, or "never".
func number(s string) (int, error) {
	if s == "never" {
		return 0, nil
	}
	return strconv.Atoi(s)
}

func alert(a api.Alert) string {
	who := a.Name
	if who == "" {
		who = a.Drive
	}
	if who != "" {
		who += ": "
	}
	return fmt.Sprintf("%s: %s%s. %s", strings.ToUpper(a.Level[:1])+a.Level[1:], who, strings.TrimSuffix(a.Text, "."), a.Do)
}

// vitals shows the health of one drive or all.
func vitals(c *api.Client, accept bool, o *options, out io.Writer) error {
	one := o.Disk
	if len(o.rest) == 1 {
		one = o.rest[0]
	}
	method, path := "GET", "/drives"
	if accept {
		if one == "" {
			return errors.New("say which drive, by its serial number")
		}
		method, path = "POST", "/drives/"+url.PathEscape(one)+"/accept"
	}
	var v []api.Drive
	if err := c.Do(method, path, nil, &v); err != nil {
		return err
	}
	if one != "" {
		v = slices.DeleteFunc(v, func(d api.Drive) bool { return d.ID != one && d.Name != one && !strings.HasSuffix(d.ID, "_"+one) })
		if len(v) == 0 {
			return fmt.Errorf("the drive %s isn't connected", one)
		}
	}
	if o.json {
		return pretty(out, v)
	}
	t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "DRIVE\tDEVICE\tPLACE\tHEALTH\tTEMPERATURE\tRUNNING FOR\tPOWER")
	for _, d := range v {
		how, temp, hours := "ok", "", ""
		for _, a := range d.Alerts {
			if how == "ok" || a.Level == "urgent" {
				how = a.Level
			}
		}
		if how == "ok" && (d.Silent || d.Read.IsZero()) {
			how = "not known"
		}
		if d.Celsius > 0 {
			temp = fmt.Sprintf("%d °C", d.Celsius)
		}
		if d.Hours > 0 {
			hours = fmt.Sprintf("%d hours", d.Hours)
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Device, d.Name, how, temp, hours, d.Power)
	}
	t.Flush()
	for _, d := range v {
		for _, a := range d.Alerts {
			fmt.Fprintln(out, alert(a))
		}
		if d.Testing != "" {
			fmt.Fprintf(out, "%s: a test (%s) is running, %d%% left\n", d.ID, d.Testing, d.Left)
		}
		if one == "" {
			continue
		}
		if d.Trouble != "" {
			fmt.Fprintln(out, d.Trouble)
		}
		if d.Silent {
			fmt.Fprintln(out, "This drive doesn't report its health.")
		} else if !d.Read.IsZero() {
			fmt.Fprintf(out, "Sectors replaced: %d. Sectors that can't be read: %d. Errors that weren't corrected: %d. Transfer errors: %d. Read %s.\n", d.Replaced, d.Pending, d.Lost, d.Cable, when(d.Read))
		}
		if d.Wear != nil {
			fmt.Fprintf(out, "%d%% of the writes it's made for are used up.\n", *d.Wear)
		}
		if d.Restless != "" {
			fmt.Fprintln(out, "It doesn't sleep: "+d.Restless)
		}
		for _, r := range d.Tests {
			fmt.Fprintf(out, "%s  %s test, by %s: %s. %s\n", when(r.Ended), r.Kind, r.By, r.Outcome, r.Text)
		}
		for _, w := range d.Wakes {
			who := w.Who
			if who == "" {
				who = "something unknown"
			}
			fmt.Fprintf(out, "%s  woken by %s after %s\n", when(w.Time), who, (time.Duration(w.Slept) * time.Second).String())
		}
	}
	return nil
}

func settings(c *api.Client, set bool, o *options, out io.Writer) error {
	var s api.Settings
	if err := c.Do("GET", "/array/settings", nil, &s); err != nil {
		return err
	}
	if set {
		if len(o.set) == 0 {
			return errors.New("say what to change. \"arknas help\" lists the choices")
		}
		p := &s.Parity
		for k, v := range o.set {
			var err error
			yes := v == "yes"
			if (k == "--autostart" || k == "--correct" || k == "--trim-encrypted" || k == "--mover-during-check" || k == "--mover-compare" || k == "--smb-service" || k == "--mac" || k == "--discovery" || k == "--nfs-service" || k == "--nfs-3") && !yes && v != "no" {
				return fmt.Errorf("%s is yes or no", k)
			}
			switch k {
			case "--autostart":
				s.Autostart = yes
			case "--writes":
				s.Writes = v
			case "--correct":
				p.Correct = yes
			case "--check":
				p.Every = v
			case "--weekday":
				p.Weekday, err = api.Weekday(v)
			case "--day":
				p.Day, err = strconv.Atoi(v)
			case "--month":
				var n int
				n, err = strconv.Atoi(v)
				p.Month = time.Month(n)
			case "--sleep":
				s.Disks.Sleep, err = number(v)
			case "--short-test":
				s.Disks.Short, err = number(v)
			case "--long-test":
				s.Disks.Extended, err = number(v)
			case "--scrub":
				s.Pools.Scrub, err = number(v)
			case "--trim":
				s.Pools.Trim, err = number(v)
			case "--trim-encrypted":
				s.Pools.Hide = !yes
			case "--pools-at":
				s.Pools.From, err = api.Clock(v)
			case "--full":
				s.Pools.Full, err = strconv.Atoi(v)
			case "--share-include":
				s.Shares.Include, s.Shares.Exclude = some(v), []string{}
			case "--share-exclude":
				s.Shares.Include, s.Shares.Exclude = []string{}, some(v)
			case "--mover-every":
				if d, e := api.Weekday(v); e == nil {
					s.Mover.Every, s.Mover.Weekday = "week", strings.ToLower(d.String())
				} else {
					s.Mover.Every = v
				}
			case "--mover-at":
				s.Mover.At = v
			case "--mover-above":
				s.Mover.OnlyAbove, err = strconv.Atoi(strings.TrimSuffix(v, "%"))
			case "--mover-older":
				s.Mover.OlderThan, err = strconv.Atoi(v)
			case "--mover-during-check":
				s.Mover.DuringCheck = yes
			case "--mover-compare":
				s.Mover.Compare = yes
			case "--smb-service":
				s.SMB.Enabled = yes
			case "--workgroup":
				s.SMB.Workgroup = v
			case "--mac":
				s.SMB.Mac = yes
			case "--discovery":
				s.SMB.Discovery = yes
			case "--nfs-service":
				s.NFS.Enabled = yes
			case "--nfs-3":
				s.NFS.Three = yes
			case "--start":
				p.From, err = api.Clock(v)
			case "--stop-at":
				p.To, err = api.Clock(v)
			default:
				err = errors.New("that is for a share")
			}
			if err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
		if err := c.Do("PUT", "/array/settings", s, &s); err != nil {
			return err
		}
	}
	if o.json {
		return pretty(out, s)
	}
	start := "waits for someone to start it"
	if s.Autostart {
		start = "starts by itself if every disk is in order"
	}
	fmt.Fprintf(out, "When the server starts, the array %s.\n", start)
	fmt.Fprintln(out, map[string]string{"usual": "Writing wakes only the disk and parity.", "fast": "Writing uses all disks, which is faster.", "awake": "Writing uses all disks and is faster, as long as none of them sleeps."}[s.Writes])
	every := func(n int, unit, text string) string {
		if n == 0 {
			return text + " never"
		}
		return fmt.Sprintf("%s every %d %s", text, n, unit)
	}
	rest := "Hard disks never sleep."
	if s.Disks.Sleep > 0 {
		rest = fmt.Sprintf("Hard disks sleep after %d minutes without use.", s.Disks.Sleep)
	}
	fmt.Fprintf(out, "%s %s, %s.\n", rest, every(s.Disks.Short, "days", "Short tests run"), every(s.Disks.Extended, "days", "long ones"))
	fmt.Fprintf(out, "%s, %s, from %s on. You are warned when a pool is %d%% full.\n", every(s.Pools.Scrub, "days", "Pools are scrubbed"), every(s.Pools.Trim, "days", "SSDs of pools are trimmed"), api.Hours(s.Pools.From), s.Pools.Full)
	m := s.Mover
	when := map[string]string{"hour": "every hour", "day": "every day at " + m.At, "week": "every " + strings.ToUpper(m.Weekday[:1]) + m.Weekday[1:] + " at " + m.At, "never": "only when someone starts it"}[m.Every]
	if m.OnlyAbove > 0 {
		when += fmt.Sprintf(", from pools that are more than %d%% full", m.OnlyAbove)
	}
	if m.OlderThan > 0 {
		when += fmt.Sprintf(", and only files older than %d days", m.OlderThan)
	}
	fmt.Fprintf(out, "The mover runs %s.\n", when)
	p := s.Parity
	if p.Every == "off" {
		fmt.Fprintln(out, "Parity is never checked by itself, except after a power cut.")
		return nil
	}
	day := map[string]string{"week": "on " + p.Weekday.String(), "month": fmt.Sprintf("on day %d", p.Day),
		"quarter": fmt.Sprintf("on day %d of %s and every third month after it", p.Day, p.Month), "year": fmt.Sprintf("on %d %s", p.Day, p.Month)}[p.Every]
	until := "until it's finished"
	if p.From != p.To {
		until = "until " + api.Hours(p.To) + ", and goes on the next night if it isn't finished"
	}
	what := "It only looks for errors."
	if p.Correct {
		what = "It corrects parity if it finds errors."
	}
	fmt.Fprintf(out, "Parity is checked every %s %s, from %s %s. %s\n", p.Every, day, api.Hours(p.From), until, what)
	return nil
}
