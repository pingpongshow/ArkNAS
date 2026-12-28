import { choice, learn } from "./look";
import "./style.css";
import "./docker.css";
import "./vms.css";
import "./net.css";
import "./tools.css";
import "./mine.css";
import "./plug.css";
import "./care.css";
import icon from "./icon.svg";
import { Component, options, render } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { About } from "./about";
import { call, heard, hour, onLeft, span, useGet } from "./api";
import type * as T from "./types";
import { everywhere, word } from "./words";
import { go as to, Link, Menu, Note, Wrong } from "./ui";
import { Sign } from "./sign";
import { Dashboard } from "./dashboard";
import { Main } from "./storage";
import { Shares } from "./shares";
import { Face, Users } from "./users";
import { Docker } from "./docker";
import { Bell, logs, LogWindow, Notifications } from "./notices";
import { Icon } from "./icons";
import { moved, Search } from "./places";
import { Plugins } from "./plugins";
import { Store } from "./appstore";
import { useAttention } from "./appparts";
import { Keep } from "./network";
import { Screen, VMs } from "./vms";
import { Settings } from "./settings";
import { terminal, TerminalWindow } from "./terminal";
import { Tools } from "./tools";
import { Backup } from "./backup";
import { TrialBar } from "./trial";
import { Power } from "./power";
import { EndingBar } from "./config";
import { SafeBar } from "./operation";
import { NewerBar } from "./newer";
import { Working } from "./plan";
import { TopUse } from "./display";
import { PopUps } from "./notify";

export interface Page { me: T.Me; path: string[]; array?: T.Array; pools?: T.Pool[]; again: () => void; reload: () => void }

const tabs: [string, string, (p: Page) => preact.JSX.Element][] = [
  ["", "Dashboard", Dashboard], ["main", "Main", Main], ["shares", "Shares", Shares], ["users", "Users", Users], ["settings", "Settings", Settings], ["plugins", "Plugins", Plugins], ["docker", "Docker", Docker], ["vms", "VMs", VMs], ["apps", "Apps", Store], ["tools", "Tools", Tools], ["backup", "Backup", Backup],
];

type Quick = [string, string, () => void];

const states: Record<string, [string, string]> = {
  started: ["good", "Array started"], working: ["good", "Array started"], paused: ["good", "Array started"], maintenance: ["warn", "Storage is in maintenance mode"],
  stopped: ["", "Array stopped"], empty: ["", "No array is set up"], unassigned: ["warn", "The array is waiting for its disks"], changed: ["warn", "The array's disks have changed"],
  blocked: ["bad", "The array can't start"], unsettled: ["warn", "A change was cut short"], unknown: ["bad", "The array's state is unknown"],
};

export const stateOf = (a?: T.Array, pools?: T.Pool[]): [string, string] => {
  if (!a) return ["", "Looking …"];
  // As the buttons Start and Stop say. Without an array, the pools are what is started.
  const known = (pools ?? []).filter(p => p.known), moving = known.find(p => p.busy);
  if (a.state === "empty" && moving) return ["", moving.state === "open" ? "Stopping …" : "Starting …"];
  if (a.state === "empty" && known.some(p => p.state === "open")) return ["good", "Pools started"];
  if (a.state === "empty" && known.length && !known.some(p => p.state === "locked")) return ["", "Pools stopped"];
  if (a.slots.some(s => s.locked) || pools?.some(p => p.state === "locked")) return ["warn", "Storage is locked"];
  return states[a.state] ?? ["", a.state];
};

/** Opens the page that somebody wants to see first, once, if the address names no other. */
let begun = false;
function begin() {
  if (!begun && location.pathname === "/" && choice().start) { history.replaceState(null, "", "/" + choice().start); dispatchEvent(new PopStateEvent("popstate")); }
  begun = true;
}

function Frame({ me, reload }: { me: T.Me; reload: () => void }) {
  const [path, move] = useState(location.pathname);
  useEffect(() => { const f = () => move(location.pathname); addEventListener("popstate", f); return () => removeEventListener("popstate", f); }, []);
  const parts = path.split("/").filter(Boolean).map(p => { try { return decodeURIComponent(p); } catch { return p; } });
  const array = useGet<T.Array>("/array", 3), pools = useGet<T.Pool[]>("/pools", 5);
  const [power, ask] = useState<"" | "restart" | "shutdown" | "safe">(""), [seek, look] = useState(false), [info, tell] = useState(false), [bell, ring] = useState(false), glass = useRef<HTMLButtonElement>(null), sys = useGet<T.System>("/system", 60), far = useFar(), small = useSmall();
  useEffect(() => { const f = (e: Event) => ask((e as CustomEvent).detail); addEventListener("power", f); return () => removeEventListener("power", f); }, []);
  const leave = async () => { await call("POST", "/auth/logout").catch(() => {}); reload(); };
  // Old addresses lead to where the page is now.
  useEffect(() => { const was = Object.keys(moved).find(k => path === "/" + k || path.startsWith(`/${k}/`)); if (was) { history.replaceState(history.state, "", "/" + moved[was] + path.slice(was.length + 1) + location.hash); dispatchEvent(new PopStateEvent("popstate")); } }, [path]);
  const mine = tabs.filter(t => t[0] === "plugins" || t[0] === "backup" ? me.role === "admin" : t[0] !== "users" || choice().users_in !== "settings");
  const look_ = useAttention(me.can.some(c => c.startsWith("docker:")));
  const tab = tabs.find(t => t[0] === (parts[0] ?? ""));
  useEffect(() => { document.title = `${tab?.[1] ?? "Not found"} · ${me.server}`; }, [tab, me.server]);
  // With the keyboard, one goes on in the new page, and not at the top of everything.
  const been = useRef(path);
  useEffect(() => { if (been.current !== path && document.activeElement === document.body) document.getElementById("content")?.focus({ preventScroll: true }); been.current = path; }, [path]);
  const [kind, text] = stateOf(array.data, pools.data);
  const again = () => { array.again(); pools.again(); };
  const page: Page = { me, path: parts.slice(1), array: array.data, pools: pools.data, again, reload };
  const Body = tab?.[2], system = me.can.some(c => c.startsWith("system:"));
  // On a phone, these are in a row below the menu of pages.
  const quick = ([me.terminal && ["script", "Terminal", () => terminal()], me.role === "admin" && ["folder", "Files", () => to("/tools/files")], system && ["info", "System information", () => tell(true)], me.role === "admin" && ["lines", "Log", logs], ["help", "Guides", () => to("/tools/guides")]] as (false | Quick)[]).filter(Boolean) as Quick[];
  return <>
    <button type="button" class="past" onClick={() => document.getElementById("content")?.focus()}>Skip to the content</button>
    <div class="bar"><div class="wrap">
      <Link to="/" class="name"><span dangerouslySetInnerHTML={{ __html: icon }} /><span>ArkNAS<small>{me.version}</small></span></Link>
      <div class="right"><small>{sys.data && `Uptime ${span((+new Date(sys.data.now) - +new Date(sys.data.booted)) / 1000)}`}</small><div><TopUse array={array.data} pools={pools.data} description={me.description} /><Bell open={() => ring(true)} />
        {me.picture && <Face name={me.user!} stamp={me.picture} size={26} />}<Menu quiet label={me.user ?? ""} items={[
          ["Account", () => to("/settings/account")], ["Theme …", () => to("/settings/look")],
          me.can.includes("system:change") && ["Restart the server …", () => ask("restart")],
          me.can.includes("system:change") && ["Switch the server off …", () => ask("shutdown")],
          ["Sign out", leave],
        ]} /></div>
      </div></div></div>
    <div class="bar tabbar"><div class="wrap"><Row of={mine.map(([k, n]) => [k, n])} at={parts[0] ?? ""} small={small} count={{ apps: look_.data?.length ?? 0 }} />
      <div class="quick">{[["search", "Search", () => look(true)] as Quick, ["leave", "Sign out", leave] as Quick, ...quick, ["alert", "Notifications", () => ring(true)] as Quick].map(q => <button key={q[0]} ref={q[0] === "search" ? glass : undefined} type="button" data-name={q[1]} data-phone={q[0] === "alert" || undefined} aria-label={q[1]} onClick={q[2]}><Icon name={q[0]} size={19} thick={2} /></button>)}</div>{seek && <Search me={me} tabs={mine.map(([k, n]) => [k, n])} close={back => { look(false); if (back) glass.current?.focus(); }} />}</div></div>
    {me.can.some(c => c.startsWith("system:")) && <><TrialBar me={me} /><EndingBar me={me} /></>}
    <NewerBar /><SafeBar me={me} />
    <main class="wrap" id="content" tabIndex={-1}>
      <Wrong error={array.error} />
      {Body ? <Guard at={path}><Body {...page} key={tab![0]} /></Guard> : <Note kind="warn">There is no such page. <Link to="/">Go to the dashboard</Link></Note>}
    </main>
    <div class="foot"><div class="wrap"><span class={"state " + kind}><Icon name={kind === "good" ? "start" : "stop"} size={15} thick={2.4} />{text}</span><Working array={array.data} pools={pools.data} />
      {!!array.data?.alerts.length && <Link to="/" class="small warn">{array.data.alerts.length === 1 ? "1 thing needs your attention" : `${array.data.alerts.length} things need your attention`}</Link>}
      <span class="made"><span>ArkNAS {me.version}</span><Link to="/tools/guides"><Icon name="book" size={15} thick={2} /> Manual</Link><Wire /></span></div></div>
    <div class="jump">{far.up && <button type="button" aria-label="To the top" title="To the top" onClick={() => scrollTo(0, 0)}><Icon name="up" thick={2.6} /></button>}{far.down && <button type="button" aria-label="To the end" title="To the end" onClick={() => scrollTo(0, document.body.scrollHeight)}><Icon name="down" thick={2.6} /></button>}</div>
    {bell && <Notifications me={me} close={() => ring(false)} />}
    <PopUps />
    {info && <About me={me} close={() => tell(false)} />}
    {power && <Power what={power} close={() => ask("")} />}
  </>;
}

/** The pages at the top. What doesn't fit is under "More". On a phone, all are in a menu. */
function Row({ of, at, small, count = {} }: { of: [string, string][]; at: string; small: boolean; count?: Record<string, number> }) {
  const n_ = (k: string) => !!count[k] && <span class="count" aria-label={`, ${count[k]} to look at`}>{count[k]}</span>;
  const nav = useRef<HTMLElement>(null), [fit, set] = useState(of.length), all = of.map(t => t[1] + (count[t[0]] ?? "")).join();
  useLayoutEffect(() => {
    const n = nav.current;
    if (!n) return;
    const f = () => { // the names are measured once, in a row that nobody sees
      const w = [...n.querySelectorAll<HTMLElement>(".measure > *")].map(e => e.offsetWidth), gap = parseFloat(getComputedStyle(n).columnGap) || 0, room = n.clientWidth, more = w.pop()!;
      let sum = 0, k = 0;
      for (; k < w.length && sum + w[k]! + (k < w.length - 1 ? gap + more : 0) <= room; k++) sum += w[k]! + gap;
      set(k);
    };
    const size = new ResizeObserver(f); size.observe(n); f(); document.fonts?.ready.then(f);
    return () => size.disconnect();
  }, [all, small]);
  const go_ = ([k, n]: [string, string]): [string, () => void] => [n, () => to("/" + k)];
  if (small) return <nav class="tabs phone" aria-label="Pages"><Menu label="All pages" face={<><Icon name="lines" size={20} thick={2} /><span>{of.find(t => t[0] === at)?.[1] ?? "Pages"}</span></>} items={of.map(go_)} /></nav>;
  // The open page is always seen, also if it would be under "More".
  const now = of.findIndex(t => t[0] === at), seen = now >= fit && fit > 0 ? [...of.slice(0, fit - 1), of[now]!] : of.slice(0, fit), rest = of.filter(t => !seen.includes(t));
  return <nav class="tabs" aria-label="Pages" ref={nav}>{seen.map(([k, n]) => <Link key={k} to={"/" + k} aria-current={k === at ? "page" : undefined}>{n}{n_(k)}</Link>)}{rest.length > 0 && <Menu label="More pages" face={<span>More ▾</span>} items={rest.map(go_)} />}
    <div class="measure" aria-hidden="true">{of.map(t => <span key={t[0]}>{t[1]}{n_(t[0])}</span>)}<span>More ▾</span></div></nav>;
}

/** Keeps a fault in one page from stopping everything else. */
class Guard extends Component<{ at: string; children?: preact.ComponentChildren }, { bad?: string }> {
  state: { bad?: string } = {};
  static getDerivedStateFromError(e: unknown) { return { bad: e instanceof Error ? e.message : String(e) }; }
  componentDidUpdate(was: { at: string }) { if (was.at !== this.props.at && this.state.bad !== undefined) this.setState({ bad: undefined }); }
  render() {
    return this.state.bad === undefined ? this.props.children : <Note kind="bad"><strong>This page can't be shown, because of a fault in ArkNAS.</strong> Nothing on the server has changed. The other pages still work.
      <p class="small mono">{this.state.bad}</p><p><button type="button" onClick={() => this.setState({ bad: undefined })}>Try again</button></p></Note>;
  }
}

/** Whether the server still answers. Every page asks it something every few seconds. */
function Wire() {
  const [, again] = useState(0), shown = useRef(0);
  useEffect(() => { const f = (e?: Event) => { if (e?.type === "visibilitychange" && !document.hidden) shown.current = Date.now(); again(n => n + 1); }, t = setInterval(() => f(), 5000); addEventListener("heard", f); document.addEventListener("visibilitychange", f); return () => { clearInterval(t); removeEventListener("heard", f); document.removeEventListener("visibilitychange", f); }; }, []);
  const on = heard.ok && (document.hidden || Date.now() - Math.max(heard.at, shown.current) < 20000), says = on ? "Connected to the server" : `The server last answered at ${hour(new Date(heard.at))}`;
  return <span class={"wire " + (on ? "" : "bad")} role="status" title={says}><span class={"dot " + (on ? "good" : "bad")} aria-hidden="true" />{on ? <span class="unseen">{says}</span> : <span>{says}</span>}</span>;
}

/** Whether this is a phone, or a window as narrow as one. */
function useSmall() {
  const m = matchMedia("(max-width: 760px)"), [small, set] = useState(m.matches);
  useEffect(() => { const f = () => set(m.matches); m.addEventListener("change", f); return () => m.removeEventListener("change", f); }, []);
  return small;
}

/** Whether there is more of a long page above and below. */
function useFar() {
  const [far, set] = useState({ up: false, down: false });
  useEffect(() => {
    const f = () => { const up = scrollY > 300, down = document.documentElement.scrollHeight - innerHeight - scrollY > 300; set(o => o.up === up && o.down === down ? o : { up, down }); };
    const size = new ResizeObserver(f); size.observe(document.body); addEventListener("scroll", f, { passive: true }); f();
    return () => { size.disconnect(); removeEventListener("scroll", f); };
  }, []);
  return far;
}

function App() {
  const [me, set] = useState<T.Me>();
  const [error, fail] = useState<Error>(), [key, hold] = useState(/^#keep=([0-9a-f]{32})$/.exec(location.hash)?.[1] ?? "");
  const load = () => call<T.Me>("GET", "/auth").then(m => { set(m); fail(undefined); learn().then(() => m.user && begin()); }, fail);
  useEffect(() => { onLeft(load); load(); }, []);
  useEffect(() => { if (error && !me) { const t = setTimeout(load, 3000); return () => clearTimeout(t); } }, [error]);
  if (key) return <Keep k={key} close={() => { history.replaceState(null, "", "/"); hold(""); }} />;
  if (!me) return <div class="sign">{error && <Wrong error={error} />}</div>;
  const screen = /^\/screen\/([^/]+)$/.exec(location.pathname)?.[1]; // a machine's picture has a window of its own
  if (me.user && screen) return <Screen id={decodeURIComponent(screen)} />;
  if (me.user && location.pathname === "/log") return <LogWindow me={me} />;
  const line = /^\/terminal(?:\/([^/]+))?\/?$/.exec(location.pathname);
  if (me.user && line) return <TerminalWindow me={me} box={line[1] && decodeURIComponent(line[1])} />;
  return me.user ? <Frame me={me} reload={load} /> : <Sign me={me} done={m => { set(m); learn().then(begin); }} />;
}

everywhere(options);
// The words beside switches come from the style sheet.
document.documentElement.style.setProperty("--on", JSON.stringify(word("ON"))); document.documentElement.style.setProperty("--off", JSON.stringify(word("OFF")));
render(<App />, document.body);
