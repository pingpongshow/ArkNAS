package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"

	"arrayinspect/internal/api"
	"arrayinspect/internal/users"
)

// people is about who may use shares over the network.
func people(c *api.Client, cmd string, o *options, ask func(string) (string, error), in io.Reader, out io.Writer) error {
	for k := range o.set {
		if cmd != "user add" && cmd != "user set" {
			return fmt.Errorf("%s doesn't fit to %q", k, cmd)
		}
	}
	var v api.People
	var err error
	path := ""
	if len(o.rest) == 1 {
		path = "/users/" + url.PathEscape(o.rest[0])
	}
	switch cmd {
	case "user list":
		err = c.Do("GET", "/users", nil, &v)
	case "user remove":
		err = c.Do("DELETE", path, nil, &v)
	case "user add", "user password", "user set":
		if err := c.Do("GET", "/users", nil, &v); err != nil {
			return err
		}
		has := false
		for _, u := range v.Users {
			has = has || u.Name == o.rest[0]
		}
		if has == (cmd == "user add") {
			if has {
				return fmt.Errorf("%s is a user already. Use \"user set\" or \"user password\" to change them", o.rest[0])
			}
			return fmt.Errorf("there is no user %s", o.rest[0])
		}
		x := api.Person{Password: strings.TrimRight(string(o.KeyFile), "\r\n"), Role: o.set["--role"]}
		if t, ok := o.set["--shares"]; ok {
			b := t == "yes"
			if !b && t != "no" {
				return errors.New("--shares is yes or no")
			}
			x.Shares = &b
		}
		if t, ok := o.set["--comment"]; ok {
			x.Comment = &t
		}
		if needs := cmd != "user set" || x.Role != "" && x.Role != users.Share; o.KeyFile == nil && needs {
			p, err := twice(ask, "Password for "+o.rest[0]+": ")
			if err != nil {
				return err
			}
			x.Password = p
		}
		if len(x.Password) == 0 && (cmd != "user set" || o.KeyFile != nil) {
			return errors.New("the password is empty")
		}
		err = c.Do("PUT", path, x, &v)
	case "user import":
		return importUsers(c, o, in, out)
	}
	if err != nil {
		return err
	}
	if o.json {
		return pretty(out, v)
	}
	if cmd == "user list" {
		listUsers(out, v.Users)
	}
	return nil
}

func listUsers(out io.Writer, us []users.User) {
	if len(us) == 0 {
		fmt.Fprintln(out, "There are no users yet. Make one with \"user add NAME\".")
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "USER\tNUMBER\tROLE\tPASSWORD\tCOMMENT")
	for _, u := range us {
		p := "set"
		if !u.Password {
			p = "none yet"
		} else if !u.Shares {
			p = "set, not for shares"
		}
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\n", u.Name, u.Number, u.Role, p, u.Comment)
	}
	w.Flush()
}

func importUsers(c *api.Client, o *options, in io.Reader, out io.Writer) error {
	if o.From == "" {
		return errors.New("say where the copy of the Unraid config folder is, with --from")
	}
	var v users.Offer
	if err := c.Do("POST", "/users/import", api.Takeover{From: o.From}, &v); err != nil {
		return err
	}
	if !o.json {
		listUsers(out, v.Users)
		for _, n := range v.Notes {
			fmt.Fprintln(out, "-", n)
		}
	}
	if !o.plan {
		if !o.yes {
			fmt.Fprint(out, "Take over these users? (yes/no) ")
			if a, _ := bufio.NewReader(in).ReadString('\n'); strings.TrimSpace(a) != "yes" {
				return errors.New("nothing was changed")
			}
		}
		was := len(v.Notes)
		if err := c.Do("POST", "/users/import", api.Takeover{From: o.From, Take: true}, &v); err != nil {
			return err
		}
		if !o.json {
			for _, n := range v.Notes[min(was, len(v.Notes)):] {
				fmt.Fprintln(out, "-", n)
			}
		}
	}
	if o.json {
		return pretty(out, v)
	}
	return nil
}
