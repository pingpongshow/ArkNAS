package stick

import "errors"

// ErrOld says that the stick's menu is from before there were such options.
var ErrOld = errors.New("this stick was made with an older version, which has no own boot options. Make a new stick to use them. Your settings can be taken over")

func readLine(disk, file string) (string, error) {
	r, err := OpenRegion(disk, optionsPath+file, false)
	if err != nil {
		return "", ErrOld
	}
	defer r.Close()
	b := make([]byte, EnvSize)
	if _, err := r.ReadAt(b, 0); err != nil {
		return "", err
	}
	return parseLine(b)
}

// ReadOptions says which options are used, and which are to be tried.
func ReadOptions(disk string) (o Options, used, next string, err error) {
	m, err := readEnv(disk)
	if err != nil {
		return o, "", "", err
	}
	o = OptionsFrom(m)
	a, err := readLine(disk, "a")
	if err != nil {
		return o, "", "", err
	}
	b, err := readLine(disk, "b")
	if err != nil {
		return o, "", "", err
	}
	lines := map[string]string{"a": a, "b": b}
	return o, lines[o.Used], lines[o.New], nil
}

// TryOptions lets the next start use these, once.
func TryOptions(disk, line string) error {
	o, used, _, err := ReadOptions(disk)
	if err != nil {
		return err
	}
	b, err := formatLine(line)
	if err != nil {
		return err
	}
	line, _ = parseLine(b)
	// What was to be tried before is off first, because its file may be written now.
	if err := writeEnv(disk, Options{Used: o.Used}.env()); err != nil || line == used {
		return err
	}
	to := none
	if line != "" {
		to = o.file()
		r, err := OpenRegion(disk, optionsPath+to, true)
		if err != nil {
			return err
		}
		defer r.Close()
		if _, err := r.WriteAt(b, 0); err != nil {
			return err
		}
		if err := r.Sync(); err != nil {
			return err
		}
		if got, err := readLine(disk, to); err != nil || got != line {
			return errors.New("the stick didn't keep the boot options; replace it soon")
		}
	}
	return writeEnv(disk, Options{Used: o.Used, New: to, Try: true}.env())
}

// KeepOptions keeps those with which the server started, because it runs well.
func KeepOptions(disk string) error {
	m, err := readEnv(disk)
	if err != nil {
		return err
	}
	return writeEnv(disk, OptionsFrom(m).Confirm().env())
}
