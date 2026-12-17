// Themes by the date: holidays, and seasons between them, by the date of this browser.
// As Today in internal/theme/holidays.go, whose tests also run this file.
import type * as T from "./types";

const date = (y: number, m: number, d: number) => new Date(y, m - 1, d);
const plus = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);

/** Easter Sunday of a year. */
export function easter(y: number) {
  const a = y % 19, b = Math.floor(y / 100), c = y % 100, d = Math.floor(b / 4), e = b % 4, f = Math.floor((b + 8) / 25), g = Math.floor((b - f + 1) / 3);
  const h = (19 * a + b - d - g + 15) % 30, i = Math.floor(c / 4), k = c % 4, l = (32 + 2 * e + 2 * i - h - k) % 7, m = Math.floor((a + 11 * h + 22 * l) / 451), n = h + l - 7 * m + 114;
  return date(y, Math.floor(n / 31), n % 31 + 1);
}

/** Thanksgiving of the United States: the fourth Thursday of November. */
export const thanksgiving = (y: number) => { const first = date(y, 11, 1); return plus(first, (4 - first.getDay() + 7) % 7 + 21); };

export type Day = { id: string; name: string; window?: (y: number) => [Date, Date] };

/** Holidays, and after them the seasons. A holiday comes before a season. */
export const days: Day[] = [
  { id: "newyear", name: "New Year", window: y => [date(y, 12, 31), date(y + 1, 1, 2)] },
  { id: "valentine", name: "Valentine's Day", window: y => [date(y, 2, 12), date(y, 2, 14)] },
  { id: "stpatrick", name: "St Patrick's Day", window: y => [date(y, 3, 15), date(y, 3, 17)] },
  { id: "easter", name: "Easter", window: y => { const e = easter(y); return [plus(e, -2), plus(e, 1)]; } },
  { id: "halloween", name: "Halloween", window: y => [date(y, 10, 24), date(y, 10, 31)] },
  { id: "thanksgiving", name: "Thanksgiving", window: y => { const t = thanksgiving(y); return [plus(t, -3), plus(t, 3)]; } },
  { id: "winterholidays", name: "Winter holidays", window: y => [date(y, 12, 15), date(y, 12, 30)] },
  { id: "spring", name: "Spring" },
  { id: "summer", name: "Summer" },
  { id: "autumn", name: "Autumn" },
  { id: "winter", name: "Winter" },
];

/** The holiday or season of a day, and when it is; none when it's the person's own themes. */
export function today(day: Date, h?: T.ThemeHolidays): { day: Day; from: Date; to: Date } | undefined {
  if (!h?.on) return undefined;
  const d = date(day.getFullYear(), day.getMonth() + 1, day.getDate()), off = h.off ?? [];
  for (const x of days) {
    if (!x.window || off.includes(x.id)) continue;
    for (const y of [d.getFullYear() - 1, d.getFullYear()]) { const [from, to] = x.window(y); if (d >= from && d <= to) return { day: x, from, to }; }
  }
  if (!h.seasons) return undefined;
  const m = d.getMonth() + 1, n = h.south ? (m + 5) % 12 + 1 : m, s = days[7 + Math.floor((n + 9) % 12 / 3)]!;
  if (off.includes(s.id)) return undefined;
  // It began on the first of a month that is up to two months back.
  const back = (n + 9) % 3, from = date(d.getFullYear(), m - back, 1);
  return { day: s, from, to: plus(date(from.getFullYear(), from.getMonth() + 4, 1), -1) };
}
