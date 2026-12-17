// Faint pictures behind the pages for holidays and seasons: one tile of each, drawn in a
// single colour of the theme. Each shape is defined once and placed a few times, turned and
// moved, so the tiles don't look like a grid.

/** How much of the accent is in the colour of the shapes, over the page. As patternShare in internal/theme. */
export const share = { light: .07, dark: .1 };

const star = `<path id="s" d="M0-6 1.8-1.9H6.2L2.6.8 3.9 5.1 0 2.5-3.9 5.1-2.6.8-6.2-1.9H-1.8Z"/>`;
const heart = `<path id="h" d="M0 5C-5 1-7-2-5-4.5-3.5-6-1-5.5 0-3.5 1-5.5 3.5-6 5-4.5 7-2 5 1 0 5Z"/>`;
const blossom = `<g id="b"><circle cy="-3.2" r="2.4"/><circle cx="3" cy="-1" r="2.4"/><circle cx="1.9" cy="2.6" r="2.4"/><circle cx="-1.9" cy="2.6" r="2.4"/><circle cx="-3" cy="-1" r="2.4"/></g>`;
const leaf = `<g id="l"><path d="M0-7C4.5-4 4.5 3 0 7-4.5 3-4.5-4 0-7Z"/><path d="M0 6.5V10" fill="none" stroke-width="1.2"/></g>`;
const flake = `<path id="f" fill="none" stroke-width="1.1" stroke-linecap="round" d="M0-7V7M-6.1-3.5 6.1 3.5M-6.1 3.5 6.1-3.5M-1.6-5.6 0-4 1.6-5.6M-1.6 5.6 0 4 1.6 5.6M-5.6-1.4-3.5-2 -4-4.1M5.6 1.4 3.5 2 4 4.1M-5.6 1.4-3.5 2-4 4.1M5.6-1.4 3.5-2 4-4.1"/>`;

/** Where a shape goes: its name, x, y, turn and size. */
type At = [string, number, number, number, number];
const tile = (defs: string, at: At[], size = 140) => (c: string) =>
  `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" fill="${c}" stroke="${c}"><defs>${defs}</defs>${at.map(([id, x, y, r, s]) => `<use href="#${id}" transform="translate(${x} ${y}) rotate(${r}) scale(${s})"/>`).join("")}</svg>`;

/** The tiles, by the holidays and seasons of holidays.ts. Each gets the colour of its shapes. */
export const patterns: Record<string, (colour: string) => string> = {
  newyear: tile(star + `<rect id="c" x="-1" y="-3" width="2" height="6" rx=".6" stroke="none"/><circle id="d" r="1.4" stroke="none"/>`,
    [["s", 22, 26, 10, .9], ["c", 64, 18, 35, 1], ["d", 104, 34, 0, 1], ["s", 118, 92, -14, .7], ["c", 82, 70, -50, 1.1], ["d", 30, 84, 0, .9], ["c", 46, 120, 70, 1], ["s", 92, 124, 25, .6], ["d", 132, 14, 0, .8], ["c", 12, 58, 15, .9]]),
  valentine: tile(heart, [["h", 24, 28, -12, 1], ["h", 96, 22, 14, .7], ["h", 62, 74, 6, .85], ["h", 122, 82, -20, .65], ["h", 30, 112, 18, .75], ["h", 98, 122, -6, .9]]),
  stpatrick: tile(`<g id="k"><use href="#h" transform="rotate(0) translate(0 -5) scale(.55)"/><use href="#h" transform="rotate(120) translate(0 -5) scale(.55)"/><use href="#h" transform="rotate(240) translate(0 -5) scale(.55)"/><path d="M0 0Q1 5 3.5 8" fill="none" stroke-width="1.1"/></g>` + heart,
    [["k", 26, 30, -15, 1], ["k", 98, 26, 20, .8], ["k", 64, 80, 5, .9], ["k", 120, 98, -30, .75], ["k", 28, 114, 35, .8]]),
  easter: tile(`<path id="e" d="M0-7C4-7 5.5 1 5.5 3 5.5 6 3 8 0 8-3 8-5.5 6-5.5 3-5.5 1-4-7 0-7Z"/>` + blossom,
    [["e", 26, 28, -14, .9], ["b", 92, 24, 10, .7], ["e", 110, 84, 18, .75], ["b", 56, 76, 30, .8], ["e", 30, 116, 8, .7], ["b", 96, 124, -15, .6], ["b", 14, 70, 0, .5]]),
  halloween: tile(`<path id="v" d="M0-1.5C1-3 2-3 2.5-1.5 4-3.5 7-3 9-1 7-1 6 .5 5.5 2 4.5.5 3 .8 2 2 1 .8 0 1.5-1 .8-2 2-3 .8-4.5.5-5.5 2-6 .5-7-1-9-1-7-3-4-3.5-2.5-1.5-2-3-1-3 0-1.5Z"/><path id="m" d="M2-6A6 6 0 1 0 2 6 4.5 4.5 0 1 1 2-6Z"/>`,
    [["v", 30, 26, -10, 1], ["m", 104, 30, -20, 1], ["v", 76, 72, 12, .8], ["v", 118, 106, -8, .7], ["v", 26, 96, 18, .75], ["m", 58, 124, 15, .6]]),
  thanksgiving: tile(leaf + `<g id="w" stroke="none"><path d="M0 10V-9" fill="none" stroke-width="1"/><ellipse cx="-1.6" cy="-6" rx="1.2" ry="2.4" transform="rotate(-25 -1.6 -6)"/><ellipse cx="1.6" cy="-4" rx="1.2" ry="2.4" transform="rotate(25 1.6 -4)"/><ellipse cx="-1.6" cy="-1.5" rx="1.2" ry="2.4" transform="rotate(-25 -1.6 -1.5)"/><ellipse cx="1.6" cy=".5" rx="1.2" ry="2.4" transform="rotate(25 1.6 .5)"/><ellipse cy="-9.5" rx="1" ry="2"/></g>`,
    [["w", 24, 34, -15, 1], ["l", 92, 26, 40, .8], ["w", 112, 92, 12, .9], ["l", 54, 82, -30, .9], ["l", 22, 118, 70, .7], ["w", 80, 126, -5, .7]]),
  winterholidays: tile(flake + star, [["f", 26, 28, 0, 1], ["s", 96, 22, 15, .6], ["f", 70, 78, 15, .75], ["s", 124, 70, -10, .5], ["f", 116, 118, 8, .9], ["s", 30, 104, 20, .7], ["s", 60, 132, 0, .45]]),
  spring: tile(blossom, [["b", 26, 26, 0, .9], ["b", 98, 30, 24, .7], ["b", 62, 78, 12, 1], ["b", 122, 96, -10, .6], ["b", 26, 112, 30, .7], ["b", 92, 126, 5, .55]]),
  summer: tile(`<g id="u" stroke-width="1.2" stroke-linecap="round"><circle r="3.4" stroke="none"/><path fill="none" d="M0-5.5V-7.5M0 5.5V7.5M-5.5 0H-7.5M5.5 0H7.5M-3.9-3.9-5.3-5.3M3.9 3.9 5.3 5.3M-3.9 3.9-5.3 5.3M3.9-3.9 5.3-5.3"/></g><path id="a" fill="none" stroke-width="1.2" stroke-linecap="round" d="M-10 0Q-7.5-3-5 0T0 0 5 0 10 0"/>`,
    [["u", 28, 28, 0, 1], ["a", 98, 30, 0, .9], ["a", 54, 80, 0, 1], ["u", 116, 92, 15, .7], ["a", 30, 120, 0, .8], ["a", 104, 128, 0, .7]]),
  autumn: tile(leaf, [["l", 24, 28, 35, 1], ["l", 94, 22, -50, .8], ["l", 64, 74, 80, .9], ["l", 120, 90, 150, .75], ["l", 28, 108, -20, .8], ["l", 86, 124, 110, .7]]),
  winter: tile(flake, [["f", 26, 26, 0, 1], ["f", 98, 30, 20, .7], ["f", 62, 80, 10, .85], ["f", 122, 100, -10, .6], ["f", 26, 114, 25, .7], ["f", 90, 128, 5, .55]]),
};

/** A tile as an address of a picture. */
export const tileOf = (id: string, colour: string) => `data:image/svg+xml,${encodeURIComponent(patterns[id]?.(colour) ?? "<svg xmlns='http://www.w3.org/2000/svg'/>")}`;
