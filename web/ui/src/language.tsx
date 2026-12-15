// The language of the pages: for the whole server, and for whoever looks at them.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { choice, common, save } from "./look";
import { languages } from "./words";
import { Card, Link, Meter, useDo, Wrong } from "./ui";

export function Language({ me }: Page) {
  const [c, set] = useState(choice()), d = useDo(), admin = me.role === "admin", all = c.everybody?.language || "en";
  const put = (f: () => Promise<unknown>) => d.go(async () => { try { await f(); } finally { set(choice()); } });
  const one = (group: string, on: boolean, label: string, f: () => Promise<unknown>) => <input type="radio" name={group} checked={on} disabled={d.busy} aria-label={label} onChange={() => put(f)} />;
  const mine = (l: string) => () => save({ ...choice(), language: l || undefined }), name = (l: string) => languages.find(x => x[0] === l)?.[1] ?? l;
  return <><Wrong error={d.error} /><Card flat><div class="over"><table class="tongues"><thead><tr><th>Language</th><th class="other">In English</th><th>Translated</th><th class="c">For me</th>{admin && <th class="c">For the whole server</th>}</tr></thead><tbody>
    <tr><td>As the server <span class="soft">({name(all)})</span></td><td class="other" /><td /><td class="c">{one("mine", !c.language, "For me: as the server", mine(""))}</td>{admin && <td />}</tr>
    {languages.map(([l, own, english, done]) => <tr key={l}><td><strong lang={l}>{own}</strong><small>{english}</small></td><td class="other">{english}</td><td><div class="gauge"><span class="num small">{done}%</span><Meter part={done} label={`How much of ${english} is translated`} /></div></td>
      <td class="c">{one("mine", c.language === l, `For me: ${own}`, mine(l))}</td>{admin && <td class="c">{one("all", all === l, `For the whole server: ${own}`, () => common({ language: l }))}</td>}</tr>)}</tbody></table></div></Card>
    <p>A click shows the language at once. Your own choice is kept with your account, so you find it on each device.{admin && " The one for the whole server is also for the page to sign in, and for everybody who hasn't chosen one."}</p>
    <p>Dates and numbers are written as it's usual in the language. <Link to="/settings/look">On the page Display</Link>, you can choose something else.</p>
    <p class="small soft">Notifications use the server's language. Guides, logs and the console are in English.</p>
    <p class="small soft">New languages come with updates. Each is a single translation file; contributions are welcome.</p></>;
}
