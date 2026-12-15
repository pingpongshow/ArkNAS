// A small curve of the last minutes. The pages under "Tools" share it.
import { hour } from "./api";

export interface Point { time: string; value: number }

/** One or two lines over time. Without a highest value the curve fills its height. */
export function Curve({ of, second, most, label, tall }: { of: Point[]; second?: Point[]; most?: number; label: string; tall?: boolean }) {
  const all = [...of, ...(second ?? [])], first = Math.min(...all.map(p => +new Date(p.time))), last = Math.max(...all.map(p => +new Date(p.time))), top = most ?? Math.max(1, ...all.map(p => p.value)) * 1.08;
  const at = (p: Point) => `${((+new Date(p.time) - first) / Math.max(1, last - first) * 300).toFixed(1)} ${(100 - Math.min(1, p.value / top) * 96).toFixed(1)}`, line = (l: Point[]) => l.map((p, i) => (i ? "L" : "M") + at(p)).join("");
  return <figure class={"curve" + (tall ? " tall" : "")}><svg viewBox="0 0 300 100" preserveAspectRatio="none" role="img" aria-label={label}>{of.length > 1 && <><path class="under" d={`${line(of)}L300 100L0 100Z`} /><path d={line(of)} />{second && <path class="second" d={line(second)} />}</>}</svg>
    {tall && of.length > 1 && <figcaption class="small soft num"><span>{hour(new Date(first))}</span><span>{hour(new Date(last))}</span></figcaption>}</figure>;
}
