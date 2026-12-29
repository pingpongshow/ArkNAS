// The home page's boxes at their places: the widgets, and the programs as one box. An
// administrator can move and size them, with the mouse, a finger or the keys.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { call } from "./api";
import "./home.css";
import { type Box, columns, gap, places, put, reading, row, shape, type Spot, type Spots, spread, step, trim } from "./homegrid";
import { Body, fresh, kindName, kinds, WidgetEdit } from "./homewidgets";
import { Icon } from "./icons";
import type * as T from "./types";
import { Select } from "./ui";
import { word } from "./words";

export interface Shown extends Box { name: string; body: ComponentChildren; look?: string }
const programs = "apps", least = { w: 2, h: 4 };

/** How many rows each box needs for what is in it. */
function useNeed(board: { current: HTMLDivElement | null }, keys: string) {
  const [need, set] = useState<Record<string, number>>({}), [wide, measure] = useState(0);
  useLayoutEffect(() => {
    const b = board.current; if (!b) return;
    const look = () => {
      measure(b.offsetWidth);
      const now: Record<string, number> = {};
      for (const f of b.querySelectorAll<HTMLElement>(".wfit")) { const p = f.parentElement!, c = getComputedStyle(p); now[f.closest<HTMLElement>("[data-spot]")!.dataset.spot!] = Math.ceil((f.offsetHeight + parseFloat(c.paddingTop) + parseFloat(c.paddingBottom) + parseFloat(c.borderTopWidth) + parseFloat(c.borderBottomWidth) + gap) / row); }
      set(o => Object.keys(now).length === Object.keys(o).length && Object.entries(now).every(([k, n]) => o[k] === n) ? o : now);
    };
    look();
    const r = new ResizeObserver(look); r.observe(b); for (const f of b.querySelectorAll(".wfit")) r.observe(f);
    return () => r.disconnect();
  }, [keys]);
  return { need, wide };
}

/** The boxes. With set they can be moved, and tools are the buttons of each. */
export function Board({ boxes, set, tools, still }: { boxes: Shown[]; set?: (s: Spots) => void; tools?: (id: string) => ComponentChildren; still?: boolean }) {
  const board = useRef<HTMLDivElement>(null), { need, wide } = useNeed(board, boxes.map(b => b.id).join(" ")), [draft, sketch] = useState<Spots>(), [held, hold] = useState<{ id: string; x: number; y: number; size?: boolean }>(), [said, say] = useState("");
  const loose = [programs], full = spread(draft ?? places(boxes), need, loose), free = !wide || wide >= 900, seen = free ? full : spread(shape(full, wide, programs), need, loose);
  const end = Object.values(seen).reduce((n, a) => Math.max(n, a.y + a.h), 0), latest = useRef(full), needs = useRef(need);
  latest.current = full; needs.current = need;
  const name = (id: string) => boxes.find(b => b.id === id)?.name ?? "";
  const keep = (s: Spots, id: string) => { const all = trim(spread(s, needs.current, loose)); set?.(all); const a = all[id]!; say(name(id) + ": " + word(`column ${a.x + 1}, row ${a.y + 1}, ${a.w} columns wide`)); requestAnimationFrame(() => board.current?.querySelector<HTMLElement>(`[data-spot="${CSS.escape(id)}"]`)?.focus({ preventScroll: true })); };
  const drag = (id: string, size: boolean) => (e: PointerEvent) => {
    const on = e.target as Element, b = board.current;
    if (!b || !set || !free || e.button || !size && on.closest("button,input,select,a,.wsize") || e.pointerType === "touch" && !on.closest(".wgrip, .wsize")) return;
    e.preventDefault(); e.stopPropagation();
    const base = latest.current, a = base[id]!, scale = b.getBoundingClientRect().width / b.offsetWidth, cell = (b.offsetWidth + gap) / columns, x0 = e.clientX, y0 = e.clientY, from = scrollY;
    let x = x0, y = y0, next: Spots | undefined;
    const move = () => {
      const dx = (x - x0) / scale, dy = (y - y0 + scrollY - from) / scale;
      if (!next && Math.hypot(dx, dy) < 5) return;
      const tall = size && id !== programs && (a.fixed || Math.abs(dy) >= row);
      const to: Spot = size ? { ...a, w: Math.min(columns - a.x, Math.max(least.w, Math.round(a.w + dx / cell))), ...(tall ? { h: Math.max(least.h, Math.round(a.h + dy / row)), fixed: true } : {}) } : { ...a, x: Math.min(columns - a.w, Math.max(0, Math.round(a.x + dx / cell))), y: Math.max(0, Math.round(a.y + dy / row)) };
      next = put(base, id, to); sketch(next); hold({ id, size, x: size ? 0 : dx - (to.x - a.x) * cell, y: size ? 0 : dy - (to.y - a.y) * row });
    };
    const timer = window.setInterval(() => { const by = y < 70 ? -12 : y > innerHeight - 50 ? 12 : 0; if (next && by) { scrollBy(0, by); move(); } }, 16);
    const go = (m: PointerEvent) => { if (m.pointerId === e.pointerId) { x = m.clientX; y = m.clientY; move(); } };
    const stop = (good: boolean) => { clearInterval(timer); removeEventListener("pointermove", go); removeEventListener("pointerup", up); removeEventListener("pointercancel", no); removeEventListener("keydown", esc, true); hold(undefined); sketch(undefined); if (good && next) keep(next, id); };
    const up = (m: PointerEvent) => m.pointerId === e.pointerId && stop(true), no = (m: PointerEvent) => m.pointerId === e.pointerId && stop(false), esc = (k: KeyboardEvent) => { if (k.key === "Escape") { k.stopPropagation(); stop(false); } };
    addEventListener("pointermove", go); addEventListener("pointerup", up); addEventListener("pointercancel", no); addEventListener("keydown", esc, true);
  };
  const keys = (id: string) => (e: KeyboardEvent) => {
    const by = ({ ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] } as Record<string, [number, number]>)[e.key], a = full[id]!;
    if (!by || !set || e.target !== e.currentTarget) return;
    e.preventDefault();
    if (!free) { if (by[1]) keep(step(full, id, by[1] as 1 | -1), id); return; }
    if (e.shiftKey) { if (by[1] && id === programs) return; keep(put(full, id, { ...a, w: Math.min(columns - a.x, Math.max(least.w, a.w + by[0])), ...(by[1] ? { h: Math.max(least.h, a.h + by[1]), fixed: true } : {}) }), id); return; }
    // A step up or down goes past what is in the way, so that a box doesn't stick to its neighbour.
    if (by[1]) { const l = Object.entries(full).filter(([o, b]) => o !== id && b.x < a.x + a.w && a.x < b.x + b.w), near = by[1] < 0 ? l.filter(([, b]) => b.y + b.h === a.y).sort((p, q) => q[1].y - p[1].y)[0] : l.filter(([, b]) => b.y === a.y + a.h).sort((p, q) => p[1].h - q[1].h)[0];
      if (near) { keep(by[1] < 0 ? put(full, id, { ...a, y: near[1].y }, true) : put(full, near[0], { ...near[1], y: a.y }, true), id); return; } }
    keep(put(full, id, { ...a, x: a.x + by[0], y: a.y + by[1] }), id);
  };
  const pos = (a: Spot) => ({ left: `calc((100% + ${gap}px) * ${a.x / columns})`, width: `calc((100% + ${gap}px) * ${a.w / columns} - ${gap}px)`, top: a.y * row + "px", height: a.h * row - gap + "px" });
  const l = reading(seen);
  return <div ref={board} class={"hboard" + (set ? " hedit" : "") + (held ? " hmoving" : "")} style={{ height: end * row + "px" }}>{set && <div class="unseen" role="status">{said}</div>}
    {held && !held.size && seen[held.id] && <div class="hslot" style={pos(seen[held.id]!)} />}
    {l.map((id, i) => { const b = boxes.find(x => x.id === id), a = seen[id]!; if (!b) return null; const mine = held?.id === id;
      return <div key={id} data-spot={id} class={"hbox" + (b.apps ? " happs" : "") + (mine ? " hheld" : "")} style={{ ...pos(a), ...(mine && !held.size ? { transform: `translate(${held.x}px, ${held.y}px)` } : {}) }} {...(set ? { tabIndex: 0, role: "group", "aria-label": b.name, onPointerDown: b.apps ? undefined : drag(id, false), onKeyDown: keys(id) } : {})}>
        {set && <div class="wtools" onPointerDown={b.apps ? drag(id, false) : undefined}>{free && <span class="wgrip" title={word("Drag to move it")} aria-hidden="true"><Icon name="grip" size={18} /></span>}{b.apps && <strong>{b.name}</strong>}<span class="wgrow" />
          {!free && <><button type="button" class="quiet" disabled={!i} aria-label={word("Up")} title={word("Up")} onClick={() => keep(step(full, id, -1), id)}><Icon name="up" size={18} thick={2.2} /></button><button type="button" class="quiet" disabled={i === l.length - 1} aria-label={word("Down")} title={word("Down")} onClick={() => keep(step(full, id, 1), id)}><Icon name="down" size={18} thick={2.2} /></button></>}
          {a.fixed && <button type="button" class="quiet" onClick={() => { const { fixed: _, ...r } = full[id]!; keep({ ...full, [id]: { ...r, h: need[id] ?? r.h } }, id); }}>{word("Fit height")}</button>}{tools?.(id)}</div>}
        {b.apps ? <div class="appbox"><div class="wfit" inert={still}>{b.body}</div></div> : <article class={"widget " + (b.look ?? "") + (a.fixed ? " fixed" : "")}><div class="wfit" inert={!!set}><h2>{b.name}</h2>{b.body}</div></article>}
        {set && free && <span class="wsize" onPointerDown={drag(id, true)} title={word(b.apps ? "Drag to change the width" : "Drag to change the size")} aria-hidden="true" />}</div>; })}</div>;
}

const titled = (w: T.HomeWidget, got?: T.WidgetSeen) => w.kind === "clock" && w.place && !got?.data ? w.place : kindName(w.kind);

/** The whole page of somebody who looks at it. The widgets ask again every 30 seconds. */
export function Laid({ of, apps, children }: { of?: T.HomeWidgets; apps: T.HomeShown[]; children: ComponentChildren }) {
  const l = of?.widgets ?? [];
  if (!l.length) return <>{children}</>;
  return <Board boxes={[...l.map((w): Shown => ({ id: w.id, at: w.at ?? w.at_everyone, wide: w.wide, name: titled(w, w), look: "w-" + w.kind, body: <Body w={w} apps={apps} /> })), { id: programs, apps: true, at: of?.apps_at, name: word("Apps"), body: children }]} />;
}

type Kept = Pick<T.HomeSettings, "widgets" | "apps_at" | "apps_at_everyone">;

/** Changes what is on one of the pages, and where. Nothing is saved here. Around puts a frame around the boxes, such as the preview. */
export function Boards({ value, set, page, turn, apps, still, around = x => x, children }: { value: Kept; set: (y: Partial<Kept>) => void; page: string; turn: (p: string) => void; apps: T.HomeShown[]; still?: boolean; around?: (x: ComponentChildren) => ComponentChildren; children: ComponentChildren }) {
  const everyone = page === "everyone", all = value.widgets ?? [], mine = all.filter(w => everyone ? w.everyone : w.admin), [edit, open] = useState<string>(), [got, take] = useState<Record<string, T.WidgetSeen>>({});
  const at = (w: T.HomeWidget) => everyone ? w.at_everyone : w.at, appsAt = everyone ? value.apps_at_everyone : value.apps_at;
  // What they would show is asked again when one is added or changed, not when one is moved.
  const asked = JSON.stringify(mine.map(w => ({ ...w, at: undefined, at_everyone: undefined, wide: undefined })));
  useEffect(() => {
    let over = false;
    const t = setTimeout(() => call<T.HomeWidgets>("POST", "/home/widgets", { widgets: JSON.parse(asked), everyone }).then(x => { if (!over) take(Object.fromEntries(x.widgets.map(w => [w.id, w]))); }, () => {}), 250);
    return () => { over = true; clearTimeout(t); };
  }, [asked, everyone]);
  const lay = (s: Spots | undefined) => set({ widgets: all.map(w => mine.includes(w) ? { ...w, [everyone ? "at_everyone" : "at"]: s?.[w.id] } : w), [everyone ? "apps_at_everyone" : "apps_at"]: s?.[programs] });
  const drop = (w: T.HomeWidget) => { const y = everyone ? { ...w, everyone: undefined, at_everyone: undefined } : { ...w, admin: undefined, at: undefined }; set({ widgets: y.admin || y.everyone ? all.map(x => x.id === w.id ? y : x) : all.filter(x => x.id !== w.id) }); };
  const boxes: Shown[] = [...mine.map((w): Shown => ({ id: w.id, at: at(w), wide: w.wide, name: titled(w, got[w.id]), look: "w-" + w.kind, body: <Body w={{ ...got[w.id], ...w }} apps={apps} /> })), { id: programs, apps: true, at: appsAt, name: word("Apps"), body: children }];
  const one = all.find(w => w.id === edit);
  return <><div class="row boardbar"><Select aria-label={word("Page")} value={page} set={turn} of={[["admin", word("Administrator's page")], ["everyone", word("Page for everybody")]]} />
    <Select aria-label={word("Widget to add")} value="" set={k => k && set({ widgets: [...all, fresh(k, everyone)] })} of={[["", word("Add a widget …")], ...kinds]} />
    {(appsAt || mine.some(at)) && <button type="button" class="quiet" onClick={() => lay(undefined)}>Arrange automatically</button>}</div>
    {around(mine.length ? <Board boxes={boxes} set={lay} still={still} tools={id => { const w = mine.find(x => x.id === id); return w && <><button type="button" class="quiet" onClick={() => open(id)}>Edit</button><button type="button" class="quiet" aria-label={word(`Remove ${kindName(w.kind)}`)} title={word("Remove")} onClick={() => drop(w)}><Icon name="cross" size={16} /></button></>; }} /> : <div inert={still}>{children}</div>)}
    {one && <WidgetEdit of={one} close={() => open(undefined)} done={x => { set({ widgets: x.admin || x.everyone ? all.map(w => w.id === x.id ? x : w) : all.filter(w => w.id !== x.id) }); open(undefined); }} remove={() => { set({ widgets: all.filter(w => w.id !== one.id) }); open(undefined); }} />}</>;
}
