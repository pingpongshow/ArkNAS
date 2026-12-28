// Text with a little layout, as in the guides and in the notes of a release.
import { Link } from "./ui";

// Links: to the web they open, to another guide they lead there, and the rest is plain text.
const link = (x: string) => { const [, t, u] = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(x)!; return /^https?:/.test(u!) ? <a href={u} target="_blank" rel="noreferrer">{t}</a> : /^[\w-]+\.md$/.test(u!) ? <Link to={"/tools/guides/" + u!.slice(0, -3)}>{t}</Link> : t; };
const inside = (s: string) => s.split(/(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\))/).map(x => x.startsWith("**") ? <strong>{x.slice(2, -2)}</strong> : x.startsWith("`") ? <code>{x.slice(1, -1)}</code> : x.startsWith("[") ? link(x) : x);
const cells = (l: string) => l.replace(/^\||\|\s*$/g, "").split("|").map(c => inside(c.trim()));

/** The few kinds of text that the guides use: headings, lists, tables, commands and paragraphs. */
export const Show = ({ text }: { text: string }) => <>{text.trim().split(/\n\n+(?=(?:[^`]|`(?!``))*(?:```(?:[^`]|`(?!``))*```(?:[^`]|`(?!``))*)*$)/).map(b => {
  const ls = b.split("\n"), one = ls[0]!;
  if (one.startsWith("```")) return <pre class="over small">{ls.slice(1, -1).join("\n")}</pre>;
  if (one.startsWith("## ")) return <h3>{one.slice(3)}</h3>;
  if (one.startsWith("### ")) return <h4>{one.slice(4)}</h4>;
  if (one.startsWith("# ") || one.startsWith("![")) return null; // pictures are for the guides on the web
  if (one.startsWith("- ")) return <ul>{ls.map(l => <li>{inside(l.slice(2))}</li>)}</ul>;
  if (/^\d+\. /.test(one)) return <ol>{ls.map(l => <li>{inside(l.replace(/^\d+\. /, ""))}</li>)}</ol>;
  if (one.startsWith("|")) return <div class="over"><table><thead><tr>{cells(one).map(c => <th>{c}</th>)}</tr></thead><tbody>{ls.slice(2).map(l => <tr>{cells(l).map(c => <td>{c}</td>)}</tr>)}</tbody></table></div>;
  return <p>{inside(b)}</p>;
})}</>;
