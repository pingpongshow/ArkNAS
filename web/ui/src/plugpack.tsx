// Packages that are made and signed for ArkNAS: their state, their versions and how they get here.
import { useState } from "preact/hooks";
import { bytes, call, sentence, useGet } from "./api";
import type * as T from "./types";
import { upload } from "./send";
import { Card, Check, Choice, Field, Note, Select, Sure, Tag, useDo, Wrong } from "./ui";
import { word } from "./words";

export type Pack = "nvidia" | "tailscale" | "intel" | "amd";
const at = {
  nvidia: {
    see: "/packages/nvidia", fetch: () => call<T.ExtraView>("POST", "/packages/nvidia/fetch"), look: () => call<T.ExtraView>("POST", "/packages/nvidia/look"),
    choose: (x: T.PackageChoice) => call<T.ExtraView>("PUT", "/packages/nvidia", x), remove: () => call<T.ExtraView>("DELETE", "/packages/nvidia"),
  },
  tailscale: {
    see: "/packages/tailscale", fetch: () => call<T.ExtraView>("POST", "/packages/tailscale/fetch"), look: () => call<T.ExtraView>("POST", "/packages/tailscale/look"),
    choose: (x: T.PackageChoice) => call<T.ExtraView>("PUT", "/packages/tailscale", x), remove: () => call<T.ExtraView>("DELETE", "/packages/tailscale"),
  },
  intel: {
    see: "/packages/intel", fetch: () => call<T.ExtraView>("POST", "/packages/intel/fetch"), look: () => call<T.ExtraView>("POST", "/packages/intel/look"),
    choose: (x: T.PackageChoice) => call<T.ExtraView>("PUT", "/packages/intel", x), remove: () => call<T.ExtraView>("DELETE", "/packages/intel"),
  },
  amd: {
    see: "/packages/amd", fetch: () => call<T.ExtraView>("POST", "/packages/amd/fetch"), look: () => call<T.ExtraView>("POST", "/packages/amd/look"),
    choose: (x: T.PackageChoice) => call<T.ExtraView>("PUT", "/packages/amd", x), remove: () => call<T.ExtraView>("DELETE", "/packages/amd"),
  },
};

/** What can be installed with one click, and where its page is. */
export const packs: { id: Pack; icon: string; title: string; about: string; to: string; own?: string }[] = [
  { id: "nvidia", icon: "card", title: "Nvidia driver", about: "The driver by which containers use a card from Nvidia: for videos, AI and games.", to: "/plugins/nvidia" },
  { id: "intel", icon: "chip", title: "Intel graphics", about: "Which videos the graphics unit can convert, its settings, and intel_gpu_top. The driver itself is built in.", to: "/plugins/intel" },
  { id: "amd", icon: "chip", title: "AMD graphics", about: "Which videos the graphics card can convert, its settings, and radeontop. The driver itself is built in.", to: "/plugins/amd" },
  { id: "tailscale", icon: "mesh", title: "Tailscale", about: "Reaches this server and single containers from anywhere, also if your router can't be changed.", to: "/plugins/tailscale", own: "/settings/tailscale" },
];

/** A package, and what can be done with it. */
export function usePack(of: Pack, seen: (v: T.ExtraView) => void = () => {}) {
  const g = useGet<T.ExtraView>(at[of].see, 5), d = useDo(), [far, tell] = useState(0);
  const act = (f: () => Promise<T.ExtraView>) => d.go(async () => { const v = await f(); g.set(v); seen(v); });
  return { v: g.data, error: d.error ?? g.error, busy: d.busy, far, fetch: () => act(at[of].fetch), look: () => act(at[of].look), choose: (version: string, auto: boolean) => act(() => at[of].choose({ version, auto })),
    remove: async () => { const v = await at[of].remove(); g.set(v); seen(v); }, send: (f: File) => act(async () => { tell(0); return await upload(at[of].see, f, tell) as T.ExtraView; }) };
}
export type Held = ReturnType<typeof usePack>;

const states: Record<string, [string, string]> = { none: ["", "not installed"], held: ["warn", "left out in safe mode"], waiting: ["warn", word("waiting")], working: ["warn", "being installed"], loaded: ["good", "in use"], other: ["bad", "for another version"], failed: ["bad", "doesn't work"] };
export const PackState = ({ v }: { v: T.ExtraView }) => <Tag kind={states[v.state]?.[0]}>{states[v.state]?.[1] ?? v.state}</Tag>;

/** What isn't as it should be, with what helps. */
export function PackNotes({ v, next }: { v: T.ExtraView; next: string }) {
  return <>{v.why && <Note kind={v.state === "failed" || v.state === "other" ? "bad" : v.state === "loaded" ? "" : "warn"}>{sentence(v.why)}</Note>}
    {v.package && v.loaded && v.loaded !== v.package.version && <Note>Version {v.loaded} is still in use. {next}</Note>}
    {!!v.nouveau?.length && <Note kind="warn">The free driver nouveau has {v.nouveau.join(", ")}, so this driver can't use it. Restart the server: nouveau isn't loaded then.</Note>}
    {v.ahead && <Note kind={v.ahead.state === "failed" ? "warn" : ""}>{v.ahead.state === "ready" ? "The package for the system update is here already. It's used after the restart." : v.ahead.state === "working" ? "The package for the system update is being fetched. Wait with the restart." : <>A system update is ready, but the package for it isn't: {v.ahead.why}. Wait with the restart if you need it.</>}</Note>}</>;
}

/** Getting it from the address for updates, or from a file. */
export function PackGet({ p, first }: { p: Held; first: string }) {
  const v = p.v!;
  return <><div class="row">{v.from && <button type="button" class="main" disabled={p.busy || v.state === "working"} onClick={p.fetch}>{v.newer ? `Get ${v.newer}` : v.package ? "Get it anew" : first}</button>}
    <label class={"button" + (p.busy ? " off" : "")}>From a file …<input type="file" class="unseen" accept=".pkg" disabled={p.busy} onChange={e => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ""; if (f) p.send(f); }} /></label></div>
    {p.busy && <p class="soft" role="status">{p.far > 0 && p.far < 100 ? `${Math.round(p.far)} percent was sent …` : "This takes a moment …"}</p>}
    {!v.from && !v.package && <p class="small soft">No address for updates is set, so it can only come from a file.</p>}</>;
}

/** Which version is used, in words. Only what fits is offered, the others on request. */
export function PackVersion({ p, change, usual, all }: { p: Held; change: boolean; usual: string; all?: string }) {
  const v = p.v!, kind = v.choice === "" || v.choice === "newest" ? v.choice : "stay", fits = v.offers.filter(o => o.fits), list = fits;
  const now = v.package?.version ?? fits[0]?.version ?? "", series = [...new Set(fits.filter(o => /^\d{3}\./.test(o.version)).map(o => o.version.split(".")[0]!))];
  return <Card title="Version" icon="arrive"><div class="stack"><fieldset disabled={!change || p.busy} class="stack">
    <Choice label="Which one" value={kind} set={k => p.choose(k === "stay" ? now : k, v.auto)} of={[["", v.usual ? `${usual}: ${v.usual}` : usual, all], ["newest", v.newest ? `Newest: ${v.newest}` : "Newest"], ...(now || kind === "stay" ? [["stay", "Stay with one version"] as [string, string]] : [])]} />
    {kind === "stay" && <Field label="Version"><Select value={v.choice} set={x => p.choose(x, v.auto)} of={[...series.map((s): [string, string] => [s, `the newest of ${s}`]), ...list.map((o): [string, string] => [o.version, o.version + (o.size ? ` (${bytes(o.size)})` : "") + (o.fits ? "" : " – doesn't fit")])]} /></Field>}
    <Check on={v.auto} set={auto => p.choose(v.choice, auto)} help="Otherwise you're only told when there is a newer one.">Load newer versions by itself</Check></fieldset>
    <div class="row">{change && v.from && <button type="button" disabled={p.busy} onClick={p.look}>Look for versions</button>}</div>
    {v.offers.length > 0 && <div class="over"><table class="plugstack plugvers"><thead><tr><th>Version</th><th>Kind</th><th class="n">Size</th><th /></tr></thead><tbody>{v.offers.map(o => <tr key={o.version} class={o.fits ? "" : "soft"}><td><strong>{o.version}</strong> {o.version === v.package?.version && <Tag kind="good">installed</Tag>}</td>
      <td>{!o.fits ? <span class="small">{sentence(o.why ?? "it isn't for this computer")}</span> : <>{o.version === v.usual ? "recommended" : o.version === v.newest ? "newest" : o.stable ? "older" : "new features, not recommended yet"}{o.kind && <div class="small soft">{o.kind === "open" ? "open kernel module" : "closed kernel module"}</div>}</>}</td><td class="n">{o.size ? bytes(o.size) : ""}</td>
      <td class="end">{change && o.fits && v.choice !== o.version && (o.version !== v.package?.version || kind !== "stay") && <button type="button" disabled={p.busy} onClick={() => p.choose(o.version, v.auto)}>{o.version === v.package?.version ? "Stay with it" : "Use it"}<span class="unseen">: {o.version}</span></button>}</td></tr>)}</tbody></table></div>}</div></Card>;
}

export function PackRemove({ p, title, children, then }: { p: Held; title: string; children: preact.ComponentChildren; then?: () => void }) {
  const [sure, ask] = useState(false);
  return <><button type="button" class="danger" disabled={p.busy} onClick={() => ask(true)}>Remove …</button>{sure && <Sure title={title} yes="Remove" danger close={() => ask(false)} go={async () => { await p.remove(); then?.(); }}>{children}</Sure>}</>;
}
export const PackWrong = ({ p }: { p: Held }) => <Wrong error={p.error} />;
