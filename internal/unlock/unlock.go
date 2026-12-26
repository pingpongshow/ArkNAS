package unlock

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"arrayinspect/internal/health"
	"arrayinspect/internal/luks"
)

// Way is how storage can be unlocked without its passphrase. If it has several parts,
// all of them are needed. Of several ways, any one is enough.
type Way struct {
	Name   string    `toml:"name"`
	Made   time.Time `toml:"made"`
	USB    *USB      `toml:"usb,omitempty"`
	Helper *Helper   `toml:"helper,omitempty"`
	Salt   []byte    `toml:"pin_salt,omitempty"` // there is a PIN if this isn't empty
	Public []byte    `toml:"public"`
	// Private is the other half, locked with the secrets of all parts.
	Private Box   `toml:"private"`
	Keys    []Box `toml:"keys"` // of the storage, the newest first
}

// USB is a stick with a file. The file's contents are the secret.
type USB struct {
	Volume string `toml:"volume" json:"volume"` // the number of its filesystem, such as "1A2B-3C4D"
	File   string `toml:"file" json:"-"`
	Stick  string `toml:"stick" json:"stick"` // its model and serial number, for people
}

// Helper is another device that runs Tang.
type Helper struct {
	URL   string `toml:"url" json:"url"`
	Print string `toml:"fingerprint" json:"fingerprint"` // of the key that signs its answers
	Token string `toml:"token" json:"-"`                 // a secret that can be read only with its help
	// Secret is for the check-ins, if it wants any. Only this way opens the box.
	Secret Box  `toml:"check_in,omitempty" json:"-"`
	Lock   int  `toml:"lock_after,omitempty" json:"-"`  // minutes without an answer until the storage is locked. 0 is never
	Anyway bool `toml:"lock_anyway,omitempty" json:"-"` // also during a parity check or rebuild
}

// File is what is kept on the boot stick.
type File struct {
	Schema int   `toml:"schema"`
	Ways   []Way `toml:"way,omitempty"`
	// Locked is when the server restarted by itself because a helper was silent. It's told
	// until the storage is open again.
	Locked time.Time `toml:"locked,omitempty"`
}

// Stick is a USB stick that could hold a key.
type Stick struct {
	Serial string `json:"serial"`
	Model  string `json:"model"`
	Volume string `json:"volume"`
	Label  string `json:"label,omitempty"`
	Refuse string `json:"refuse,omitempty"` // why it can't be used
	Node   string `json:"-"`
}

// ErrAway means that the stick isn't plugged in, or that the helper doesn't answer.
var ErrAway = errors.New("it isn't there")

// Host is the rest of the computer.
type Host interface {
	Load() (File, error)
	Store(File) error
	Sticks() ([]Stick, error)
	// Present reports whether a stick is plugged in, by its volume. It has to be quick.
	Present(volume string) bool
	Read(u USB) ([]byte, error)
	Write(volume, file string, secret []byte) error
	Erase(u USB) error
	// Print asks a helper for its fingerprint.
	Print(url string) (string, error)
	Wrap(url, print string, secret []byte) (token string, err error)
	Unwrap(token string) ([]byte, error)
}

// Storage is what is unlocked: the array's disks and the pools.
type Storage interface {
	// Waiting lists what is locked although it should be in use. It reads no drive.
	Waiting() []string
	// Try says which encrypted storage a key opens, and which it doesn't.
	Try(luks.Secret) (opens, other []string, err error)
	// Opened lists the encrypted storage that is open now. It reads no drive.
	Opened() []string
	// Unlock opens what is waiting, as far as the key fits.
	Unlock(luks.Secret) error
}

// Refused says why something isn't done.
type Refused struct{ Why string }

func (r *Refused) Error() string { return r.Why }

func no(f string, a ...any) error { return &Refused{fmt.Sprintf(f, a...)} }

// Keeper knows the ways.
type Keeper struct {
	h    Host
	s    Storage
	Now  func() time.Time
	Log  func(string)
	Send Wire
	// Lock makes the storage unreadable until it's unlocked again. It first calls note. holds
	// says what it has to wait for, and then it did nothing.
	Lock func(anyway bool, note func()) (holds string, err error)

	mu    sync.Mutex // for the fields below
	file  File
	fault error // the file can't be used
	busy  bool  // a try is running
	next  time.Time
	why   map[string]string    // what went wrong with each way
	seen  map[string]time.Time // since when a stick has been plugged in with nothing to unlock
	was   map[string]bool      // whether a stick was there the last time
	wg    sync.WaitGroup

	gone    bool                // the storage is being locked already
	pause   time.Time           // no try to lock it before this
	checks  map[string]*CheckIn // by the name of the way
	secrets map[string][]byte   // for the check-ins, once the way was opened
}

const (
	again = 30 * time.Second // between two tries
	leave = 10 * time.Minute // that long a stick may stay without an alert
	most  = 16               // keys of the storage that a way remembers
)

func New(h Host, s Storage) *Keeper {
	k := &Keeper{h: h, s: s, Now: time.Now, Log: func(string) {}, Send: overNetwork, checks: map[string]*CheckIn{}, secrets: map[string][]byte{}, why: map[string]string{}, seen: map[string]time.Time{}, was: map[string]bool{}}
	if k.file, k.fault = h.Load(); k.fault == nil && k.file.Schema > 1 {
		k.fault = errors.New("the ways to unlock were saved by a newer version")
	}
	return k
}

// Ways lists them, with what is wrong with each.
func (k *Keeper) Ways() (ws []Way, why map[string]string, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	why = map[string]string{}
	for n, w := range k.why {
		why[n] = w
	}
	return slices.Clone(k.file.Ways), why, k.fault
}

// Want is a new way.
type Want struct {
	Name   string
	Stick  string // serial number or volume of a stick
	URL    string // of a helper
	Print  string
	PIN    string
	Secret string      // for check-ins with the helper
	Key    luks.Secret // the storage's passphrase
	Again  luks.Secret // the same, typed once more
}

var names = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// typeable reports whether people can type a key. What opens everything in an emergency
// must not depend on a file.
func typeable(k []byte) bool {
	return len(k) >= 8 && len(k) <= 512 && utf8.Valid(k) && !bytes.ContainsFunc(k, func(r rune) bool { return !unicode.IsPrint(r) })
}

// Helper asks a helper for its fingerprint, which people have to confirm. at is its address
// as it's used from then on.
func (k *Keeper) Helper(address string) (at, print string, err error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", no("the helper's address looks like http://HOST or http://HOST:PORT")
	}
	at = strings.TrimSuffix(u.String(), "/")
	if print, err = k.h.Print(at); err != nil {
		return "", "", no("the helper at %s can't be used: %v", at, err)
	}
	return at, print, nil
}

// Add makes a new way. notes are for the person who asked.
func (k *Keeper) Add(w Want) (notes []string, err error) {
	ws, _, err := k.Ways()
	switch {
	case err != nil:
		return nil, err
	case !names.MatchString(w.Name):
		return nil, no("a name has up to 32 small letters, digits and hyphens")
	case slices.ContainsFunc(ws, func(x Way) bool { return x.Name == w.Name }):
		return nil, no("there is a way named %s already", w.Name)
	case w.Stick == "" && w.URL == "":
		return nil, no("choose a USB stick, a helper, or both. A PIN alone could be guessed")
	case len(w.Key) == 0:
		return nil, no("the passphrase of the storage is needed")
	case !typeable(w.Key):
		return nil, no("the storage has a key that can't be typed. Change it to a passphrase of at least 8 characters first. If the stick or the helper is lost, only that opens the storage")
	case !bytes.Equal(w.Key, w.Again):
		return nil, no("type the passphrase once more, to be sure that you know it. If the stick or the helper is lost, only that opens the storage")
	case w.PIN != "" && len(w.PIN) < 4:
		return nil, no("the PIN is too short. Use at least 4 characters")
	}
	var beat []byte
	if w.Secret != "" && !Paired(w.URL) {
		return nil, no("a heartbeat secret belongs to an address such as http://192.168.1.20/s/abcd2345. Copy both from TangE's page")
	}
	if Paired(w.URL) {
		if w.Secret == "" {
			return nil, no("an address with /s/ needs the heartbeat secret from TangE's page as well. Without check-ins TangE would soon refuse this server")
		}
		if beat, err = secretOf(w.Secret); err != nil {
			return nil, err
		}
	}
	opens, other, err := k.s.Try(w.Key)
	if err != nil {
		return nil, err
	}
	if len(opens) == 0 && len(other) == 0 {
		return nil, no("nothing here is encrypted")
	}
	if len(opens) == 0 {
		return nil, no("that passphrase doesn't open anything")
	}
	if len(other) > 0 {
		notes = append(notes, "That passphrase doesn't open "+strings.Join(other, ", ")+". This way won't either")
	}
	x := Way{Name: w.Name, Made: k.Now().UTC().Truncate(time.Second)}
	var parts [][]byte
	if w.URL != "" {
		at, got, err := k.Helper(w.URL)
		if err != nil {
			return nil, err
		}
		if w.Print != got {
			return nil, no("the helper at %s says that its fingerprint is %s. Compare that with what the helper itself shows, and then give it here", at, got)
		}
		secret := random(32)
		token, err := k.h.Wrap(at, got, secret)
		if err != nil {
			return nil, no("the helper at %s can't be used: %v", at, err)
		}
		if back, err := k.h.Unwrap(token); err != nil || !bytes.Equal(back, secret) {
			return nil, no("the helper at %s doesn't give back what it was asked to keep (%v)", at, err)
		}
		if beat != nil {
			if _, err := checkIn(context.Background(), k.Send, at, beat); err != nil {
				return nil, no("the check-in with %s failed: %v", at, err)
			}
		}
		x.Helper = &Helper{URL: at, Print: got, Token: token}
		parts = append(parts, []byte("helper"), secret)
		if strings.HasPrefix(at, "http://") && w.Stick == "" && w.PIN == "" && beat == nil {
			notes = append(notes, "Nobody who listens on the network learns the key. But whoever takes the server away and can still reach the helper can open the storage, so switch the helper off after a theft")
		}
	}
	if w.Stick != "" {
		var ss []Stick
		if ss, err = k.h.Sticks(); err != nil {
			return nil, err
		}
		var found []Stick
		for _, s := range ss {
			if strings.EqualFold(s.Serial, w.Stick) || strings.EqualFold(s.Volume, w.Stick) {
				found = append(found, s)
			}
		}
		if len(found) == 0 {
			return nil, no("no USB stick with the number %s is plugged in", w.Stick)
		}
		if len(found) > 1 {
			return nil, no("that fits to %d filesystems. Give the volume number instead", len(found))
		}
		s := found[0]
		if s.Refuse != "" {
			return nil, no("%s %s: %s", s.Model, s.Serial, s.Refuse)
		}
		secret := random(32)
		u := USB{Volume: s.Volume, File: fmt.Sprintf("%x", random(8)), Stick: strings.TrimSpace(s.Model + " " + s.Serial)}
		if err := k.h.Write(u.Volume, u.File, secret); err != nil {
			return nil, fmt.Errorf("the key can't be written to the stick: %w", err)
		}
		defer func() {
			if err != nil {
				k.h.Erase(u)
			}
		}()
		if back, err := k.h.Read(u); err != nil || !bytes.Equal(back, secret) {
			return nil, fmt.Errorf("the stick didn't keep the key (%v)", err)
		}
		x.USB = &u
		parts = append(parts, []byte("usb"), secret)
		notes = append(notes, "Take the stick out once the storage is open, and keep it away from the server")
	}
	if w.PIN != "" {
		x.Salt = random(16)
		parts = append(parts, []byte("pin"), stretch(w.PIN, x.Salt))
		notes = append(notes, "Someone has to enter the PIN after every start")
	}
	mine, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	x.Public = mine.PublicKey().Bytes()
	if x.Private, err = lock(join(parts...), mine.Bytes(), "way "+x.Name); err != nil {
		return nil, err
	}
	b, err := put(x.Public, w.Key, x.Name)
	if err != nil {
		return nil, err
	}
	x.Keys = []Box{b}
	if beat != nil {
		if x.Helper.Secret, err = put(x.Public, beat, boxName(x.Name)); err != nil {
			return nil, err
		}
	}
	if err = k.store(func(f *File) { f.Ways = append(f.Ways, x) }); err != nil {
		return nil, err
	}
	if beat != nil {
		k.mu.Lock()
		k.secrets[x.Name] = beat
		k.mu.Unlock()
	}
	return notes, nil
}

// store changes the file. What is in memory stays the same if that fails.
func (k *Keeper) store(change func(*File)) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fault != nil {
		return k.fault
	}
	f := File{Schema: 1, Ways: slices.Clone(k.file.Ways), Locked: k.file.Locked}
	change(&f)
	if err := k.h.Store(f); err != nil {
		return err
	}
	k.file = f
	return nil
}

// Remove ends a way. It tells what people should do as well.
func (k *Keeper) Remove(name string) (notes []string, err error) {
	ws, _, err := k.Ways()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(ws, func(w Way) bool { return w.Name == name })
	if i < 0 {
		return nil, no("there is no way named %s", name)
	}
	if err := k.store(func(f *File) { f.Ways = slices.DeleteFunc(f.Ways, func(w Way) bool { return w.Name == name }) }); err != nil {
		return nil, err
	}
	k.mu.Lock()
	delete(k.why, name)
	delete(k.checks, name)
	delete(k.secrets, name)
	k.mu.Unlock()
	if u := ws[i].USB; u != nil {
		if err := k.h.Erase(*u); err != nil {
			notes = append(notes, "The stick ("+u.Stick+") still holds its file. It's useless with this boot stick now")
		}
	}
	return append(notes, "If someone may have a copy of the boot stick together with the key or access to the helper, change the passphrase of the storage too"), nil
}

// Learn gives every way another key of the storage. It's called before a drive gets that
// key, so no way is ever without one that fits.
func (k *Keeper) Learn(key luks.Secret) error {
	ws, _, err := k.Ways()
	if err != nil || len(ws) == 0 {
		return err
	}
	bs := map[string]Box{}
	for _, w := range ws {
		b, err := put(w.Public, key, w.Name)
		if err != nil {
			return fmt.Errorf("%s: %w", w.Name, err)
		}
		bs[w.Name] = b
	}
	return k.store(func(f *File) {
		for i, w := range f.Ways {
			if b := bs[w.Name]; b != nil {
				f.Ways[i].Keys = append([]Box{b}, w.Keys[:min(len(w.Keys), most-1)]...)
			}
		}
	})
}

// keys opens a way's box.
func (k *Keeper) keys(w Way, pin string) (out []luks.Secret, err error) {
	if len(w.Salt) > 0 && pin == "" {
		return nil, no("its PIN is needed")
	}
	var parts [][]byte
	// The stick first: without it there is no need to ask the helper.
	var usb, helper []byte
	if w.USB != nil {
		if usb, err = k.h.Read(*w.USB); errors.Is(err, ErrAway) {
			return nil, fmt.Errorf("the stick (%s) isn't plugged in: %w", w.USB.Stick, ErrAway)
		} else if err != nil {
			return nil, fmt.Errorf("the stick (%s) can't be read: %w", w.USB.Stick, err)
		}
	}
	if w.Helper != nil {
		if helper, err = k.h.Unwrap(w.Helper.Token); err != nil {
			return nil, fmt.Errorf("the helper at %s didn't help: %w", w.Helper.URL, err)
		}
		parts = append(parts, []byte("helper"), helper)
	}
	if w.USB != nil {
		parts = append(parts, []byte("usb"), usb)
	}
	if len(w.Salt) > 0 {
		parts = append(parts, []byte("pin"), stretch(pin, w.Salt))
	}
	mine, err := open(join(parts...), w.Private, "way "+w.Name)
	if err != nil {
		if len(w.Salt) > 0 {
			return nil, no("that PIN is wrong")
		}
		return nil, errors.New("the key on the stick or from the helper isn't the right one")
	}
	defer clear(mine)
	if w.Helper != nil && len(w.Helper.Secret) > 0 {
		if s, err := take(mine, w.Helper.Secret, boxName(w.Name)); err == nil {
			k.mu.Lock()
			k.secrets[w.Name] = s
			k.mu.Unlock()
		}
	}
	for _, b := range w.Keys {
		s, err := take(mine, b, w.Name)
		if err != nil {
			return nil, errors.New("the saved key is damaged. Remove this way, and set it up again")
		}
		out = append(out, s)
	}
	return out, nil
}

// use unlocks with one way.
func (k *Keeper) use(w Way, pin string) error {
	ks, err := k.keys(w, pin)
	if err != nil {
		return err
	}
	var bad []error
	for _, s := range ks {
		if len(k.s.Waiting()) == 0 {
			break
		}
		if err := k.s.Unlock(s); err != nil {
			bad = append(bad, err)
		}
		s.Wipe()
	}
	if left := k.s.Waiting(); len(left) > 0 {
		return errors.Join(append([]error{fmt.Errorf("%s stayed locked", strings.Join(left, ", "))}, bad...)...)
	}
	return nil
}

// Open unlocks now, with a passphrase, or with the ways that need this PIN or none.
func (k *Keeper) Open(key luks.Secret, pin string) error {
	if len(k.s.Waiting()) == 0 {
		return no("nothing is waiting for a key")
	}
	if len(key) > 0 {
		opens, _, err := k.s.Try(key)
		if err != nil {
			return err
		}
		if len(opens) == 0 {
			return no("that passphrase doesn't open anything")
		}
		return k.s.Unlock(key)
	}
	ws, _, err := k.Ways()
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		return no("give the passphrase. No other way has been set up")
	}
	var bad []string
	for _, w := range ws {
		if pin == "" && len(w.Salt) > 0 {
			bad = append(bad, w.Name+": its PIN is needed")
			continue
		}
		if err := k.use(w, pin); err != nil {
			bad = append(bad, w.Name+": "+err.Error())
		} else if len(k.s.Waiting()) == 0 {
			return nil
		}
	}
	return no("%s", strings.Join(bad, "; "))
}

// Tick tries the ways that need nobody. It returns at once; a try goes on by itself.
func (k *Keeper) Tick() {
	waiting := k.s.Waiting()
	k.mu.Lock()
	told := !k.file.Locked.IsZero() && !k.gone && k.fault == nil
	k.mu.Unlock()
	told = told && len(waiting) == 0 && len(k.s.Opened()) > 0
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.Now()
	var can []Way
	for _, w := range k.file.Ways {
		there := w.USB != nil && k.h.Present(w.USB.Volume)
		if w.USB != nil {
			if there && !k.was[w.Name] { // just plugged in
				k.next = time.Time{}
			}
			k.was[w.Name] = there
			if !there || len(waiting) > 0 {
				delete(k.seen, w.Name)
			} else if k.seen[w.Name].IsZero() {
				k.seen[w.Name] = now
			}
		}
		if len(w.Salt) == 0 && (w.USB == nil || there) {
			can = append(can, w)
		}
	}
	if len(waiting) == 0 {
		clear(k.why)
		k.next = time.Time{}
		if told && !k.gone { // it's open again
			k.file.Locked = time.Time{}
			if err := k.h.Store(k.file); err != nil {
				k.Log("that the storage is open again can't be noted: " + err.Error())
			}
		}
		return
	}
	if k.busy || len(can) == 0 || now.Before(k.next) {
		return
	}
	k.busy = true
	k.wg.Add(1)
	go func() {
		defer k.wg.Done()
		why, done := map[string]string{}, ""
		for _, w := range can {
			if err := k.use(w, ""); err != nil {
				why[w.Name] = err.Error()
				if len(k.s.Waiting()) > 0 {
					continue
				}
			}
			done = w.Name
			break
		}
		if done != "" {
			k.Log("unlocked with " + done + ": " + strings.Join(waiting, ", "))
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		k.busy, k.why, k.next = false, why, k.Now().Add(again)
	}()
}

// Wait returns when no try is running.
func (k *Keeper) Wait() { k.wg.Wait() }

// Alerts lists what people should know.
func (k *Keeper) Alerts() (out []health.Alert) {
	waiting := k.s.Waiting()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fault != nil {
		out = append(out, health.Alert{What: "ways to unlock", Level: health.Warning, Text: "The ways to unlock storage can't be used: " + k.fault.Error(), Do: "Unlock it with its passphrase"})
	}
	if len(waiting) > 0 {
		text := "Encrypted storage is waiting for its key: " + strings.Join(waiting, ", ")
		if at := k.file.Locked; !at.IsZero() {
			text += ". It was locked at " + at.Local().Format("2006-01-02 15:04") + ", because nothing was heard from TangE"
		}
		for _, w := range k.file.Ways {
			if k.why[w.Name] != "" {
				text += ". " + w.Name + ": " + k.why[w.Name]
			}
		}
		out = append(out, health.Alert{What: "locked storage", Level: health.Warning, Text: text, Do: "Give the passphrase, or plug in the stick with the key"})
	}
	for _, w := range k.file.Ways {
		if at := k.seen[w.Name]; !at.IsZero() && k.Now().Sub(at) >= leave {
			out = append(out, health.Alert{What: "stick " + w.Name, Level: health.Warning, Text: "The stick that unlocks the storage (" + w.USB.Stick + ") is still plugged in. Whoever takes the server away can read everything", Do: "Take it out, and keep it somewhere else"})
		}
	}
	return append(out, k.checkAlerts()...)
}

// Waiting lists locked storage, and Sticks what is plugged in.
// Proves says which encrypted storage a key opens, and which it doesn't. Nothing is opened.
func (k *Keeper) Proves(key luks.Secret) (opens, other []string, err error) { return k.s.Try(key) }

func (k *Keeper) Waiting() []string        { return k.s.Waiting() }
func (k *Keeper) Sticks() ([]Stick, error) { return k.h.Sticks() }
