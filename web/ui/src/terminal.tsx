// A command line in a window of its own: the server's, or one of a container.
import { useEffect, useRef, useState } from "preact/hooks";
import type { Terminal as Xterm } from "@xterm/xterm";
import type { FitAddon } from "@xterm/addon-fit";
import { call, Refused, sentence } from "./api";
import { choice, isDark } from "./look";
import type * as T from "./types";
import { Check, Link, Note, Wrong } from "./ui";

/** Opens the window. A second click brings the one that is there to the front. setup is a setup step of a program from a list that somebody does there. */
export const terminal = (box?: string, setup?: { step: number; stack?: boolean }) => {
  const name = "arknas-terminal" + (box ? "-" + box : "") + (setup ? "-setup" : ""), w = open("", name, "popup,width=980,height=640");
  const to = "/terminal" + (box ? "/" + encodeURIComponent(box) : "") + (setup ? `?setup=${setup.step}${setup.stack ? "&stack=1" : ""}` : "");
  if (!w) return void (location.href = to); // windows are blocked
  let at = ""; try { at = w.location.pathname; } catch { /* it went elsewhere */ }
  if (!at.startsWith("/terminal") || setup) w.location.href = to;
  w.focus();
};

export const kept = (k: string, v?: string) => { try { if (v !== undefined) localStorage.setItem(k, v); return localStorage.getItem(k); } catch { return null; } };
const mine = (k: string, v?: string) => { try { if (v === "") sessionStorage.removeItem(k); else if (v !== undefined) sessionStorage.setItem(k, v); return sessionStorage.getItem(k); } catch { return null; } };

const enc = new TextEncoder(), words = new TextDecoder();
// Programs choose from these sixteen. They can all be read on our backgrounds.
const names = ["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white", "brightBlack", "brightRed", "brightGreen", "brightYellow", "brightBlue", "brightMagenta", "brightCyan", "brightWhite"];
const sets = { light: "1c1d1d b3261e 1a6d3b 7a5200 2f52a8 8a2f8a 0b6670 d5d8d7 575c5b c0281f 1c7540 855800 3a62c4 9c3a9c 0b707b ffffff", dark: "2b2f2e ff8a80 7fd49a e8c468 8fb3ff e29be0 74d3d6 d5d8d7 9aa09f ffb3ac a5e6b8 f5dc95 b5ccff f0c0ee a3e6e8 ffffff" };
const colours = () => { const s = getComputedStyle(document.documentElement), c = (k: string) => s.getPropertyValue(k).trim(); return { background: c("--solid-card") || c("--card"), foreground: c("--ink"), cursor: c("--accent"), cursorAccent: c("--solid-card") || c("--card"), selectionBackground: c("--link") + "55", ...Object.fromEntries(sets[isDark(choice()) ? "dark" : "light"].split(" ").map((x, i) => [names[i], "#" + x])) }; };

type State = { is: "opening" | "on" | "away" | "moved" | "ended" | "refused"; why?: string };

export function TerminalWindow({ me, box }: { me: T.Me; box?: string }) {
  const at = useRef<HTMLDivElement>(null), term = useRef<Xterm>(undefined), fit = useRef<FitAddon>(undefined), wire = useRef<WebSocket>(undefined), [state, be] = useState<State>({ is: "opening" }), [run, again] = useState(0), [error, fail] = useState<Error>();
  const [size, resize] = useState(() => Math.min(32, Math.max(8, +(kept("terminal size") ?? 14) || 14))), [read, reader] = useState(() => kept("terminal reader") === "1");
  const key = "terminal " + (box ?? ""), name = box ?? me.server;
  useEffect(() => { document.title = `${name} · Terminal`; }, [name]);

  useEffect(() => {
    let gone = false, timer = 0, tries = 0, shown = 0, quiet = false, watch: ResizeObserver | undefined;
    const send = (kind: number, b: Uint8Array | string) => { const w = wire.current; if (w?.readyState !== 1) return; const d = typeof b === "string" ? enc.encode(b) : b, m = new Uint8Array(d.length + 1); m[0] = kind; m.set(d, 1); w.send(m); };
    const finish = (s: State) => { mine(key, ""); be(s); };
    const connect = (id: string) => {
      const w = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/v1/terminals/${id}`);
      let over = false;
      w.binaryType = "arraybuffer"; wire.current = w;
      w.onopen = () => { tries = 0; shown = 0; be({ is: "on" }); const x = term.current!; send(1, JSON.stringify({ cols: x.cols, rows: x.rows })); x.focus(); };
      w.onmessage = e => {
        const m = new Uint8Array(e.data as ArrayBuffer), b = m.subarray(1), x = term.current!;
        if (m[0] === 0) x.write(b, () => { shown += b.length; if (shown > 32768) { send(2, String(shown)); shown = 0; } });
        // What was shown before may hold questions to the terminal. They were answered then.
        else if (m[0] === 1) { quiet = true; x.reset(); x.write(b, () => { quiet = false; }); }
        else if (m[0] === 2) { over = true; finish({ is: "ended", why: words.decode(b) }); }
        else if (m[0] === 3) { over = true; be({ is: "moved" }); }
      };
      w.onclose = async () => {
        if (gone || over || wire.current !== w) return;
        be({ is: "away" });
        // Is only the connection gone, or also what ran?
        try { await call("GET", "/terminals/" + id); } catch (e) { const c = (e as Refused).status; if (c === 404 || c === 401 || c === 403) return finish({ is: "ended", why: c === 404 ? "it isn't there any more" : "" }); }
        if (!gone) timer = window.setTimeout(() => connect(id), Math.min(8000, 500 * 2 ** tries++));
      };
    };
    (async () => {
      const [{ Terminal }, { FitAddon }] = await Promise.all([import("@xterm/xterm"), import("@xterm/addon-fit")]);
      if (gone || !at.current) return;
      const x = new Terminal({ fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, "DejaVu Sans Mono", "Liberation Mono", monospace', fontSize: size, scrollback: +(kept("terminal lines") ?? 10000) || 10000, cursorBlink: !matchMedia("(prefers-reduced-motion: reduce)").matches, minimumContrastRatio: 4.5, screenReaderMode: read, theme: colours(), macOptionClickForcesSelection: true });
      const f = new FitAddon(); x.loadAddon(f); x.open(at.current); f.fit(); term.current = x; fit.current = f;
      x.onData(d => { if (!quiet) send(0, d); }); x.onBinary(d => { if (!quiet) send(0, Uint8Array.from(d, c => c.charCodeAt(0))); });
      x.onResize(({ cols, rows }) => send(1, JSON.stringify({ cols, rows })));
      x.attachCustomKeyEventHandler(e => {
        // Copying with the usual keys. Without a selection, Ctrl + C stays what it is in a terminal.
        const k = e.key.toLowerCase();
        if (e.ctrlKey && !e.altKey && !e.metaKey && k === "c" && (e.shiftKey || x.hasSelection())) { if (e.type === "keydown") { e.preventDefault(); if (x.hasSelection()) { navigator.clipboard?.writeText(x.getSelection()); x.clearSelection(); } } return false; }
        return !(e.ctrlKey && e.shiftKey && k === "v"); // the browser pastes then
      });
      watch = new ResizeObserver(() => { if (at.current?.clientHeight) f.fit(); }); watch.observe(at.current);
      const old = mine(key);
      if (old) return connect(old);
      try {
        const q = new URLSearchParams(location.search), step = q.get("setup");
        const t = await call<T.TerminalSeen>("POST", box && step ? `/docker/apps/${encodeURIComponent(box)}/setup/${+step}${q.get("stack") ? "?stack=1" : ""}` : box ? `/docker/apps/${encodeURIComponent(box)}/terminal` : "/terminals", { cols: x.cols, rows: x.rows });
        if (gone) return;
        mine(key, t.id); connect(t.id);
      } catch (e) { fail(e as Error); be({ is: "refused" }); }
    })().catch(e => { fail(e); be({ is: "refused" }); });
    return () => { gone = true; clearTimeout(timer); watch?.disconnect(); const w = wire.current; wire.current = undefined; w?.close(); term.current?.dispose(); term.current = undefined; };
  }, [run]);

  useEffect(() => { if (term.current) { term.current.options.fontSize = size; fit.current?.fit(); } kept("terminal size", String(size)); }, [size]);
  useEffect(() => { if (term.current) term.current.options.screenReaderMode = read; kept("terminal reader", read ? "1" : "0"); }, [read]);

  const fresh = () => { fail(undefined); be({ is: "opening" }); again(n => n + 1); };
  const end = () => { if (wire.current?.readyState === 1) wire.current.send(new Uint8Array([3])); mine(key, ""); setTimeout(() => close(), 150); };
  return <div class="screen"><header><strong>{name}</strong><span class="soft small">{box ? "Console of a container" : "Terminal, as root"}</span>
    <div class="right"><Check on={read} set={reader}>Screen reader</Check><button type="button" aria-label="Smaller letters" title="Smaller letters" onClick={() => resize(Math.max(8, size - 1))}>A−</button><button type="button" aria-label="Larger letters" title="Larger letters" onClick={() => resize(Math.min(32, size + 1))}>A+</button>
      <button type="button" onClick={() => at.current?.parentElement?.requestFullscreen()}>Full screen</button><button type="button" onClick={end}>Close</button></div></header>
    <Wrong error={error} />
    {state.is === "refused" && <Note>No terminal is open. <button type="button" onClick={fresh}>Try again</button>{!me.terminal && <> Terminals can be switched on under <Link to="/settings/access">Management access</Link>.</>}</Note>}
    {state.is === "away" && <Note kind="warn">The connection is gone. What runs goes on, and this window tries to come back …</Note>}
    {state.is === "moved" && <Note>Another window shows this terminal now. <button type="button" onClick={fresh}>Show it here</button></Note>}
    {state.is === "ended" && <Note>{state.why ? `It has ended: ${sentence(state.why)}` : "It has ended."} <button type="button" onClick={fresh}>Open a new one</button> <button type="button" onClick={() => close()}>Close</button></Note>}
    <div class="term" ref={at} /></div>;
}
