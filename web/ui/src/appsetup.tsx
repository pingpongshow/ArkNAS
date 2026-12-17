// What a program from a list does after it's installed: its setup steps, and what the person
// does in its console.
import { useGet } from "./api";
import { at, Copy, Lines } from "./dockerparts";
import { Icon } from "./icons";
import { terminal } from "./terminal";
import type * as T from "./types";
import { Note } from "./ui";

const marks: Record<string, [string, string]> = { waiting: ["dots", "Waits"], running: ["arrow", "Working …"], done: ["check", "Done"], earlier: ["check", "Done earlier"], failed: ["alert", "Didn't work"], yours: ["dots", "To do"] };

/** Shown only if it has steps or something to do in the console. boxes are the containers whose console can be opened. */
export function SetupNote({ name, stack, boxes, me }: { name: string; stack?: boolean; boxes: string[]; me: T.Me }) {
  const v = useGet<T.SetupSeen>(at(name, "/setup" + (stack ? "?stack=1" : "")), 3), x = v.data;
  if (!x || !x.steps.length && !x.finish && !x.values.length) return null;
  const failed = x.steps.find(s => s.state === "failed");
  return <>
    {x.values.length > 0 && <Note><p><strong>Made up for it</strong></p>{x.values.map(v => <div key={v.name || v.title} class="row tight"><span>{v.title}</span><span class="mono">{v.value}</span><Copy text={v.value} /></div>)}</Note>}
    {x.steps.length > 0 && <Note kind={failed ? "bad" : ""}><p><strong>Setup</strong></p><ol class="did">{x.steps.map((s, i) => { const [icon, say] = marks[s.state] ?? ["dots", s.state]; return <li key={i} class={s.state === "done" || s.state === "earlier" ? "good" : s.state === "running" ? "now" : ""}><Icon name={icon} size={17} thick={2.4} />{s.title} <span class="small soft">{say}</span>
        {s.interactive && me.terminal && <> <button type="button" class="small" onClick={() => terminal(name, { step: i, stack })}><Icon name="script" size={15} /> {s.state === "yours" ? "Do it" : "Again"}</button></>}</li>; })}</ol>
      {x.steps.some(s => s.interactive && s.state === "yours") && <p class="small soft">{me.terminal ? "It's stopped while that runs, and starts afterwards." : "Steps at a command line need the terminal, which is off in the server's settings."}</p>}
      {failed && <p>{failed.error}</p>}
      {x.steps.filter(s => s.output).map((s, i) => <details key={i} open={s.state === "failed"}><summary>{s.title}</summary><Lines text={s.output!} /></details>)}</Note>}
    {x.finish && <Note><p><strong>To finish, in its console</strong></p><p style={{ whiteSpace: "pre-line" }}>{x.finish}</p>
      {me.terminal && <div class="row">{boxes.map(b => <button key={b} type="button" onClick={() => terminal(b)}><Icon name="script" size={17} /> {boxes.length > 1 ? `Console of ${b}` : "Open its console"}</button>)}</div>}</Note>}
  </>;
}
