// A page stays open for days. After an update of ArkNAS, it would go on with the former version.
import { useEffect, useState } from "preact/hooks";
import { heard } from "./api";
import { onMove } from "./ui";

const name = (text: string) => /\/lasting\/main-[0-9a-f]+\.js/.exec(text)?.[0];
const mine = name([...document.scripts].map(s => s.src).join(" "));

/** Whether somebody has typed or chosen anything on this page. That mustn't get lost. */
let touched = false;
for (const e of ["input", "change", "drop"]) addEventListener(e, () => { touched = true; }, true);
addEventListener("popstate", () => { touched = false; });
const free = () => !touched && !document.querySelector("dialog[open], .savebar.on") && !location.pathname.startsWith("/tools/files");

/** Looks for a newer version of the pages after the server was away, when the page is seen again, and once an hour. It's loaded at once if nothing can get lost, and otherwise with the next page or by the button. */
export function NewerBar() {
  const [there, set] = useState(false);
  useEffect(() => {
    let over = false, last = Date.now();
    const look = async () => {
      if (document.hidden || !heard.ok || !mine) return;
      last = Date.now();
      const now = await fetch("/", { cache: "no-store" }).then(r => r.ok ? r.text() : "", () => "").then(name);
      if (over || !now || now === mine) return;
      onMove(path => location.assign(path));
      if (free()) location.reload(); else set(true);
    };
    const seen = () => { if (Date.now() - last > 60000) look(); }, t = setInterval(() => { if (Date.now() - last > 3600000) look(); }, 60000);
    addEventListener("heard", look); document.addEventListener("visibilitychange", seen);
    return () => { over = true; clearInterval(t); removeEventListener("heard", look); document.removeEventListener("visibilitychange", seen); };
  }, []);
  return there ? <div class="trying" role="status"><div class="wrap"><span>ArkNAS was updated. This page is still from the version before.</span><span class="row"><button type="button" onClick={() => location.reload()}>Reload the page</button></span></div></div> : null;
}
