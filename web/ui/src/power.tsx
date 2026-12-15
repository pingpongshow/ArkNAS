import { useEffect, useState } from "preact/hooks";
import { call, useGet } from "./api";
import { Going } from "./going";
import { Dialog, useDo, Wrong } from "./ui";
import type * as T from "./types";

/** Waits until the server is back. */
export function Restarting() {
  const [back, up] = useState(false);
  useEffect(() => {
    let was = false;
    const t = setInterval(async () => {
      try { await fetch("/api/v1/auth", { signal: AbortSignal.timeout(2500) }).then(r => { if (!r.ok) throw 0; }); if (was) up(true); } catch { was = true; }
    }, 3000);
    return () => clearInterval(t);
  }, []);
  useEffect(() => { if (back) location.reload(); }, [back]);
  return <Dialog title="The server is restarting" close={() => {}}><p>Storage is stopped first. This page comes back by itself in a few minutes.</p></Dialog>;
}

/** Offers a restart with Unraid's stick, if both sticks are plugged in and the computer can do that. */
export function NextUnraid() {
  const v = useGet<T.TakeoverNext>("/takeover/next", 10).data, [ask, set] = useState(false);
  if (!v?.stick) return null;
  if (!v.can) return <p class="small soft">Unraid's stick is plugged in, but a restart from here can't choose it: {v.why}.</p>;
  return <><div><button class="main" onClick={() => set(true)}>Restart with Unraid …</button></div>{ask && <Power what="unraid" close={() => set(false)} />}</>;
}

/** Restarting and switching off. */
export function Power({ what, close }: { what: "restart" | "shutdown" | "safe" | "unraid"; close: () => void }) {
  const d = useDo(), off = what === "shutdown", safe = what === "safe", back = what === "unraid";
  const [gone, go] = useState(false);
  if (gone && back) return <Dialog title="The server is restarting with Unraid" close={() => {}}><p>Storage is stopped first. In a few minutes, open Unraid's own page. This page doesn't come back.</p></Dialog>;
  if (gone && !off) return <Restarting />;
  if (gone) return <Dialog title="The server is switching off" close={() => {}}><p>Storage is stopped first, which may take a minute. You can close this page.</p></Dialog>;
  return <Dialog title={off ? "Switch the server off?" : safe ? "Restart in safe mode?" : back ? "Restart with Unraid?" : "Restart the server?"} close={close} submit={() => d.go(async () => { if (back) await call("POST", "/takeover/next"); await (off ? call("POST", "/system/shutdown") : call("POST", "/system/restart", safe ? { safe } : undefined)); go(true); })}>
    <Wrong error={d.error} />
    <Going />
    <p>Shares can't be used {off ? "until someone switches the server on again. You can't do that from this page." : "for a few minutes."}</p>
    {back && <p>Starts once from the Unraid stick. Remove the ArkNAS stick to stay on Unraid.</p>}
    {safe && <p>The next start is without plugins, packages, scripts, containers and VMs, once.</p>}
    <footer><button type="button" onClick={close}>Cancel</button><button class={off ? "danger" : "main"} disabled={d.busy}>{off ? "Switch off" : "Restart"}</button></footer>
  </Dialog>;
}
