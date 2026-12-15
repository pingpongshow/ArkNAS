// What the pages of Apps have in common.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { useGet } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";

/** A program's picture. The server loads it from a free collection. Without one, it's the first letter. */
const tint = (s: string) => [...s].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 360, 7);
export const Sign = ({ id, title, big }: { id: string; title: string; big?: boolean }) => {
  const [bad, set] = useState(false);
  return bad ? <span class={"sign-of" + (big ? " big" : "")} aria-hidden="true" style={{ "--tint": tint(id) }}>{title.slice(0, 1).toUpperCase()}</span> : <img class={"sign-of" + (big ? " big" : "")} alt="" loading="lazy" src={`/api/v1/docker/store/${encodeURIComponent(id)}/logo`} onError={() => set(true)} />;
};

/** What somebody should look at. Other pages say with the event that something was settled. */
export function useAttention(on: boolean, seconds = 60) {
  const g = useGet<T.Wrong[]>(on ? "/docker/attention" : null, seconds);
  useEffect(() => { addEventListener("attention", g.again); return () => removeEventListener("attention", g.again); }, [g.again]);
  return g;
}
export const settled = () => dispatchEvent(new Event("attention"));

export const Head = ({ title, icon, children }: { title: string; icon: string; children?: ComponentChildren }) => <div class="head"><h1><Icon name={icon} />{title}</h1>{children && <div class="right">{children}</div>}</div>;
