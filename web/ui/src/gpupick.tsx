// The graphics card that a program of the list is set up for: when it's installed, and later.
import { useGet } from "./api";
import type * as T from "./types";
import { Field, Link, Note, Select } from "./ui";
import { word } from "./words";

export const makers: Record<string, string> = { nvidia: "NVIDIA", amd: "AMD", intel: "Intel" };

const bare = (image: string) => image.replace(/@.*$/, "").replace(/:[^:/]*$/, "");
/** What the lists say about cards, for something that was made from them, or that has an image that they know. */
export const useCards = (from?: string, image?: string) => useGet<T.AppstoreGPUChoice>(from || image ? `/docker/gpus?from=${encodeURIComponent(from ?? "")}&image=${encodeURIComponent(bare(image ?? ""))}` : null).data;

/** set also gets the image that belongs to the choice, for a single container with this image now. */
export function GpuPick({ of: c, now, image, set }: { of?: T.AppstoreGPUChoice; now?: T.DockerGPU; image?: string; set: (g: T.DockerGPU, image?: string) => void }) {
  if (!c) return null;
  if (!c.options.length) return now && now.card !== "none" ? <Field label="Graphics card" help="The lists say nothing about its image now, so only this can be chosen."><Select value={now.card} set={card => { if (card === "none") set({ card }); }} of={[[now.card, makers[now.card]!], ["none", "None, only the processor"]]} /></Field> : null;
  const one = c.options.find(o => o.card === now?.card), images = Object.entries(one?.containers ?? {}).filter(([, p]) => p.image);
  // A version that somebody chose stays, unless it's the image for another card.
  const usual = c.options.some(o => o.image) && (!image || c.options.some(o => o.image === image)) ? c.image : undefined;
  const take = (card: string) => {
    const o = c.options.find(q => q.card === card);
    if (!o) return card ? set({ card: "none" }, usual) : undefined;
    const { note: _, have: __, ready: ___, ...gpu } = o;
    set(gpu, o.image ?? usual);
  };
  const of = [...(now ? [] : [["", "As it's set up now"] as [string, string]]), ...c.options.map((o): [string, string] => [o.card, o.ready ? makers[o.card]! : o.have ? word(`${makers[o.card]} (not ready)`) : word(`${makers[o.card]} (not in this server)`)]), ...(c.needs && now?.card !== "none" ? [] : [["none", "None, only the processor"] as [string, string]])];
  return <><Field label="Graphics card" help={one?.note}><Select value={now?.card ?? ""} set={take} of={of} /></Field>
    {images.length > 0 && <p class="small soft">{images.map(([n, p]) => <span key={n}>{n}: <span class="mono">{p.image}</span> </span>)}</p>}
    {one && !one.have && <Note kind="warn">{c.needs ? `It needs a card from ${makers[one.card]}, and this server has none.` : `This server has no card from ${makers[one.card]}.`}</Note>}
    {one?.have && !one.ready && <Note kind="warn">{one.card === "nvidia" ? <>The card is there, but its driver doesn't run. <Link to="/plugins/get">Install the NVIDIA plugin first</Link></> : "The card is there, but the server can't use it now. A virtual machine may have it."}</Note>}</>;
}
