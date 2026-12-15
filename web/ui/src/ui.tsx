// The pieces that all pages are made of.
import type { ComponentChildren, JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Refused } from "./api";
import { Icon, iconOf } from "./icons";
import { word } from "./words";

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
export const Text = ({ set, ...p }: Input) => <input type="text" spellcheck={false} autocapitalize="off" {...p} onInput={e => set(e.currentTarget.value)} />;

export const Check = ({ on, set, children, help, disabled }: Kids & { on: boolean; set: (b: boolean) => void; help?: ComponentChildren; disabled?: boolean }) =>
  <label class="check"><input type="checkbox" checked={on} disabled={disabled} onChange={e => set(e.currentTarget.checked)} /><span>{children}{help && <small>{help}</small>}</span></label>;

export function Select({ value, set, of, ...p }: { value: string; set: (s: string) => void; of: [string, string][] | string[]; class?: string; "aria-label"?: string; disabled?: boolean }) {
  const all = of.map(o => typeof o === "string" ? [o, o] as const : o);
  return <select {...p} value={value} onChange={e => set(e.currentTarget.value)}>{!all.some(o => o[0] === value) && <option value={value}>{value}</option>}{all.map(([v, t]) => <option key={v} value={v}>{t}</option>)}</select>;
}

let radios = 0;
export function Choice({ label, value, set, of }: { label: string; value: string; set: (s: string) => void; of: [string, string, string?][] }) {
  const [name] = useState(() => "r" + radios++);
  return <div class="field" role="radiogroup" aria-labelledby={name}><span id={name}>{label}</span><div class="radios">{of.map(([v, t, h]) => <label class="check" key={v}><input type="radio" name={name} checked={v === value} onChange={() => set(v)} /><span>{t}{h && <small>{h}</small>}</span></label>)}</div></div>;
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
export function Menu({ label, items, quiet, dots, face }: { label: string; quiet?: boolean; dots?: boolean; face?: ComponentChildren; items: Choosable[] }) {
  const [at, open] = useState<{ top: string; right?: string; left?: string } | null>(null);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!at) return;
    const away = (e: Event) => { if (e instanceof KeyboardEvent ? e.key === "Escape" : e.type === "scroll" || !box.current?.contains(e.target as Node)) open(null); };
    for (const t of ["mousedown", "keydown", "scroll"]) addEventListener(t, away, true);
    return () => { for (const t of ["mousedown", "keydown", "scroll"]) removeEventListener(t, away, true); };
  }, [at]);
  // Lines only stand between things.
  const list = items.filter(Boolean).filter((x, i, l) => x !== "-" || i < l.length - 1 && l[i + 1] !== "-" && l.slice(0, i).some(y => y !== "-")) as ("-" | [string, () => void, string?])[];
  if (!list.length) return face ? <>{face}</> : null;
  return <div class="menu" ref={box}>
    <button type="button" class={face ? "face" : quiet || dots ? "quiet" : ""} aria-label={face || dots ? label : undefined} title={face || dots ? label : undefined} aria-haspopup="menu" aria-expanded={!!at} onClick={e => {
      const r = e.currentTarget.getBoundingClientRect(), high = list.reduce((n, x) => n + (x === "-" ? 9 : 32), 12);
      open(at ? null : { top: (r.bottom + high <= innerHeight - 40 ? r.bottom + 4 : r.top - high >= 12 ? r.top - high - 4 : Math.max(8, innerHeight - 40 - high)) + "px", ...(face ? { left: r.left + "px" } : { right: innerWidth - r.right + "px" }) });
    }}>{face ?? (dots ? <Icon name="dots" size={18} thick={2.8} /> : `${label} ▾`)}</button>
    {at && <div role="menu" style={at}>{list.map((x, i) => x === "-" ? <hr key={i} /> : <button type="button" role="menuitem" key={x[0]} onClick={() => { open(null); x[1](); }}>{x[2] && <Icon name={x[2]} size={18} thick={2} />}{x[0]}</button>)}</div>}
  </div>;
}

/** Asks before something that can't be taken back. */
export function Sure({ title, children, yes, danger, off, go, close }: Kids & { title: string; yes: string; danger?: boolean; off?: boolean; go: () => Promise<unknown>; close: () => void }) {
  const d = useDo();
  const act = async () => { if (await d.go(go)) close(); };
  return <Dialog title={title} close={close} submit={act}><Wrong error={d.error} />{children}
    <footer><button type="button" onClick={close}>Cancel</button><button class={danger ? "danger" : "main"} disabled={d.busy || off}>{yes}</button></footer></Dialog>;
}

const move = (path: string) => { history.pushState(null, "", path); dispatchEvent(new PopStateEvent("popstate")); scrollTo(0, 0); };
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

/** Saves a whole page. It stays in view, and says what isn't saved. */
export function SaveBar({ changes, busy, error, save, undo, saved, yes = "Save", more }: { changes: string[]; busy: boolean; error?: Error; save: () => void; undo: () => void; saved?: boolean; yes?: string; more?: ComponentChildren }) {
  const [to, ask] = useState<string>(), some = changes.length > 0;
  useEffect(() => { unsaved = some ? { at: location.pathname, ask } : undefined; return () => { unsaved = undefined; }; }, [some]);
  return <div class={"savebar" + (some ? " on" : "")}><Wrong error={error} /><div class="row"><span role="status">{some ? <>Not saved yet: <strong>{changes.slice(0, 6).join(", ")}</strong>{changes.length > 6 && ` and ${changes.length - 6} more`}</> : saved ? <span class="good">Saved</span> : <span class="soft">Everything is saved.</span>}</span>
    <span class="right"><button type="button" disabled={!some || busy} onClick={undo}>Discard</button>{more}<button type="button" class="main" disabled={!some || busy} onClick={save}>{yes}</button></span></div>
    {to !== undefined && <Dialog title="Leave without saving?" close={() => ask(undefined)} submit={() => { unsaved = undefined; ask(undefined); move(to); }}><p>Not saved yet: {changes.join(", ")}.</p><footer><button type="button" onClick={() => ask(undefined)} autofocus>Stay here</button><button class="danger">Leave</button></footer></Dialog>}</div>;
}

/** Some choices side by side. */
export const Sides = ({ label, value, set, of, off }: { label: string; value: string; set: (v: string) => void; of: [string, string, string?][]; off?: boolean }) =>
  <div class="sides" role="radiogroup" aria-label={label}>{of.map(([v, t, why]) => <button key={v} type="button" role="radio" aria-checked={v === value} disabled={off || !!why} title={why} onClick={() => set(v)}>{t}</button>)}</div>;
/** A link to one of our own pages. */
export const Link = ({ to, children, ...p }: Kids & { to: string } & Record<string, unknown>) =>
  <a href={to} {...p} onClick={e => { if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) { e.preventDefault(); go(to); } }}>{children}</a>;
