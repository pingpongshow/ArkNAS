// Trying ArkNAS on a server that runs Unraid: the bar on every page, and what begins and ends it.
import { useEffect, useState } from "preact/hooks";
import { call, sentence, useGet } from "./api";
import { NextUnraid, Power } from "./power";
import type * as T from "./types";
import { DangerLine } from "./terms";
import { Card, Note, Sure, useDo, Wrong } from "./ui";

/** Tells the bar to look again at once. */
const changed = () => dispatchEvent(new Event("trial"));

const Blocked = () => <ul><li>Adding, replacing or removing disks, and anything else that changes the array or the pools</li><li>Formatting and encrypting</li><li>Virtual machines</li><li>Writing ArkNAS to an internal drive, and restoring a backup of its settings</li></ul>;

export function TrialBar({ me }: { me: T.Me }) {
  const v = useGet<T.TrialView>("/trial", 10), [ask, set] = useState<"" | "end" | "keep">(""), [off, power] = useState(false), x = v.data, may = me.role === "admin";
  useEffect(() => { addEventListener("trial", v.again); return () => removeEventListener("trial", v.again); }, []);
  useEffect(() => { if (x?.work) { const t = setTimeout(v.again, 2000); return () => clearTimeout(t); } }, [x]);
  if (x && !x.on && x.left) return <div class="trying" role="status"><div class="wrap"><span><strong>This computer's drives are left alone.</strong> ArkNAS only reads them{x.but?.length ? `, except for ${x.but.join(", ")}` : ""}. To end that, remove the file <code>leave-drives.txt</code> from the folder <code>setup</code> of the stick and restart.</span></div></div>;
  if (!x?.on) return null;
  const begin = async (what: string) => { await call("POST", "/trial/" + what); v.again(); };
  return <div class="trying" role="status"><div class="wrap">
    {x.work ? <span><strong>{x.work.kind === "trial keep" ? "Moving out of trial mode" : "Ending the trial"}</strong> {sentence(x.work.text || "This has just begun")}</span>
      : x.trial?.ended ? <><span><strong>The trial has ended.</strong> Switch the server off, put in Unraid's stick, and switch it on again.</span>
        {may && <span class="row"><NextUnraid /><button onClick={() => power(true)}>Switch the server off …</button><button onClick={() => set("keep")}>Keep using ArkNAS …</button></span>}</>
      : <><span><strong>Trial mode.</strong> Everything works on your real files. Only what would keep you from going back to Unraid is blocked.</span>
        {may && <span class="row"><button onClick={() => set("keep")}>Keep using ArkNAS …</button><button onClick={() => set("end")}>Back to Unraid …</button></span>}</>}
    {x.error && <Note kind="bad">{sentence(x.error)}</Note>}
  </div>
    {ask === "end" && <Sure title="End the trial and go back to Unraid?" yes="End the trial" close={() => set("")} go={() => begin("end")}>
      <p>Virtual machines are shut down, containers are stopped and Docker is switched off here. Then you can switch the server off and start it with Unraid's stick again.</p>
      <ul><li>Files in shares stay as they are now, with everything that you changed.</li><li>Folders of containers, such as appdata, stay as they are now too. If you updated a container here, update it in Unraid as well.</li>
        {x.images && <li>What containers kept in Docker's own volumes goes back to how it was before the trial, because that is in Unraid's image file, which wasn't changed.</li>}</ul>
    </Sure>}
    {ask === "keep" && <Sure title="Keep using ArkNAS?" yes="Keep using ArkNAS" close={() => set("")} go={() => begin("keep")}>
      <p>Everything stays as you set it up, and nothing is blocked any more. Going back to Unraid stays possible until you change the disks of the array or pools.</p>
      {x.images && <p>Containers get images of their own, which are loaded from the internet. What they kept in Docker's volumes is copied. They're off for that time. Unraid's image file stays where it is.</p>}
    </Sure>}
    {off && <Power what="shutdown" close={() => power(false)} />}
  </div>;
}

/** The choice before anything is taken over. */
export function TrialStart() {
  const v = useGet<T.TrialView>("/trial", 10), d = useDo(), x = v.data;
  useEffect(() => { addEventListener("trial", v.again); return () => removeEventListener("trial", v.again); }, []);
  if (!x) return null;
  if (x.on && !x.trial?.ended) return <Note kind="good"><strong>The trial is on.</strong> Take over what you want to try. When you're finished, choose at the top of any page whether you stay or go back.</Note>;
  return <Card title="Try it first"><div class="stack"><Wrong error={d.error} /><DangerLine first />
    <p>In trial mode, you use ArkNAS with your real disks, shares and containers. Changes of files are real. Only what would keep you from going back to Unraid is blocked:</p><Blocked />
    <p>Containers start from the images that Unraid has loaded already, if they can be read. Unraid's image file isn't changed for that.</p>
    <div class="row"><button class="main" disabled={d.busy} onClick={() => d.go(async () => { await call("POST", "/trial"); v.again(); changed(); })}>{x.on ? "Begin the trial again" : "Start the trial"}</button><span class="soft small">Or go on below without it, if you're sure that you want to stay.</span></div>
  </div></Card>;
}

export const useTrial = () => useGet<T.TrialView>("/trial", 30).data;
