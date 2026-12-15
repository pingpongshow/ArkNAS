// What the pages about hardware, devices, drivers and graphics cards share.
import { number } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { word } from "./words";

export const kinds: [string, string, string][] = [["graphics", "card", word("Graphics and sound")], ["network", "tree", word("Network")], ["drives", "disks", word("Controllers for drives")], ["usb", "link", "USB"], ["board", "board", word("Parts of the board")]];

const generation: [number, string][] = [[2.5, "1"], [5, "2"], [8, "3"], [16, "4"], [32, "5"], [64, "6"]];
/** Such as "PCIe 4 with 16 lanes". */
export const pcie = (gt: number, width: number) => { const g = generation.find(x => x[0] === gt)?.[1] ?? "?"; return width === 1 ? word(`PCIe ${g} with 1 lane`) : word(`PCIe ${g} with ${width} lanes`); };
export const speed = (mbit: number) => mbit >= 1000 ? `${number(mbit / 1000, mbit % 1000 ? 1 : 0)} Gbit/s` : `${number(mbit, mbit % 1 ? 1 : 0)} Mbit/s`;

/** What slows a card down, as a sentence. A card that rests and is slow for that reason isn't meant. */
export function slowLink(l?: T.GearLink): string {
  if (!l?.slow) return "";
  return l.slow === "seat" ? word(`Only ${l.width} of ${Math.min(l.most_width, l.slot_width ?? l.most_width)} lanes are in use. Often the card doesn't sit firmly, or another slot takes some of them.`) : word(`Its slot can do ${pcie(Math.min(l.slot_speed ?? 0, l.most_speed), Math.min(l.slot_width ?? 0, l.most_width))}, and the card could use ${pcie(l.most_speed, l.most_width)}.`);
}
export const slowNet = (n: T.GearNet) => n.slow === "cable" ? word(`It could do ${speed(n.other_most_mbit ? Math.min(n.other_most_mbit, n.most_mbit ?? 0) : n.most_mbit ?? 0)}. Mostly the cable is the reason.`) : n.slow === "other" ? word(`The card could do ${speed(n.most_mbit ?? 0)}, but what is at the other end of the cable can't.`) : "";

/** Long names of makers, as people know them. */
export function known(name: string): string {
  const inside = /\[([^\]]{3,})\]\s*(?:\(rev .*)?$/.exec(name)?.[1], maker = /nvidia/i.test(name) ? "Nvidia" : /advanced micro devices|\bAMD\b/i.test(name) ? "AMD" : /intel/i.test(name) ? "Intel" : /realtek/i.test(name) ? "Realtek" : /broadcom|lsi/i.test(name) ? "Broadcom" : /samsung/i.test(name) ? "Samsung" : /asmedia/i.test(name) ? "ASMedia" : "";
  if (inside && !/^AMD\/ATI$|mode$/i.test(inside)) return maker && !inside.startsWith(maker) ? `${maker} ${inside}` : inside;
  return name.replace(/\s*\[[^\]]*\]|\s*\(rev [^)]*\)/g, "").replace(/\b(Co\., Ltd\b\.?|(Corporation|Corp|Inc|Ltd|Technology|Semiconductor|Electronics)\b\.?,?)/g, "").replace("Broadcom / LSI", "Broadcom").replace(/\s{2,}/g, " ").trim() || name;
}
export const Kind = ({ of, size = 26 }: { of: string; size?: number }) => <span class="app plain gearIcon"><Icon name={kinds.find(k => k[0] === of)?.[1] ?? "chip"} size={size} /></span>;
/** Where a drive sits: its bay, if somebody drew the case. */
export function bayOf(v: T.BayView | undefined, id?: string): string {
  for (const r of v && id ? v.racks : []) { const i = r.drives.indexOf(id!); if (i >= 0) return `${r.name ? r.name + ", " : ""}${word(`bay ${i + 1}`)}`; }
  return "";
}
