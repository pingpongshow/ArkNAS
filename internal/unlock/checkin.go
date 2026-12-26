package unlock

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/health"
)

// A helper of the kind TangE wants to hear from the server regularly, so that it notices
// when somebody took the server away. This is the server's side of it: version 1 of what
// docs/heartbeat.md in TangE's repository describes. The secret for it is kept in a box that
// only this way opens, as the storage's key is. So whoever has the boot stick can't check in.

// States of the check-ins.
const (
	Starting = "starting" // nothing was sent yet
	Sealed   = "sealed"   // the secret can't be read until the helper helps once
	Open     = "open"     // the helper answered
	Closed   = "closed"   // it answered, but waits for its owner's approval
	Silent   = "silent"   // it didn't answer the last time
	Resting  = "resting"  // no encrypted storage is open, so there is nothing to tell
)

const (
	pulse = time.Minute     // between two check-ins
	retry = 2 * time.Minute // between two tries to read the secret
	quiet = 5 * time.Minute // without an answer until people are told
	few   = 5               // that many tries in a row must have failed before anything is locked

	// Shortest and Longest is how long the helper may be silent before storage is locked.
	Shortest, Longest = 10, 7 * 24 * 60
)

// CheckIn is what is known about one way's check-ins.
type CheckIn struct {
	State  string
	Heard  time.Time // the last answer that was proved to be the helper's
	Why    string    // what went wrong the last time
	LockAt time.Time // when the storage is locked if nothing is heard until then
	Holds  string    // what it waits for with that

	since time.Time // when the present silence began, or the storage was opened
	inUse bool      // encrypted storage was open the last time
	next  time.Time
	fails int
}

// Wire sends a request to a helper. body is nil for one that only reads.
type Wire func(ctx context.Context, url string, body []byte) (status int, answer []byte, err error)

var paired = regexp.MustCompile(`/s/([a-z2-9]{8})$`)

// Paired reports whether an address is one that a helper gave to this server alone. It
// expects check-ins then.
func Paired(at string) bool {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(at), "/"))
	return err == nil && paired.MatchString(u.Path)
}

func mac(secret []byte, lines ...string) string {
	h := hmac.New(sha256.New, secret)
	io.WriteString(h, strings.Join(lines, "\n"))
	return hex.EncodeToString(h.Sum(nil))
}

var (
	challenge = regexp.MustCompile(`^[0-9a-f]{48}$`)
	errStale  = errors.New("it refuses the check-in. Its secret may have been changed there")
	errOther  = errors.New("something answers there that isn't the helper that was set up")
)

// checkIn tells the helper once that this server is here.
func checkIn(ctx context.Context, send Wire, at string, secret []byte) (state string, err error) {
	for range 2 { // a challenge from before the helper's restart is refused, once
		if state, err = once(ctx, send, at, secret); !errors.Is(err, errStale) {
			break
		}
	}
	return state, err
}

func once(ctx context.Context, send Wire, at string, secret []byte) (string, error) {
	m := paired.FindStringSubmatch(at)
	if m == nil {
		return "", errors.New("its address isn't one for check-ins")
	}
	id := m[1]
	ask := func(path string, body []byte, to any) error {
		n, b, err := send(ctx, at+path, body)
		switch {
		case err != nil:
			return err
		case n == http.StatusForbidden && body != nil:
			return errStale
		case n == http.StatusNotFound:
			return errors.New("it doesn't know this server any more")
		case n != http.StatusOK:
			return fmt.Errorf("it answered with the error %d", n)
		case json.Unmarshal(b, to) != nil:
			return errOther
		}
		return nil
	}
	var a struct{ Nonce, State, Mac string }
	if err := ask("/hello", nil, &a); err != nil {
		return "", err
	}
	if !challenge.MatchString(a.Nonce) {
		return "", errOther
	}
	nonce, mine := a.Nonce, hex.EncodeToString(random(16))
	body, err := json.Marshal(map[string]string{"nonce": nonce, "mine": mine, "mac": mac(secret, "tange-here-1", id, nonce, mine)})
	if err != nil {
		return "", err
	}
	if err := ask("/beat", body, &a); err != nil {
		return "", err
	}
	// Without this proof anybody on the network could pretend to be the helper.
	if a.State != Open && a.State != Closed || !hmac.Equal([]byte(a.Mac), []byte(mac(secret, "tange-ok-1", id, nonce, mine, a.State))) {
		return "", errOther
	}
	return a.State, nil
}

var web = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true}, // no proxy: the helper is on this network
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func overNetwork(ctx context.Context, at string, body []byte) (int, []byte, error) {
	how, data := http.MethodGet, io.Reader(nil)
	if body != nil {
		how, data = http.MethodPost, bytes.NewReader(body)
	}
	q, err := http.NewRequestWithContext(ctx, how, at, data)
	if err != nil {
		return 0, nil, err
	}
	q.Header.Set("Content-Type", "application/json")
	r, err := web.Do(q)
	if err != nil {
		return 0, nil, errors.New("it doesn't answer")
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	return r.StatusCode, b, err
}

// secretOf reads what people copied from the helper's page.
func secretOf(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.Join(strings.Fields(strings.ToLower(s)), ""))
	if err != nil || len(b) != 32 {
		return nil, no("the heartbeat secret has 64 digits and letters from a to f. TangE shows it once, when a server is added there")
	}
	return b, nil
}

func boxName(way string) string { return "check-in " + way }

// CheckIns lists what is known about the ways with check-ins, by name.
func (k *Keeper) CheckIns() map[string]CheckIn {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]CheckIn{}
	for _, w := range k.file.Ways {
		if w.Helper != nil && len(w.Helper.Secret) > 0 {
			c := CheckIn{State: Starting}
			if x := k.checks[w.Name]; x != nil {
				c = *x
			}
			c.LockAt = lockAt(w, c)
			out[w.Name] = c
		}
	}
	return out
}

// lockAt is when storage will be locked, or zero. That never happens before the helper was
// heard at least once since the storage was opened. Else a broken helper would lock storage
// again and again after somebody opened it with the passphrase.
func lockAt(w Way, c CheckIn) time.Time {
	if w.Helper.Lock == 0 || c.State != Silent || c.Heard.IsZero() {
		return time.Time{}
	}
	return c.Heard.Add(time.Duration(w.Helper.Lock) * time.Minute)
}

// SetLock says after how many minutes without an answer the storage is locked. 0 is never.
// anyway means that it doesn't wait for a parity check or rebuild.
func (k *Keeper) SetLock(name string, minutes int, anyway bool) error {
	if minutes != 0 && (minutes < Shortest || minutes > Longest) {
		return no("choose %d minutes to 7 days, or 0 for never", Shortest)
	}
	ws, _, err := k.Ways()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ws, func(w Way) bool { return w.Name == name })
	switch {
	case i < 0:
		return no("there is no way named %s", name)
	case ws[i].Helper == nil || len(ws[i].Helper.Secret) == 0:
		return no("%s has no check-ins. They need the address and the heartbeat secret that TangE shows when a server is added there", name)
	case minutes > 0 && (ws[i].Helper.Lock == 0 || minutes < ws[i].Helper.Lock) && !slices.Contains([]string{Open, Closed}, k.CheckIns()[name].State):
		return no("the helper doesn't answer now. Storage can be locked for that only once its check-ins work")
	}
	return k.store(func(f *File) {
		for i, w := range f.Ways {
			if w.Name == name {
				h := *w.Helper // what is in memory stays as it is if this fails
				h.Lock, h.Anyway = minutes, anyway && minutes > 0
				f.Ways[i].Helper = &h
			}
		}
	})
}

// CheckInAll runs until ctx ends. It has a loop of its own, because a change of the storage
// can hold up everything else for longer than a helper waits.
func (k *Keeper) CheckInAll(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for ctx.Err() == nil {
		k.round(ctx)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// round does what is due now.
func (k *Keeper) round(ctx context.Context) {
	ws, _, err := k.Ways()
	if err != nil {
		return
	}
	some := slices.ContainsFunc(ws, func(w Way) bool { return w.Helper != nil && len(w.Helper.Secret) > 0 })
	if !some {
		return
	}
	inUse := len(k.s.Opened()) > 0
	done := make(chan struct{})
	n := 0
	for _, w := range ws {
		if w.Helper == nil || len(w.Helper.Secret) == 0 {
			continue
		}
		n++
		go func() { defer func() { done <- struct{}{} }(); k.one(ctx, w, inUse) }()
	}
	for range n {
		<-done
	}
	if inUse && ctx.Err() == nil {
		k.perhapsLock(ws)
	}
}

func (k *Keeper) one(ctx context.Context, w Way, inUse bool) {
	now := k.Now()
	k.mu.Lock()
	c := k.checks[w.Name]
	secret := k.secrets[w.Name]
	if c == nil || c.State == Resting && (inUse || secret != nil) {
		c = &CheckIn{State: Starting, since: now}
		k.checks[w.Name] = c
	}
	// A stopped array doesn't end the check-ins. Else the helper would refuse to unlock it later.
	if !inUse && secret == nil {
		*c = CheckIn{State: Resting}
		k.mu.Unlock()
		return
	}
	if inUse && !c.inUse && c.State == Silent { // opened without the helper's help: that may not lock it again
		c.Heard = time.Time{}
	}
	c.inUse = inUse
	due := !now.Before(c.next)
	k.mu.Unlock()
	if !due {
		return
	}
	if secret == nil {
		k.unseal(w)
		k.mu.Lock()
		secret = k.secrets[w.Name]
		k.mu.Unlock()
	}
	if secret == nil {
		k.mu.Lock()
		c.State, c.next = Sealed, k.Now().Add(retry)
		k.mu.Unlock()
		return
	}
	state, err := checkIn(ctx, k.Send, w.Helper.URL, secret)
	if ctx.Err() != nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	c.next = now.Add(pulse)
	if err != nil {
		if c.fails == 0 {
			k.Log(fmt.Sprintf("%s: no check-in with the helper at %s: %v", w.Name, w.Helper.URL, err))
		}
		c.State, c.Why = Silent, err.Error()
		c.fails++
		return
	}
	if c.State != state {
		k.Log(fmt.Sprintf("%s: the helper at %s answers. It is %s", w.Name, w.Helper.URL, state))
	}
	at := k.Now()
	*c = CheckIn{State: state, Heard: at, since: at, next: c.next, inUse: c.inUse}
}

// unseal reads the secret. It needs the same as unlocking does, so a way with a PIN has to
// wait until somebody enters that.
func (k *Keeper) unseal(w Way) {
	if len(w.Salt) > 0 || w.USB != nil && !k.h.Present(w.USB.Volume) {
		return
	}
	ks, _ := k.keys(w, "")
	for _, s := range ks {
		s.Wipe()
	}
}

// perhapsLock locks the storage if every helper that decides about that was silent for too
// long.
func (k *Keeper) perhapsLock(ws []Way) {
	k.mu.Lock()
	now, late, names := k.Now(), true, []string{}
	anyway := true
	for _, w := range ws {
		// What was changed since the round began counts.
		if i := slices.IndexFunc(k.file.Ways, func(x Way) bool { return x.Name == w.Name }); i < 0 {
			continue
		} else {
			w = k.file.Ways[i]
		}
		if w.Helper == nil || w.Helper.Lock == 0 {
			continue
		}
		c := k.checks[w.Name]
		if c == nil || c.Heard.IsZero() {
			continue
		}
		if at := lockAt(w, *c); at.IsZero() || now.Before(at) || c.fails < few {
			late = false
			continue
		}
		names, anyway = append(names, w.Name), anyway && w.Helper.Anyway
	}
	do, gone := k.Lock, k.gone || now.Before(k.pause)
	k.mu.Unlock()
	if !late || len(names) == 0 || do == nil || gone {
		return
	}
	holds, err := do(anyway, func() {
		k.mu.Lock()
		k.gone = true
		k.mu.Unlock()
		if err := k.store(func(f *File) { f.Locked = now.UTC().Truncate(time.Second) }); err != nil {
			k.Log("why the storage is locked can't be noted: " + err.Error())
		}
		k.Log("the storage is locked, because nothing was heard from the helper of " + strings.Join(names, ", "))
	})
	if err != nil {
		holds = err.Error()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err != nil {
		k.gone, k.pause = false, now.Add(10*time.Minute)
	}
	for _, n := range names {
		if c := k.checks[n]; c != nil {
			if holds != "" && c.Holds != holds {
				k.Log("the storage isn't locked yet: " + holds)
			}
			c.Holds = holds
		}
	}
}

// checkAlerts lists what people should know about check-ins. The caller holds the lock.
func (k *Keeper) checkAlerts() (out []health.Alert) {
	now := k.Now()
	for _, w := range k.file.Ways {
		c := k.checks[w.Name]
		if w.Helper == nil || c == nil {
			continue
		}
		a := health.Alert{What: "check-ins " + w.Name, Level: health.Warning}
		switch {
		case c.State == Closed:
			a.Text = "TangE at " + w.Helper.URL + " was restarted and waits for your approval. Until then it doesn't help to unlock the storage after a restart of this server"
			a.Do = "Open TangE's page and approve"
		case c.State == Sealed && now.Sub(c.since) >= quiet:
			a.Text = "The check-ins with TangE at " + w.Helper.URL + " haven't begun, because TangE hasn't helped since the storage was opened"
			a.Do = "Approve this server on TangE's page"
			if len(w.Salt) > 0 || w.USB != nil {
				a.Do = "Lock the storage and open it with " + w.Name + ", or restart the server"
			}
		case c.State == Silent && now.Sub(c.since) >= quiet:
			a.Text = "Nothing was heard from TangE at " + w.Helper.URL + " since " + c.since.Local().Format("2006-01-02 15:04") + ": " + c.Why
			a.Do = "See whether it has power and Wi-Fi. The storage stays open"
			if at := lockAt(w, *c); !at.IsZero() {
				a.Do = "See whether it has power and Wi-Fi. Without an answer the server restarts at " + at.Local().Format("2006-01-02 15:04") + ", and the storage is locked then"
				if c.Holds != "" {
					a.Do = "See whether it has power and Wi-Fi. The server restarts and locks the storage as soon as this is over: " + c.Holds
				}
			}
		default:
			continue
		}
		out = append(out, a)
	}
	return out
}
