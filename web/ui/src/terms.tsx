// "Terms and warnings": what can happen to one's data, the licence, and what nobody promises.
import type { Page } from "./main";
import { useState } from "preact/hooks";
import { call, useGet, when } from "./api";
import { Icon } from "./icons";
import type * as T from "./types";
import { Card, Link, Note, useDo, Wrong } from "./ui";

/** The number of the text below. It grows only when the text changes in what it says, here and in internal/manage/terms.go. */
export const termsText = 2;

/** The part that everybody has to read before a server is set up. */
export const Danger = () => <section class="danger-box"><h2><Icon name="alert" size={30} thick={2} />You can lose all your data</h2>
  <p><strong>ArkNAS works directly on your drives. A mistake, a fault in ArkNAS, a broken drive or a power cut can destroy everything on them, for good.</strong></p>
  <p><strong class="loud">Keep backups. Always.</strong> Keep at least one copy of everything that matters on another device, better in another place. Check from time to time that you can get files back from it.</p>
  <p><strong>Parity, mirrors and snapshots are NOT backups.</strong> They help when a drive fails. They don't help against deleted or overwritten files, malware, fire, theft, or faults in software.</p>
  <p><strong>Encrypted storage can only be opened with its passphrase or key.</strong> If you lose them, your files are gone for good. Nobody can recover them, not even the creators of ArkNAS.</p>
  <p><strong>If you have no backup, don't install ArkNAS on drives with files that you can't lose.</strong></p></section>;

/** The same in one line, where drives are formatted or written to for the first time. */
export const DangerLine = ({ first }: { first?: boolean }) => <p class="danger-line"><Icon name="alert" size={18} thick={2} /><span><strong>{first ? "From here on, ArkNAS writes to your real drives." : "This can't be undone."}</strong> Make sure that you have a <Link to="/backup">backup</Link> of everything that matters.</span></p>;

export const Understood = ({ on, set }: { on: boolean; set: (b: boolean) => void }) => <label class="check x understood"><input type="checkbox" checked={on} required onChange={e => set(e.currentTarget.checked)} /><span>I understand that I can lose data, and that I need my own backups.</span></label>;

/** All of it, below the red part. */
export const TermsText = () => <>
  <Card title="Use it at your own risk" icon="shield"><ul>
    <li>ArkNAS is provided <strong>"as is", without any warranty or guarantee of any kind</strong>, whether stated or implied. That includes that it works, is free of faults, fits a purpose, or keeps your data safe.</li>
    <li><strong>The creators of ArkNAS and everyone who contributes to it are not responsible</strong> for lost or damaged data, damaged hardware, lost income, lost time, or any other damage that comes from using ArkNAS or from not being able to use it, as far as the law allows.</li>
    <li><strong>You alone decide</strong> what you install, change, format and erase, and whether your hardware is fit for it. Settings for fans, power, graphics cards and processors can damage hardware.</li>
    <li><strong>Reaching the server from the internet is at your own risk.</strong> Whoever opens ports in the router, or doesn't install updates, makes it easier to break in.</li>
    <li>Nobody owes you support, updates or repairs of faults.</li></ul>
    <p>Some countries don't allow all of these exclusions. There, they count as far as the law allows.</p></Card>
  <Card title="Licence" icon="book"><p>ArkNAS is free and open source, under the <strong>GNU Affero General Public License, version 3 or later</strong>. You may use, study, change and share it. If you pass on a changed version, or let others use it over a network, you have to offer its source under the same licence.</p><p>Parts made by others have licences of their own. If this page and the licence differ, the licence counts.</p></Card>
  <Card title="Programs of others" icon="box"><p>Apps, plugins, drivers and containers that you add come from others, with terms of their own. The creators of ArkNAS don't check them and aren't responsible for them.</p></Card>
  <Card title="Your privacy" icon="blind"><p>ArkNAS has no accounts and no licence keys, and sends nothing about you or your server to its creators.</p><p>It looks for new versions at GitHub by itself, unless you give it another address. GitHub sees your internet address then, as every website does. The same is true of the places that apps, plugins and other services you use come from.</p></Card>
  <Card title="Names" icon="tag"><p>The names of other products belong to their owners. They haven't made, checked or approved ArkNAS.</p></Card></>;

export function Terms({ me }: Page) {
  const g = useGet<T.Terms>("/system/terms"), d = useDo(), [on, set] = useState(false), v = g.data, change = me.role === "admin" && me.can.includes("system:change"), read = !!v && (v.read ?? 0) >= v.now;
  return <div class="prose reading">
    {document.documentElement.lang !== "en" && <p class="soft">If a translation differs from the English text, the English text counts.</p>}
    {v && !read && !!v.read && <Note kind="warn">This text has changed since it was confirmed on {when(v.at)}.</Note>}
    <Danger /><TermsText />
    <p class="small soft">What is in ArkNAS, and who made it, is on the page <Link to="/tools/about">About and credits</Link>.</p>
    <Wrong error={d.error ?? g.error} />
    {read && <Note kind="good">{v.by ? `${v.by} confirmed this on ${when(v.at)}.` : `This was confirmed on ${when(v.at)}.`}</Note>}
    {v && !read && change && <div class="stack"><Understood on={on} set={set} /><button type="button" class="main" disabled={!on || d.busy} onClick={() => d.go(async () => g.set(await call<T.Terms>("POST", "/system/terms", { text: termsText })))}>Confirm</button></div>}
  </div>;
}
