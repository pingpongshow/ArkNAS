package manage

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A new server offers its pages with http://, unless the stick asks for https://.
func TestPlainFirst(t *testing.T) {
	d := t.TempDir()
	b := &Book{File: filepath.Join(d, "manage.toml"), Secure: filepath.Join(d, "https.txt")}
	if x, err := b.Load(); err != nil || x.Secure || x.HTTP != 80 {
		t.Error("a new server isn't plain", x.Secure, x.HTTP, err)
	}
	os.WriteFile(b.Secure, nil, 0o600)
	if x, _ := b.Load(); !x.Secure || x.HTTPS != 443 {
		t.Error("https.txt on the stick isn't used")
	}
	x := Usual
	x.HTTP = 0
	if x.valid() == nil {
		t.Error("without https:// the pages need a port")
	}
}

// The sign-in's cookie fits the connection: only https:// may have the safe one.
func TestCookieOfTheWay(t *testing.T) {
	for _, c := range []struct {
		safe, name string
		secure     bool
	}{{"1", Cookie, true}, {"0", PlainCookie, false}, {"", Cookie, true}} {
		q := httptest.NewRequest("GET", "/", nil)
		if c.safe != "" {
			q.Header.Set(SafeHeader, c.safe)
		}
		if n, s := cookie(q); n != c.name || s != c.secure {
			t.Error(c.safe, n, s)
		}
	}
}

// Switching https:// on or off has to be confirmed at the new address, as a new port has.
func TestSwitchIsTried(t *testing.T) {
	old := Usual
	x := old
	x.Secure = true
	x.trying(old, time.Now())
	if x.Before == nil || x.Before.Secure || x.Trial == nil {
		t.Error("switching https:// on isn't tried")
	}
	x = old
	x.HTTPS = 8443 // not used without https://
	if x.trying(old, time.Now()); x.Before != nil {
		t.Error("an unused port needs no confirmation")
	}
	x = old
	x.HTTP = 8080
	if x.trying(old, time.Now()); x.Before == nil {
		t.Error("the port in use is tried")
	}
}
