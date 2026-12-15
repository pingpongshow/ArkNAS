package docker

import "testing"

func TestTail(t *testing.T) {
	ok := App{Name: "xx", Image: "x", Network: "bridge", Restart: "never", Tail: "photos", TailWeb: 80}
	if err := ok.Valid(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(*App){func(a *App) { a.Tail = "-x" }, func(a *App) { a.Tail = "a b" }, func(a *App) { a.Tail = "" }, func(a *App) { a.Network = "host" }, func(a *App) { a.TailWeb = 70000 }} {
		a := ok
		f(&a)
		if a.Valid() == nil {
			t.Error(a.Tail, a.Network, a.TailWeb)
		}
	}
}
