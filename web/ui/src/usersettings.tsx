// What holds for everybody who signs in: how long a sign-in lasts, and how long passwords are.
// Each person's own settings, and adding people, are on the page Users.
import type { Page } from "./main";
import { call, useGet } from "./api";
import type * as T from "./types";
import { Card, Field, Link, Select, useDo, Wrong } from "./ui";

export function UserSettings({ me }: Page) {
  const m = useGet<T.Machine>("/system/settings"), u = useGet<T.People>("/users"), d = useDo(), e = useDo();
  const settings = me.can.includes("settings:change"), people = me.role === "admin" && me.can.includes("users:change");
  const of = [4, 6, 8, 10, 12, 14, 16, 20, 24, 32, 64].map((n): [string, string] => [String(n), String(n)]);
  return <>
    <Card title="Sign-in" icon="key"><div class="stack">{!m.data ? <Wrong error={m.error} /> : <>
      <Field label="Sign out after" help="Without use. A sign-in outlasts restarts of the server and closing the browser, for 30 days at most."><Select value={String(m.data.idle_minutes)} disabled={!settings || d.busy} set={v => d.go(async () => m.set(await call<T.Machine>("PUT", "/system/settings", { idle_minutes: +v })))} of={[["15", "15 minutes"], ["60", "1 hour"], ["240", "4 hours"], ["720", "12 hours"], ["1440", "1 day"], ["10080", "1 week"], ["43200", "30 days"]]} /></Field>
      <Wrong error={d.error} /></>}</div></Card>
    <Card title="Passwords" icon="lock"><div class="stack">{!u.data ? <Wrong error={u.error} /> : <>
      <Field label="Minimum length" help="For these pages. Existing passwords stay valid until they're changed."><Select value={String(u.data.least_password || 8)} disabled={!people || e.busy} set={v => e.go(async () => u.set(await call<T.People>("PUT", "/users", { least_password: +v })))} of={of} /></Field>
      <Wrong error={e.error} /></>}</div></Card>
    <p class="soft">People, their roles and second factors are under <Link to="/users">Users</Link>. Your own password is under <Link to="/settings/account">Account</Link>.</p>
  </>;
}
