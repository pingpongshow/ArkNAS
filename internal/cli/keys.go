package cli

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"arrayinspect/internal/api"
	"arrayinspect/internal/unlock"
)

// keys is about the ways to open encrypted storage.
func keys(c *api.Client, cmd string, o *options, ask func(string) (string, error), out io.Writer) (err error) {
	var u api.Unlocking
	name := ""
	if len(o.rest) == 1 {
		name = o.rest[0]
	}
	if name == "" && (cmd == "key add" || cmd == "key remove") {
		return errors.New("say which name the way has")
	}
	switch cmd {
	case "key list":
		err = c.Do("GET", "/unlock", nil, &u)
	case "key remove":
		err = c.Do("DELETE", "/unlock/ways/"+url.PathEscape(name), nil, &u)
	case "key open":
		a := api.Opening{Key: string(o.KeyFile)}
		if o.pin {
			a.PIN, err = ask("PIN: ")
		} else if o.KeyFile == nil && o.typed {
			a.Key, err = ask("Passphrase: ")
		}
		if err == nil {
			err = c.Do("POST", "/unlock", a, &u)
		}
	case "key add":
		a := api.NewWay{Name: name, Stick: o.usb, URL: o.helper, Fingerprint: o.print}
		if o.pin {
			if a.PIN, err = twice(ask, "New PIN: "); err != nil {
				return err
			}
		}
		if a.Key, err = ask("Passphrase of the storage: "); err != nil {
			return err
		}
		if a.Again, err = ask("The same once more: "); err != nil {
			return err
		}
		err = c.Do("POST", "/unlock/ways", a, &u)
	}
	if err != nil {
		return err
	}
	if o.json {
		return pretty(out, u)
	}
	if len(u.Waiting) > 0 {
		fmt.Fprintln(out, "Waiting for a key: "+strings.Join(u.Waiting, ", "))
	}
	fmt.Fprintln(out, "The passphrase always opens the storage.")
	for _, w := range u.Ways {
		var parts []string
		if w.USB != nil {
			parts = append(parts, "the stick "+w.USB.Stick)
		}
		if w.Helper != nil {
			parts = append(parts, "the helper at "+w.Helper.URL)
		}
		if w.PIN {
			parts = append(parts, "a PIN")
		}
		fmt.Fprintf(out, "%s: %s\n", w.Name, strings.Join(parts, ", together with "))
		if w.Error != "" {
			fmt.Fprintln(out, "  the last time: "+w.Error)
		}
	}
	for _, n := range u.Notes {
		fmt.Fprintln(out, "- "+strings.TrimSuffix(n, ".")+".")
	}
	return nil
}

func sticks(out io.Writer, ss []unlock.Stick) {
	if len(ss) == 0 {
		fmt.Fprintln(out, "No USB stick is plugged in.")
	}
	for _, s := range ss {
		text := "can be used"
		if s.Refuse != "" {
			text = s.Refuse
		}
		fmt.Fprintln(out, strings.Join(strings.Fields(s.Model+" "+s.Serial+" "+s.Volume+" "+s.Label), " ")+": "+text)
	}
}
