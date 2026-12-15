// What the pages of the network and its services have in common.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { copy } from "./about";
import { bytes, number } from "./api";
import { Icon } from "./icons";

/** Parts of one page. What was changed in one part is still there after looking at another. */
export function useTab(under: string, path: string[], keys: string[]): [string, (k: string) => void] {
  const now = () => keys.includes(path[1] ?? "") ? path[1]! : "", [tab, set] = useState(now);
  useEffect(() => { set(now()); }, [path.join("/")]);
  return [tab, k => { history.replaceState(history.state, "", under + (k && "/" + k)); set(k); }];
}

export const Tabs = ({ label, under, of, at, set, children }: { label: string; under: string; of: [string, string][]; at: string; set: (k: string) => void; children?: ComponentChildren }) =>
  <div class="subtabs"><nav aria-label={label}>{of.map(([k, t]) => <a key={k} href={under + (k && "/" + k)} aria-current={k === at ? "page" : undefined} onClick={e => { if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) { e.preventDefault(); set(k); } }}>{t}</a>)}</nav>{children}</div>;

/** Puts a text where it can be pasted from. */
export function Copy({ text, label = "Copy", words }: { text: string; label?: string; words?: string }) {
  const [ok, set] = useState(false), timer = useRef(0);
  useEffect(() => () => clearTimeout(timer.current), []);
  const take = (e: Event) => copy(text, (e.currentTarget as Element).parentElement!).then(y => { set(y); clearTimeout(timer.current); timer.current = window.setTimeout(() => set(false), 2000); });
  return <button type="button" class={words ? "" : "quiet copy"} onClick={take} aria-label={words ? label : `${label}: ${text}`} title={label}><Icon name={ok ? "check" : "copy"} size={16} thick={2} />{words && !ok && ` ${words}`}<span role="status">{ok ? "Copied" : ""}</span></button>;
}

/** A text to be used elsewhere, with a button that copies it. */
export const Line = ({ text }: { text: string }) => <span class="copyline"><code class="mono">{text}</code><Copy text={text} /></span>;

/** Something that is only shown, in line with the fields around it. */
export const Given = ({ label, children, help }: { label: string; children: ComponentChildren; help?: ComponentChildren }) => <div class="field"><span>{label}</span><div>{children}</div>{help && <small>{help}</small>}</div>;

/** Some values side by side, each below its name. */
export const Values = ({ of }: { of: ([string, ComponentChildren] | false | undefined)[] }) =>
  <dl class="values">{of.filter(x => !!x).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>;

export const speed = (mbit?: number) => !mbit ? "" : mbit >= 1000 ? `${number(mbit / 1000, mbit % 1000 ? 1 : 0)} Gbit/s` : `${mbit} Mbit/s`;

/** How much goes through each connection, from two looks at what went through in all. */
export function useRates(of?: { id: string; received: number; sent: number }[]): (id: string) => [string, string] | undefined {
  const last = useRef<{ at: number; of: typeof of; rates: Map<string, [number, number]> }>({ at: 0, of: undefined, rates: new Map() }), l = last.current;
  if (of && of !== l.of) {
    const t = Date.now(), s = (t - l.at) / 1000;
    if (l.of && s > .5) l.rates = new Map(of.flatMap(x => { const o = l.of!.find(y => y.id === x.id); return o && x.received >= o.received && x.sent >= o.sent ? [[x.id, [(x.received - o.received) / s, (x.sent - o.sent) / s]] as [string, [number, number]]] : []; }));
    l.at = t; l.of = of;
  }
  return id => { const r = l.rates.get(id); return r && [bytes(Math.round(r[0])) + "/s", bytes(Math.round(r[1])) + "/s"]; };
}

/** A card whose inside is only shown when somebody wants it. Its state can be read without that. */
export function Fold({ title, icon, right, open, children }: { title: string; icon: string; right?: ComponentChildren; open?: boolean; children: ComponentChildren }) {
  const [on, set] = useState(!!open);
  useEffect(() => { if (open) set(true); }, [open]);
  return <section class="card folds"><header><h2><button type="button" aria-expanded={on} onClick={() => set(!on)}><Icon name={icon} />{title}<Icon name={on ? "down" : "right"} size={16} thick={2.2} /></button></h2>{right && <div class="right">{right}</div>}</header>{on && <div class="in">{children}</div>}</section>;
}
