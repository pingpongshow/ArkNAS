package home

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

// The places on the page are worked out by web/ui/src/homegrid.ts. Whatever somebody does, no box
// lies over another or outside of the page, none is lost, and what grows moves down the others.
func TestGrid(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no Node")
	}
	src, _ := filepath.Abs("../../web/ui/src")
	r := api.Build(api.BuildOptions{Stdin: &api.StdinOptions{ResolveDir: src, Loader: api.LoaderTS, Contents: `
import { columns, hit, places, put, reading, shape, spread, step, trim, type Box, type Spots } from "./homegrid";
let seed = 7; const any = (n: number) => (seed = seed * 48271 % 2147483647) % n;
const fail = (s: string, x?: unknown) => { console.log(s + " " + JSON.stringify(x)); process.exit(); };
const fine = (s: Spots, n: number, what: string) => { const l = Object.entries(s); if (l.length !== n) fail("lost: " + what, s); for (const [i, a] of l) { if (a.x < 0 || a.y < 0 || a.w < 1 || a.h < 1 || a.x + a.w > columns) fail("outside: " + what, s); for (const [j, b] of l) if (i < j && hit(a, b)) fail("over each other: " + what, [i, j, s]); } };
const flat = (x: unknown): string => JSON.stringify(x, (_, v) => v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([p], [q]) => p < q ? -1 : 1)) : v);
const same = (a: unknown, b: unknown, what: string) => { if (flat(a) !== flat(b)) fail(what, [a, b]); };
for (let k = 0; k < 3000; k++) {
  const n = 1 + any(9), l: Box[] = Array.from({ length: n }, (_, i) => { const w = 1 + any(12); return { id: "b" + i, wide: any(2) === 1, apps: i === 0, at: any(3) ? { x: any(13 - w), y: any(20), w, h: 1 + any(8), fixed: any(4) === 0 || undefined } : undefined }; });
  const need = () => Object.fromEntries(l.map(b => [b.id, 1 + any(12)]));
  let s = places(l); fine(s, n, "places"); s = spread(s, need(), ["b0"]); fine(s, n, "spread");
  same(spread(s, Object.fromEntries(Object.entries(s).map(([i, a]) => [i, a.h]))), s, "what is kept as it's seen changes");
  for (let m = 0; m < 4; m++) { const id = "b" + any(n); s = put(s, id, { ...s[id]!, x: any(14) - 1, y: any(30) - 1, w: any(14) }); fine(s, n, "put"); fine(spread(s, need(), ["b0"]), n, "spread after put"); }
  s = trim(s); fine(s, n, "trim"); if (Math.min(...Object.values(s).map(a => a.y))) fail("not at the top", s);
  const o = reading(s), i = any(n), t = step(s, o[i]!, -1); fine(t, n, "step"); if (i && reading(t).indexOf(o[i]!) >= i) fail("it isn't earlier", [o[i], s, t]);
  for (const w of [380, 700, 1200]) { const p = spread(shape(s, w, "b0"), need(), ["b0"]); fine(p, n, "shape " + w); if (w === 380) same(reading(p), o, "another order on a phone"); }
}
// two that are as large as each other change places
const two = { a: { x: 0, y: 0, w: 3, h: 4 }, b: { x: 3, y: 0, w: 3, h: 4 } };
same(put(two, "a", { ...two.a, x: 3 }).b, { x: 0, y: 0, w: 3, h: 4 }, "they don't change places");
// settings from before there were places: widgets in rows, and the programs below them
const old = spread(places([{ id: "a" }, { id: "b", wide: true }, { id: "c" }, { id: "d" }, { id: "apps", apps: true }]), { a: 5, b: 8, c: 2, d: 6, apps: 20 }, ["apps"]);
same([old.a, old.b, old.c, old.d, old.apps], [{ x: 0, y: 0, w: 3, h: 8 }, { x: 3, y: 0, w: 6, h: 8 }, { x: 9, y: 0, w: 3, h: 8 }, { x: 0, y: 8, w: 3, h: 6 }, { x: 0, y: 14, w: 12, h: 20 }], "the usual places");
console.log("fine");`}, Bundle: true, Format: api.FormatIIFE, Platform: api.PlatformNode})
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors[0].Text)
	}
	c := exec.Command(node, "-")
	c.Stdin = strings.NewReader(string(r.OutputFiles[0].Contents))
	if b, err := c.Output(); err != nil || strings.TrimSpace(string(b)) != "fine" {
		t.Fatal(err, string(b))
	}
}
