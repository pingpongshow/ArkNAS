// The graphics card that a program of the list is set up for: when it's installed, and later.
import { useGet } from "./api";
import type * as T from "./types";
import { Field, Link, Note, Select } from "./ui";
import { word } from "./words";

export const makers: Record<string, string> = { nvidia: "NVIDIA", amd: "AMD", intel: "Intel" };

/** What the list says about cards, for something that was made from it. */
export const useCards = (from?: string) => useGet<T.AppstoreGPUChoice>(from ? "/docker/gpus?from=" + encodeURIComponent(from) : null).data;

/** set also gets the image that belongs to the choice, for a single container. */
export function GpuPick({ of: c, now, set }: { of?: T.AppstoreGPUChoice; now?: T.DockerGPU; set: (g: T.DockerGPU, image?: string) => void }) {
  if (!c?.options.length) return now && now.card !== "none" ? <p class="field"><span>Graphics card</span><span class="soft">{makers[now.card]}. The list that it's from isn't here now, so this can't be changed.</span></p> : null;
  const one = c.options.find(o => o.card === now?.card), images = Object.entries(one?.containers ?? {}).filter(([, p]) => p.image);
  const take = (card: string) => {
    const o = c.options.find(q => q.card === card);
    if (!o) return set({ card: "none" }, c.image);
    const { note: _, have: __, ready: ___, ...gpu } = o;
    set(gpu, o.image ?? c.image);
  };
  const of = [...(now ? [] : [["", "As it's set up now"] as [string, string]]), ...c.options.map((o): [string, string] => [o.card, o.ready ? makers[o.card]! : o.have ? word(`${makers[o.card]} (not ready)`) : word(`${makers[o.card]} (not in this server)`)]), ...(c.needs && now?.card !== "none" ? [] : [["none", "None, only the processor"] as [string, string]])];
  return <><Field label="Graphics card" help={one?.note}><Select value={now?.card ?? ""} set={take} of={of} /></Field>
    {images.length > 0 && <p class="small soft">{images.map(([n, p]) => <span key={n}>{n}: <span class="mono">{p.image}</span> </span>)}</p>}
    {one && !one.have && <Note kind="warn">{c.needs ? `It needs a card from ${makers[one.card]}, and this server has none.` : `This server has no card from ${makers[one.card]}.`}</Note>}
    {one?.have && !one.ready && <Note kind="warn">{one.card === "nvidia" ? <>The card is there, but its driver doesn't run. <Link to="/plugins/get">Install the NVIDIA plugin first</Link></> : "The card is there, but the server can't use it now. A virtual machine may have it."}</Note>}</>;
}
