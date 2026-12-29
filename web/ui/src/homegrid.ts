// Where the boxes of the home page are. The page has 12 columns and rows of 20 pixels. What is
// kept is where somebody put a box; how high it is follows from what is in it, so a box that
// grows moves down what is below it, and never lies over it.
export interface Spot { x: number; y: number; w: number; h: number; fixed?: boolean; /** the fixed height, where h only counts rows of boxes */ high?: number }
export interface Box { id: string; at?: Spot; wide?: boolean; apps?: boolean }
export type Spots = Record<string, Spot>;
export const columns = 12, row = 20, gap = 14;

const beside = (a: Spot, b: Spot) => a.x + a.w <= b.x || b.x + b.w <= a.x;
export const hit = (a: Spot, b: Spot) => !beside(a, b) && a.y < b.y + b.h && b.y < a.y + a.h;
const order = (s: Spots) => Object.keys(s).sort((a, b) => s[a]!.y - s[b]!.y || s[a]!.x - s[b]!.x);
/** The boxes from the top left to the bottom right, as they're read and as a phone shows them. */
export const reading = (s: Spots) => order(s);
const bottom = (l: Spot[]) => l.reduce((n, a) => Math.max(n, a.y + a.h), 0);
const down = (a: Spot, l: Spot[]) => { for (let b; (b = l.find(x => hit(a, x)));) a = { ...a, y: b.y + b.h }; return a; };

/** Boxes in rows, one after the other. Heights don't count yet: each row is 1. */
export function flow(l: Box[], width: (b: Box) => number): Spots {
  const out: Spots = {}; let x = 0, y = 0;
  for (const b of l) { const w = width(b); if (x + w > columns) { x = 0; y++; } out[b.id] = { x, y, w, h: 1, ...(b.at?.fixed ? { high: b.at.h, fixed: true } : {}) }; x += w; }
  return out;
}

/** Where all are: those with a place there, and the others where there is room. */
export function places(l: Box[]): Spots {
  const usual = (b: Box) => b.apps ? columns : b.wide ? 6 : 3, set = l.filter(b => b.at), rest = l.filter(b => !b.at && !b.apps), apps = l.find(b => b.apps && !b.at);
  if (!set.length) return flow([...rest, ...(apps ? [apps] : [])], usual);
  const raw: Spots = Object.fromEntries(set.map(b => [b.id, b.at!])), out: Spots = {};
  for (const id of order(raw)) out[id] = down(raw[id]!, Object.values(out)); // they may overlap if another version made them
  for (const b of rest) {
    const w = usual(b), have = Object.values(out), h = 6;
    out[b.id] = [0, ...have.flatMap(a => [a.y, a.y + a.h])].sort((p, q) => p - q).flatMap(y => Array.from({ length: columns - w + 1 }, (_, x) => ({ x, y, w, h }))).find(a => !have.some(o => hit(a, o))) ?? { x: 0, y: bottom(have), w, h };
  }
  if (apps) out[apps.id] = { x: 0, y: bottom(Object.values(out)), w: columns, h: 1 };
  return out;
}

/** The places with the true heights, in rows. Spaces that somebody left between boxes stay. Boxes side by side that begin and end together are equally high. */
export function spread(s: Spots, need: Record<string, number>, loose: string[] = []): Spots {
  const out: Spots = {}, high = (id: string) => s[id]!.fixed ? s[id]!.high ?? s[id]!.h : Math.max(1, need[id] ?? s[id]!.h), ids = order(s);
  for (const id of ids) {
    const a = s[id]!, over = ids.filter(o => o !== id && !beside(s[o]!, a) && s[o]!.y + s[o]!.h <= a.y), was = bottom(over.map(o => s[o]!)), now = bottom(over.map(o => out[o]!));
    const h = a.fixed || loose.includes(id) ? high(id) : Math.max(...ids.filter(o => s[o]!.y === a.y && s[o]!.h === a.h && !s[o]!.fixed && !loose.includes(o)).map(high));
    const { high: _, ...rest } = a;
    out[id] = { ...rest, y: now + a.y - was, h };
  }
  return out;
}

/** Puts one box somewhere, and moves others out of its way: into the place that it left, above it, or down. */
export function put(s: Spots, id: string, to: Spot, onlyDown = false): Spots {
  const w = Math.min(columns, Math.max(1, to.w)), at: Spot = { ...to, w, x: Math.min(columns - w, Math.max(0, to.x)), y: Math.max(0, to.y), h: Math.max(1, to.h) }, old = s[id], out: Spots = { [id]: at };
  const others = order(s).filter(o => o !== id), free = (a: Spot, me: string) => a.y >= 0 && a.x + a.w <= columns && !hit(a, at) && others.every(o => o === me || !hit(a, out[o] ?? s[o]!));
  for (const o of others) {
    const a = s[o]!;
    if (!hit(a, at)) { out[o] = down(a, Object.values(out)); continue; }
    const tries = old && !onlyDown ? [{ ...a, x: old.x, y: old.y }, { ...a, y: at.y - a.h }] : [];
    out[o] = tries.find(t => free(t, o)) ?? down(a, Object.values(out));
  }
  return out;
}

/** The same without empty rows at the top. */
export function trim(s: Spots): Spots { const least = Math.min(...Object.values(s).map(a => a.y)); return least > 0 ? Object.fromEntries(Object.entries(s).map(([k, a]) => [k, { ...a, y: a.y - least }])) : s; }

/** One box takes the place of the one before it (or after it) in the order of reading. For phones, where there is one column. */
export function step(s: Spots, id: string, by: -1 | 1): Spots {
  const l = order(s), i = l.indexOf(id), first = by < 0 ? l[i - 1] : id, second = by < 0 ? id : l[i + 1];
  if (i < 0 || !first || !second) return s;
  const a = s[first]!, b = s[second]!;
  if (a.y === b.y && a.x < b.x) { // side by side, they change places
    const t: Spots = { ...s, [second]: { ...b, x: a.x }, [first]: { ...a, x: b.x + b.w - a.w } };
    if (!hit(t[first]!, t[second]!) && l.every(o => o === first || o === second || !hit(s[o]!, t[first]!) && !hit(s[o]!, t[second]!))) return t;
  }
  return trim(put(s, second, { ...b, x: Math.min(a.x, columns - b.w), y: a.y }, true));
}

/** For a page of this many pixels: all in one column, in two halves, or as they were put. */
export function shape(s: Spots, width: number, apps: string): Spots {
  if (width >= 900) return s;
  const l = order(s).map((id): Box => ({ id, at: s[id] }));
  return flow(l, b => width < 640 || b.id === apps || s[b.id]!.w > 6 ? columns : 6);
}
