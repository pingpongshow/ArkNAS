// Command arknas-stick writes ArkNAS to a USB stick, on Windows, a Mac or Linux. It asks
// simple questions, and only ever offers sticks.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/stickmaker"
)

// trust is put in when this is built. It names the key with which images are signed.
var trust string

const imageName = "arknas-stick.img"

func main() {
	image := flag.String("image", "", "the image, if it isn't in the same folder as this program")
	list := flag.Bool("list", false, "only show the drives, and why some aren't offered")
	in := bufio.NewReader(os.Stdin)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "arknas-stick writes ArkNAS to a USB stick. Start it without anything, and it asks.")
		flag.PrintDefaults()
	}
	flag.Parse()
	err := run(in, *image, *list)
	if err != nil {
		fmt.Printf("\n%s.\n", strings.TrimSuffix(capital(err.Error()), "."))
	}
	if !*list && os.PathSeparator == '\\' { // the window would be gone at once
		fmt.Print("\nPress Enter to close this window.")
		in.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var errNo = errors.New("nothing was changed")

func ask(in *bufio.Reader, q string) (string, error) {
	fmt.Print(q)
	s, err := in.ReadString('\n')
	if err != nil && s == "" {
		return "", errNo
	}
	return strings.TrimSpace(s), nil
}

// find looks for the image where people have it.
func find(image string) (string, error) {
	if image != "" {
		return filepath.Abs(image)
	}
	var dirs []string
	if me, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(me))
	}
	if d, err := os.Getwd(); err == nil {
		dirs = append(dirs, d)
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "Downloads"))
	}
	for _, d := range dirs {
		if i, err := os.Stat(filepath.Join(d, imageName)); err == nil && i.Mode().IsRegular() {
			return filepath.Join(d, imageName), nil
		}
	}
	return "", fmt.Errorf("the file %s isn't here. Put it and %s.sig in the same folder as this program", imageName, imageName)
}

// progress shows how far something is, and how long it still takes.
func progress(what string) func(done, all int64) {
	began, last := time.Now(), time.Time{}
	return func(done, all int64) {
		if done < all && time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		left := ""
		if t := time.Since(began); done < all && t > 3*time.Second {
			left = fmt.Sprintf(", about %d minutes left", int(float64(t)*float64(all-done)/float64(done)/float64(time.Minute))+1)
		}
		fmt.Printf("\r%s: %d%%%s%s", what, done*100/all, left, strings.Repeat(" ", 30-min(len(left), 30)))
		if done >= all {
			fmt.Println()
		}
	}
}

func say(d stickmaker.Disk) string {
	s := fmt.Sprintf("%s, %s", d.Name, d.Size())
	if d.Name == "" {
		s = "Without a name, " + d.Size()
	}
	if len(d.Volumes) > 0 {
		s += ", with " + strings.Join(d.Volumes, " and ")
	}
	return s
}

func run(in *bufio.Reader, image string, list bool) error {
	if list {
		ds, err := stickmaker.Disks()
		if err != nil {
			return err
		}
		for _, d := range ds {
			why := d.Why(0)
			if why == "" {
				why = "can be used"
			}
			fmt.Printf("%s: %s: %s\n", d.ID, say(d), why)
		}
		return nil
	}
	fmt.Println("This writes ArkNAS to a USB stick. Everything on the stick will be erased.")
	var t bundle.Trust
	if err := json.Unmarshal([]byte(trust), &t); err != nil {
		return errors.New("this program was built without the key for checking images")
	}
	image, err := find(image)
	if err != nil {
		return err
	}
	if !stickmaker.Admin() {
		fmt.Println("\nWriting to a stick needs the rights of an administrator. Your computer asks for them now.")
		return stickmaker.Again([]string{"-image", image})
	}
	fmt.Printf("\nThe image is %s\n", image)
	s, err := stickmaker.Check(image, t, progress("Checking it"))
	if err != nil {
		return err
	}
	fmt.Printf("It's genuine: ArkNAS %s, build %d.\n", s.Version, s.Build)

	var d stickmaker.Disk
	for {
		ds, err := stickmaker.Disks()
		if err != nil {
			return err
		}
		ok := slices.DeleteFunc(slices.Clone(ds), func(d stickmaker.Disk) bool { return d.Why(s.Size) != "" })
		fmt.Println()
		for i, d := range ok {
			fmt.Printf("  %d  %s\n", i+1, say(d))
		}
		for _, d := range ds {
			if w := d.Why(s.Size); w != "" && d.USB && !d.System { // the others are nobody's question
				fmt.Printf("  -  %s: not offered, %s\n", say(d), w)
			}
		}
		q := "\nWhich stick? Type its number. Enter looks again, and q ends this: "
		if len(ok) == 0 {
			q = "There is no stick that can be used. It needs at least " + stickmaker.Disk{Bytes: s.Size + 5e8}.Size() + ". Plug one in and press Enter, or type q: "
		}
		a, err := ask(in, q)
		if err != nil || a == "q" {
			return errNo
		}
		if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= len(ok) {
			d = ok[n-1]
			break
		}
	}
	a, err := ask(in, fmt.Sprintf("\nEverything on this stick will be gone:\n  %s\nType erase to go on: ", say(d)))
	if err != nil || !strings.EqualFold(a, "erase") {
		return errNo
	}
	// Somebody may have changed sticks while this waited.
	now, err := stickmaker.Disks()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(now, func(o stickmaker.Disk) bool { return o.Same(d) && o.Why(s.Size) == "" }) {
		return errors.New("this stick isn't there any more, so nothing was changed. Start again")
	}
	f, err := os.Open(image)
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := stickmaker.Open(d)
	if err != nil {
		return err
	}
	err = write(r, d, f, s)
	if e := r.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	stickmaker.Done(d)
	fmt.Print(`
The stick is ready, and everything on it was read again and is right.

Next:
  1. If you have a backup of the settings of a server, or want to use SSH, the stick now
     shows up as ARKNAS. The folder "setup" on it takes both.
  2. Take the stick out with your computer's "eject", and plug it into the server.
  3. Switch the server on. If it starts something else, choose the stick in its boot menu.
  4. Its screen shows an address and a code. Open the address in a browser.

A stick from Unraid isn't touched by this. To go back, plug that one in again.
`)
	return nil
}

func write(r stickmaker.Raw, d stickmaker.Disk, f io.ReaderAt, s bundle.Stick) error {
	return stickmaker.Write(r, d.Bytes, f, s, progress("Writing"), progress("Reading it again"))
}
