package backup

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Whatever versions go, and in whatever order, a piece goes only if no version that stays has
// it, and then it does go.
func TestUnused(t *testing.T) {
	for turn := range 3000 {
		r := rand.New(rand.NewSource(int64(turn)))
		n, kinds := 2+r.Intn(7), 1+r.Intn(12)
		one := func(i int) sum { return sum{byte(i)} }
		var chain []string
		var has []sums
		stay := map[string]bool{}
		for i := range n {
			chain = append(chain, fmt.Sprint(i))
			x := sums{}
			for k := range kinds {
				if r.Intn(3) > 0 {
					x[one(k)] = struct{}{}
				}
			}
			has = append(has, x)
			stay[chain[i]] = r.Intn(2) == 0
		}
		stay[chain[r.Intn(n)]] = true
		var changes []change
		for i := 1; i < n; i++ {
			c := change{sums{}, sums{}}
			for s := range has[i] {
				if !has2test(has[i-1], s) {
					c.came[s] = struct{}{}
				}
			}
			for s := range has[i-1] {
				if !has2test(has[i], s) {
					c.went[s] = struct{}{}
				}
			}
			changes = append(changes, c)
		}
		// What a run sent isn't part of the version before, so it's never in all of them.
		extra := sums{}
		for k := range kinds + 2 {
			if !has2test(has[0], one(k)) && r.Intn(3) == 0 {
				extra[one(k)] = struct{}{}
			}
		}
		got := unused(chain, changes, stay, extra)
		for k := range kinds + 2 {
			s, kept, gone := one(k), false, has2test(extra, one(k))
			for i := range n {
				if has2test(has[i], s) {
					kept, gone = kept || stay[chain[i]], gone || !stay[chain[i]]
				}
			}
			if want := !kept && gone; want != has2test(got, s) {
				t.Fatalf("turn %d: piece %d: want %v", turn, k, want)
			}
		}
		// Changes that follow each other can be put together.
		sum := change{sums{}, sums{}}
		for _, c := range changes {
			sum.with(c)
		}
		for k := range kinds {
			a, b := has2test(has[0], one(k)), has2test(has[n-1], one(k))
			if has2test(sum.came, one(k)) != (!a && b) || has2test(sum.went, one(k)) != (a && !b) {
				t.Fatalf("turn %d: the sum of the changes is wrong", turn)
			}
		}
		f := filepath.Join(t.TempDir(), "c")
		if turn < 3 {
			works(t, writeChange(f, sum))
			if again, err := readChange(f); err != nil || len(again.came) != len(sum.came) || len(again.went) != len(sum.went) {
				t.Fatal(again, err)
			}
		}
	}
}

func works(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func has2test(s sums, x sum) bool { _, ok := s[x]; return ok }

func TestOrder(t *testing.T) {
	l := []string{"a", "a/b", "a/b/c", "a/b!", "a/é", "a!", "a!/x", "a-b", "ab", "b"}
	for range 50 {
		m := slices.Clone(l)
		rand.Shuffle(len(m), func(i, j int) { m[i], m[j] = m[j], m[i] })
		if slices.SortFunc(m, order); !slices.Equal(m, l) {
			t.Fatal(m)
		}
	}
}

func TestCloudWords(t *testing.T) {
	r := &rclone{hide: []string{"very+secret"}, p: &proxy{word: "PROXYWORD"}, src: &source{word: "SOURCEWORD"}}
	for text, want := range map[string]string{
		"2030/01/01 10:00:00 ERROR : ab: Failed to copy: QuotaExceeded: full": "no room",
		"Failed to copy: 403 storageQuotaExceeded":                            "no room",
		"googleapi: Error 403: User Rate Limit Exceeded":                      "can't be reached",
		"dial tcp 10.0.0.1:443: connect: connection refused":                  "can't be reached",
		"InvalidAccessKeyId: no":                                              "refused",
		"Get \"https://x/y?X-Amz-Signature=very%2Bsecret\": x509: unknown":    "certificate",
		"odd very+secret SOURCEWORD PROXYWORD https://x/y?token=1":            "odd … … … https://x/y",
	} {
		err := r.fault(1, []string{text})
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "ecret") || strings.Contains(err.Error(), "Signature") {
			t.Errorf("%s: %v", text, err)
		}
	}
	if !waits(errCloud{"x"}) || waits(errCloudFull) {
		t.Error("only a cloud that is away is waited for")
	}
}

func TestCloudAccess(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{File: dir + "/b.toml", State: dir + "/h.json", Secrets: dir + "/secrets", Temp: dir + "/temp", Persist: func() error { return nil }}
	works(t, m.Load())
	id, err := m.PutPlace(Place{Name: "Far", Kind: "cloud", Cloud: "s3", Path: "bucket", Encrypt: true})
	works(t, err)
	bad := func(v map[string]string, want string) {
		t.Helper()
		if err := m.PutCloudAccess(id, v); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", v, err)
		}
	}
	v := map[string]string{"provider": "Other", "endpoint": "https://s3.example.com", "access_key_id": "name", "secret_access_key": "hush-hush"}
	bad(map[string]string{"provider": "Other", "access_key_id": "name", "secret_access_key": "x"}, "Address")
	bad(map[string]string{"nonsense": "1"}, "no value")
	bad(map[string]string{"provider": "Nobody", "endpoint": "https://a", "access_key_id": "name", "secret_access_key": "x"}, "choose one")
	works(t, m.PutCloudAccess(id, v))
	a, err := m.CloudAccess(id)
	if err != nil || a.Values["access_key_id"] != "name" || !slices.Equal(a.Has, []string{"secret_access_key"}) || !a.Key || strings.Contains(fmt.Sprint(*a), "hush") {
		t.Fatal(a, err)
	}
	key := m.secret(id, "key")
	if k, err := m.Key(id); err != nil || k["Far"] != key || len(key) != 39 {
		t.Fatal(k, err)
	}
	works(t, m.PutCloudAccess(id, map[string]string{"region": "x"}))
	if m.access(id)["secret_access_key"] != "hush-hush" || m.secret(id, "key") != key {
		t.Error("what isn't given stays")
	}
	// A secret never goes to another address than the one for which it was typed.
	bad(map[string]string{"endpoint": "https://thief.example.com"}, "again")
	if _, err := m.TestCloud(context.Background(), CloudTry{Place: Place{ID: id, Cloud: "s3", Path: "b"}, Values: map[string]string{"endpoint": "https://thief.example.com"}}); err == nil || !strings.Contains(err.Error(), "again") {
		t.Error(err)
	}
	bad(map[string]string{"key": "aaaa-bbbb-cccc-dddd-eeee-ffff-gggg-hhhh"}, "another key")
	if err := m.SignedInCloud(context.Background(), "x", "http://127.0.0.1:53682/?state=a"); err == nil {
		t.Error("there was no sign-in")
	}
}
