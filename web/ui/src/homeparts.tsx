// The programs on the home page, as the page itself and its settings show them.
import { useState } from "preact/hooks";
import "./home.css";
import { Icon } from "./icons";
import type * as T from "./types";

export const Picture = ({ of }: { of: T.HomeShown }) => {
  const [bad, set] = useState(false);
  return of.icon && !bad ? <img class="app" alt="" src={"/api/v1/home/icon/" + encodeURIComponent(of.name)} onError={() => set(true)} /> : <span class="app" aria-hidden="true">{of.title[0]?.toUpperCase()}</span>;
};

export const Tile = ({ of: a }: { of: T.HomeShown }) => {
  const inside = <><Picture of={a} /><strong>{a.title}</strong>{a.hidden && <span class="mark" title="Only you see it"><Icon name="hidden" size={16} /><span class="unseen">Only you see it</span></span>}</>;
  return <li class={a.hidden ? "hid" : ""}>{a.page ? <a href={a.page} title={a.comment} target="_blank" rel="noreferrer">{inside}</a> : <div class="door" title="It has no page.">{inside}</div>}</li>;
};

const key = "folded groups", folded = (): string[] => { try { return JSON.parse(localStorage.getItem(key) ?? "[]"); } catch { return []; } };
function Group({ name, children }: { name: string; children: preact.ComponentChildren }) {
  const [off, set] = useState(() => folded().includes(name)), turn = () => { set(!off); try { localStorage.setItem(key, JSON.stringify([...folded().filter(x => x !== name), ...(off ? [] : [name])])); } catch { /* private window */ } };
  return <section class="shelf">{name && <header><h2>{name}</h2><button type="button" class="quiet" aria-expanded={!off} aria-label={`${off ? "Show" : "Hide"} ${name}`} onClick={turn}><Icon name={off ? "down" : "up"} size={18} thick={2.2} /></button></header>}{!(off && name) && children}</section>;
}

export const Apps = ({ of }: { of: T.HomeShown[] }) => {
  const groups = [...new Set(of.map(a => a.group ?? ""))];
  return <>{groups.map(g => <Group key={g} name={g || (groups.length > 1 ? "Other" : "")}><ul class="doors">{of.filter(a => (a.group ?? "") === g).map(a => <Tile key={a.name} of={a} />)}</ul></Group>)}</>;
};
