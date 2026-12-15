package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"arrayinspect/internal/api"
	"arrayinspect/internal/manage"
)

// manager connects to the management service. Root on the server itself needs no password.
func manager() *api.Client {
	if s := os.Getenv("ARKNAS_MANAGER_SOCKET"); s != "" {
		return api.Dial(s)
	}
	return api.Dial(manage.Socket)
}

// machine is about the server itself and its pages.
func machine(c *api.Client, cmd string, o *options, ask func(string) (string, error), r *bufio.Reader, out io.Writer) error {
	if len(o.set) > 0 && cmd != "server settings set" {
		return fmt.Errorf("there are choices in it that don't fit to %q", cmd)
	}
	sure := func(q string) error {
		if o.yes {
			return nil
		}
		fmt.Fprint(out, q+" (yes/no) ")
		if a, _ := r.ReadString('\n'); strings.TrimSpace(a) != "yes" {
			return errors.New("nothing was changed")
		}
		return nil
	}
	switch cmd {
	case "user second remove":
		if len(o.rest) != 1 {
			return errors.New("say whose authenticator app isn't needed any more")
		}
		var me manage.Me
		if err := c.Do("DELETE", "/auth/second/"+url.PathEscape(o.rest[0]), nil, &me); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s can sign in with the password alone now.\n", o.rest[0])
		return nil
	case "server settings", "server settings set":
		var x manage.Machine
		if err := c.Do("GET", "/system/settings", nil, &x); err != nil {
			return err
		}
		was := x
		if cmd == "server settings set" {
			if len(o.set) == 0 {
				return errors.New("say what to change. \"arknas help\" lists the choices")
			}
			for k, v := range o.set {
				var err error
				switch k {
				case "--https":
					if v != "on" && v != "off" {
						return errors.New("--https is on or off")
					}
					x.Secure = v == "on"
				case "--https-port":
					x.HTTPS, err = strconv.Atoi(v)
				case "--http-port":
					if x.HTTP = 0; v != "off" {
						x.HTTP, err = strconv.Atoi(v)
					}
				case "--idle":
					x.Idle, err = strconv.Atoi(v)
				case "--time-zone":
					x.Zone = v
				case "--time-servers":
					if x.Time = []string{}; v != "usual" {
						x.Time = strings.Split(v, ",")
					}
				default:
					return fmt.Errorf("%s doesn't fit to %q", k, cmd)
				}
				if err != nil {
					return fmt.Errorf("%s has to be a number", k)
				}
			}
			if err := c.Do("PUT", "/system/settings", x, &x); err != nil {
				return err
			}
		}
		if o.json {
			return pretty(out, x)
		}
		pages, times := fmt.Sprintf("http:// on port %d, unencrypted. https:// is off", x.HTTP), "the usual ones"
		if x.Secure {
			plain := "off"
			if x.HTTP != 0 {
				plain = "port " + strconv.Itoa(x.HTTP)
			}
			pages = fmt.Sprintf("https:// on port %d; http:// only leads there: %s", x.HTTPS, plain)
		}
		if len(x.Time) > 0 {
			times = strings.Join(x.Time, ", ")
		}
		fmt.Fprintf(out, "Pages:         %s\nSign-ins end:  after %d minutes without use\nTime zone:     %s\nTime servers:  %s\n", pages, x.Idle, x.Zone, times)
		if was.Secure != x.Secure || was.HTTPS != x.HTTPS || was.HTTP != x.HTTP {
			fmt.Fprintln(out, "The pages move to the new port in a moment.")
		}
		return nil
	case "server certificate", "server certificate set", "server certificate remove":
		var x manage.CertSeen
		var err error
		switch {
		case cmd == "server certificate":
			err = c.Do("GET", "/system/certificate", nil, &x)
		case cmd == "server certificate remove":
			err = c.Do("PUT", "/system/certificate", manage.Pair{}, &x)
		case o.From == "" || o.KeyFile == nil:
			return errors.New("say which files: --from CERTIFICATE --key-file KEY")
		default:
			b, e := os.ReadFile(o.From)
			if e != nil {
				return e
			}
			err = c.Do("PUT", "/system/certificate", manage.Pair{Cert: string(b), Key: string(o.KeyFile)}, &x)
		}
		if err != nil {
			return err
		}
		if o.json {
			return pretty(out, x)
		}
		kind := "made by the server itself, so browsers warn about it once"
		if x.Own {
			kind = "your own, issued by " + x.By
		}
		fmt.Fprintf(out, "Certificate:  %s\nFor:          %s\nEnds:         %s\nFingerprint:  %s\n", kind, strings.Join(x.Names, ", "), x.Ends.Local().Format("2006-01-02"), x.Fingerprint)
		return nil
	case "server backup":
		if len(o.rest) != 1 {
			return errors.New("say into which file")
		}
		if at, err := filepath.Abs(o.rest[0]); err == nil && strings.HasPrefix(at, "/etc/arknas/") {
			return errors.New("that folder is what the backup is made of. Keep it away from this server, for example on another computer")
		}
		var w manage.BackupWish
		if o.encrypt {
			if o.KeyFile != nil {
				w.Passphrase = string(o.KeyFile)
			} else {
				p, err := twice(ask, "Passphrase for the backup: ")
				if err != nil {
					return err
				}
				if p == "" {
					return errors.New("nothing was entered")
				}
				w.Passphrase = p
			}
		}
		var b []byte
		if err := c.Do("POST", "/system/backup", w, &b); err != nil {
			return err
		}
		f, err := os.OpenFile(o.rest[0], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, bytes.NewReader(b))
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			os.Remove(o.rest[0])
			return err
		}
		fmt.Fprintf(out, "%s has all settings of this server, but no files of its shares.\n", o.rest[0])
		if !o.encrypt {
			fmt.Fprintln(out, "It isn't encrypted. Whoever has it could find out weak passwords, so keep it safe.")
		}
		return nil
	case "server restore":
		if o.From == "" {
			return errors.New("say which backup with --from FILE")
		}
		b, err := os.ReadFile(o.From)
		if err != nil {
			return err
		}
		x, v := manage.Restoring{Backup: b, Passphrase: string(o.KeyFile)}, manage.Restored{}
		err = c.Do("POST", "/system/restore", x, &v)
		var f api.Failed
		if errors.As(err, &f) && f.Code == "passphrase" && x.Passphrase == "" {
			if x.Passphrase, err = ask("Passphrase of the backup: "); err != nil {
				return err
			}
			err = c.Do("POST", "/system/restore", x, &v)
		}
		if err != nil {
			return err
		}
		if o.json {
			if err := pretty(out, v); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(out, "Backup of %s from %s, version %s:\n", v.Server, v.Made.Local().Format("2006-01-02 15:04"), v.Version)
			for i, s := range v.Steps {
				fmt.Fprintf(out, "  %d. %s\n", i+1, s)
			}
		}
		if o.plan {
			return nil
		}
		if err := sure("Use this backup and restart?"); err != nil {
			return err
		}
		x.Take = true
		if err := c.Do("POST", "/system/restore", x, &v); err != nil {
			return err
		}
		if !o.json {
			fmt.Fprintln(out, "The server restarts now.")
		}
		return nil
	}
	return fmt.Errorf("there is no command %q", cmd)
}
