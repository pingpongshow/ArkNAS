// The pieces that all pages are made of.
import { render, type ComponentChildren, type JSX } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Refused } from "./api";
import { Icon, iconOf } from "./icons";
import { one, word } from "./words";

type Kids = { children?: ComponentChildren };

export const Card = ({ title, right, children, wide, flat, icon = iconOf(title) }: Kids & { title?: ComponentChildren; right?: ComponentChildren; wide?: boolean; flat?: boolean; icon?: string }) =>
  <section class={"card" + (wide ? " wide" : "")}>
    {title && <header><h2>{icon && <Icon name={icon} />}{title}</h2>{right && <div class="right">{right}</div>}</header>}
    {flat ? children : <div class="in">{children}</div>}
  </section>;

export const Note = ({ kind = "", children }: Kids & { kind?: "" | "warn" | "bad" | "good" }) => <div class={"note " + kind} role={kind === "bad" ? "alert" : undefined}>{children}</div>;
export const Tag = ({ kind = "", children }: Kids & { kind?: string }) => <span class={"tag " + kind}>{children}</span>;
const running = ["running", "open", "started"];
/** The server's words for states, as people read them. */
const words: Record<string, string> = { running: word("running"), open: word("open"), started: word("started"), stopped: word("stopped"), closed: word("closed"), paused: word("paused"), exited: word("ended"), missing: word("missing"), created: word("not started yet"), restarting: word("starts again"), waiting: word("waiting"), locked: word("locked"), saved: word("saved"), connected: word("connected") };
export const says = (of: string) => words[of] ?? of;
/** Whether something runs, with a sign that also works without colours. */
export const State = ({ of, text }: { of: string; text?: string }) => <span class={"state " + (running.includes(of) ? "good" : ["stopped", "closed", "exited", "missing", "created"].includes(of) ? "off" : "warn")}><Icon name={running.includes(of) ? "start" : "stop"} size={13} thick={2.4} />{text ?? says(of)}</span>;
export const Wrong = ({ error }: { error?: Error }) => error ? <Note kind="bad">{error.message}</Note> : null;

export const Meter = ({ part, kind = "", label }: { part: number; kind?: string; label: string }) => {
  const p = Math.max(0, Math.min(100, part));
  return <div class={"meter " + kind} role="meter" aria-label={label} aria-valuenow={Math.round(p)} aria-valuemin={0} aria-valuemax={100}><i style={{ width: p + "%" }} /></div>;
};

export const Field = ({ label, help, children }: Kids & { label: string; help?: ComponentChildren }) =>
  <label class="field"><span>{label}</span>{children}{help && <small>{help}</small>}</label>;

type Input = Omit<JSX.IntrinsicElements["input"], "onInput" | "value"> & { value: string | number; set: (s: string) => void };
export const Text = ({ set, ...p }: Input) => <input type="text" spellcheck={false} autocapitalize="off" {...p as object} onInput={e => set(e.currentTarget.value)} />;

export const Check = ({ on, set, children, help, disabled }: Kids & { on: boolean; set: (b: boolean) => void; help?: ComponentChildren; disabled?: boolean }) =>
  <label class="check"><input type="checkbox" checked={on} disabled={disabled} onChange={e => set(e.currentTarget.checked)} /><span>{children}{help && <small>{help}</small>}</span></label>;

export function Select({ value, set, of, ...p }: { value: string; set: (s: string) => void; of: [string, string][] | string[]; class?: string; "aria-label"?: string; disabled?: boolean }) {
  const all = of.map(o => typeof o === "string" ? [o, o] as const : o);
  return <select {...p} value={value} onChange={e => set(e.currentTarget.value)}>{!all.some(o => o[0] === value) && <option value={value}>{value}</option>}{all.map(([v, t]) => <option key={v} value={v}>{t}</option>)}</select>;
}

let radios = 0;
export function Choice({ label, value, set, of, bare }: { label: string; value: string; set: (s: string) => void; of: [string, string, string?][]; bare?: boolean }) {
  const [name] = useState(() => "r" + radios++);
  return <div class="field" role="radiogroup" aria-labelledby={name}><span id={name} class={bare ? "unseen" : undefined}>{label}</span><div class="radios">{of.map(([v, t, h]) => <label class="check" key={v}><input type="radio" name={name} checked={v === value} onChange={() => set(v)} /><span>{t}{h && <small>{h}</small>}</span></label>)}</div></div>;
}

/** A window in front of the page. */
export function Dialog({ title, close, children, wide, cross, submit }: Kids & { title: string; close: () => void; wide?: boolean; cross?: boolean; submit?: () => void }) {
  const at = useRef<HTMLDialogElement>(null);
  useEffect(() => { at.current?.showModal(); }, []);
  return <dialog ref={at} class={wide ? "wide" : ""} aria-label={title} onCancel={e => { e.preventDefault(); close(); }}>
    <form onSubmit={e => { e.preventDefault(); submit?.(); }}><h2>{title}</h2>{cross && <button type="button" class="quiet cross" aria-label="Close" title="Close" onClick={close}><Icon name="cross" thick={2.2} /></button>}{children}</form>
  </dialog>;
}

/** What to do, and how it went. While it's being done it can't be started again. */
export function useDo() {
  const [busy, work] = useState(false);
  const [error, fail] = useState<Refused>();
  const go = async (f: () => Promise<unknown>) => {
    work(true); fail(undefined);
    try { await f(); return true; } catch (e) { fail(e as Refused); return false; } finally { work(false); }
  };
  return { busy, error, go, clear: () => fail(undefined) };
}

/**
 * For what needs one's own password again. The server says whether it does, as it remembers
 * for some minutes that it was given. Returns the question, and what asks it if it has to.
 */
export function useProof(): [preact.JSX.Element | null, <X>(f: (own?: string) => Promise<X>) => Promise<X>] {
  const [q, put] = useState<{ again: (own: string) => Promise<boolean>; stop: () => void }>(), [word, type] = useState(""), d = useDo();
  const ask = <X,>(f: (own?: string) => Promise<X>) => f().catch((e: Refused) => {
    if (e.code !== "password") throw e;
    type(""); d.clear();
    return new Promise<X>((yes, no) => put({
      again: own => d.go(async () => { try { yes(await f(own)); } catch (x) { if (/password/.test((x as Refused).message) && (x as Refused).status === 403) throw x; no(x); } }),
      stop: () => { put(undefined); no(new Refused("Nothing was done, because you didn't give your password.", "stopped", 0)); },
    }));
  });
  return [q ? <Dialog title="Your password, please" close={q.stop} submit={() => q.again(word).then(ok => ok && put(undefined))}><div class="stack"><Wrong error={d.error} /><p>This opens the whole server, so it needs the password with which you sign in here.</p>
    <Field label="Your password"><Text type="password" value={word} set={type} autofocus autocomplete="current-password" required /></Field>
    <footer><button type="button" onClick={q.stop}>Cancel</button><button class="main" disabled={d.busy || !word}>Go on</button></footer></div></Dialog> : null, ask];
}

/** What can be chosen: its name, what it does, and a picture. "-" draws a line between groups. */
export type Choosable = false | undefined | "" | "-" | [string, () => void, string?];

/** A button with several things to choose from. */
export function Menu({ label, items, quiet, dots, face, says }: { label: string; says?: string; quiet?: boolean; dots?: boolean; face?: ComponentChildren; items: Choosable[] }) {
  const [up, open] = useState(false);
  const box = useRef<HTMLDivElement>(null), button = useRef<HTMLButtonElement>(null), host = useRef<HTMLDivElement | null>(null), fresh = useRef(false);
  const shut = (back: boolean) => { open(false); if (back) button.current?.focus(); };
  useEffect(() => {
    if (!up) return;
    const away = (e: Event) => {
      const t = e.target instanceof Node ? e.target : null, inside = !!t && !!host.current?.contains(t);
      if (e instanceof KeyboardEvent) { if (e.key === "Escape") shut(inside || t === button.current); }
      else if (e.type === "scroll" || e.type === "resize" ? !inside : !inside && !(t && box.current?.contains(t))) open(false);
    };
    for (const t of ["mousedown", "keydown", "scroll", "resize"]) addEventListener(t, away, true);
    return () => { for (const t of ["mousedown", "keydown", "scroll", "resize"]) removeEventListener(t, away, true); };
  }, [up]);
  // The list lives at the end of the page (or of the dialog it's in), so that no card or table with
  // scrolling can cut it off.
  useLayoutEffect(() => {
    if (!up) return;
    const h = document.createElement("div");
    h.className = "menu menuhost";
    (box.current?.closest("dialog[open]") ?? document.body).append(h);
    host.current = h;
    return () => { render(null, h); h.remove(); host.current = null; };
  }, [up]);
  // Lines only stand between things.
  const list = items.filter(Boolean).filter((x, i, l) => x !== "-" || i < l.length - 1 && l[i + 1] !== "-" && l.slice(0, i).some(y => y !== "-")) as ("-" | [string, () => void, string?])[];
  useLayoutEffect(() => {
    const h = host.current;
    if (!up || !h) return;
    const keys = (e: KeyboardEvent) => {
      const all = [...h.querySelectorAll<HTMLElement>("[role=menuitem]")], i = all.indexOf(document.activeElement as HTMLElement);
      const to = ({ ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: all.length - 1 } as Record<string, number>)[e.key];
      if (to !== undefined) { e.preventDefault(); all[(to + all.length) % all.length]?.focus(); }
      else if (e.key === "Tab") shut(true);
    };
    render(<div role="menu" aria-label={label} onKeyDown={keys}>{list.map((x, i) => x === "-" ? <hr key={i} /> : <button type="button" role="menuitem" key={x[0]} onClick={() => { shut(true); x[1](); }}>{x[2] && <Icon name={x[2]} size={18} thick={2} />}{x[0]}</button>)}</div>, h);
    // Below the button if it fits, else above, and always within the window.
    const m = h.firstElementChild as HTMLElement, r = button.current!.getBoundingClientRect(), high = m.offsetHeight, wide = m.offsetWidth;
    const top = r.bottom + 4 + high <= innerHeight - 40 ? r.bottom + 4 : r.top - 4 - high >= 8 ? r.top - 4 - high : Math.max(8, innerHeight - 40 - high);
    m.style.top = top + "px";
    m.style.left = Math.min(Math.max(8, face ? r.left : r.right - wide), innerWidth - 8 - wide) + "px";
    if (fresh.current) { fresh.current = false; (m.querySelector("[role=menuitem]") as HTMLElement | null)?.focus(); }
  });
  if (!list.length) return face ? <>{face}</> : null;
  return <div class="menu" ref={box}>
    <button type="button" ref={button} class={face ? "face" : quiet || dots ? "quiet" : ""} aria-label={says ?? (face || dots ? label : undefined)} title={says ?? (face || dots ? label : undefined)} aria-haspopup="menu" aria-expanded={up} onClick={() => { fresh.current = !up; open(!up); }}>{face ?? (dots ? <Icon name="dots" size={18} thick={2.8} /> : `${label} ▾`)}</button>
  </div>;
}

/** Asks before something that can't be taken back. */
export function Sure({ title, children, yes, danger, off, go, close }: Kids & { title: string; yes: string; danger?: boolean; off?: boolean; go: () => Promise<unknown>; close: () => void }) {
  const d = useDo();
  const act = async () => { if (await d.go(go)) close(); };
  return <Dialog title={title} close={close} submit={act}><Wrong error={d.error} />{children}
    <footer><button type="button" onClick={close}>Cancel</button><button class={danger ? "danger" : "main"} disabled={d.busy || off}>{yes}</button></footer></Dialog>;
}

let instead: ((path: string) => void) | undefined;
/** Another way to open a page from now on, such as by loading everything anew. */
export const onMove = (f: (path: string) => void) => { instead = f; };
const move = (path: string) => { if (instead) return instead(path); history.pushState(null, "", path); dispatchEvent(new PopStateEvent("popstate")); scrollTo(0, 0); };
export const go = (path: string) => { if (unsaved) unsaved.ask(path); else move(path); };

/** The page with changes that aren't saved, if there is one. It's asked before another page is opened. */
let unsaved: { at: string; ask: (path: string) => void } | undefined;
// This stands before all others who want to know about the browser's Back.
addEventListener("popstate", e => {
  if (!unsaved || location.pathname === unsaved.at) return;
  const to = location.pathname;
  history.pushState(null, "", unsaved.at);
  e.stopImmediatePropagation();
  unsaved.ask(to);
}, true);
addEventListener("beforeunload", e => { if (unsaved) e.preventDefault(); });

/** Saves a whole page. It stays in view, and says what isn't saved: parts of the page, which are looked up in the language, and own, names that people gave, which stay as they are. */
export function SaveBar({ changes, own = [], busy, error, save, undo, saved, yes = "Save", more }: { changes: string[]; own?: string[]; busy: boolean; error?: Error; save: () => void; undo: () => void; saved?: boolean; yes?: string; more?: ComponentChildren }) {
  const [to, ask] = useState<string>(), names = [...changes.map(c => one(c)), ...own], some = names.length > 0;
  useEffect(() => { unsaved = some ? { at: location.pathname, ask } : undefined; return () => { unsaved = undefined; }; }, [some]);
  return <div class={"savebar" + (some ? " on" : "")}><Wrong error={error} /><div class="row"><span role="status">{some ? <>Not saved yet: <strong>{names.slice(0, 6).join(", ")}</strong>{changes.length > 6 && ` and ${changes.length - 6} more`}</> : saved ? <span class="good">Saved</span> : <span class="soft">Everything is saved.</span>}</span>
    <span class="right"><button type="button" disabled={!some || busy} onClick={undo}>Discard</button>{more}<button type="button" class="main" disabled={!some || busy} onClick={save}>{yes}</button></span></div>
    {to !== undefined && <Dialog title="Leave without saving?" close={() => ask(undefined)} submit={() => { unsaved = undefined; ask(undefined); move(to); }}><p>Not saved yet: {names.join(", ")}.</p><footer><button type="button" onClick={() => ask(undefined)} autofocus>Stay here</button><button class="danger">Leave</button></footer></Dialog>}</div>;
}

/** Some choices side by side. */
export const Sides = ({ label, value, set, of, off }: { label: string; value: string; set: (v: string) => void; of: [string, string, string?][]; off?: boolean }) =>
  <div class="sides" role="radiogroup" aria-label={label}>{of.map(([v, t, why]) => <button key={v} type="button" role="radio" aria-checked={v === value} disabled={off || !!why} title={why} onClick={() => set(v)}>{t}</button>)}</div>;
/** A link to one of our own pages. */
export const Link = ({ to, children, ...p }: Kids & { to: string } & Record<string, unknown>) =>
  <a href={to} {...p} onClick={e => { if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) { e.preventDefault(); go(to); } }}>{children}</a>;
