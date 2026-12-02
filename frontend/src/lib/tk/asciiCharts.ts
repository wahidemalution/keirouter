// The character drawing behind the portal's charts. niceTick, plot, sparkline
// and pie come from asciicn (asciicn.sumak.dev, by Antonio Sumak).

/** Rounds to `digits` significant figures of `span`, so a tick reads 1370, not 1369.37. */
export function niceTick(value: number, span: number, digits: number): number {
  const exp = Math.floor(Math.log10(span || 1)) + 1 - digits;
  return Number((Math.round(value / 10 ** exp) * 10 ** exp).toFixed(Math.max(0, -exp)));
}

/** `clip` is the CSS clip-path of a cell that a line passes through. */
export interface FillCell {
  char: string;
  clip?: string;
}

type Slope = "/" | "\\" | "|/" | "|\\";

// The part of a line's cell under (or over) its stroke, so fills meet it with no gap.
const BELOW: Record<Slope, string> = {
  "/": "polygon(0 100%, 100% 0, 100% 100%)",
  "\\": "polygon(0 0, 100% 100%, 0 100%)",
  "|/": "inset(0 0 0 50%)",
  "|\\": "inset(0 50% 0 0)",
};
const ABOVE: Record<Slope, string> = {
  "/": "polygon(0 0, 100% 0, 0 100%)",
  "\\": "polygon(0 0, 100% 0, 100% 100%)",
  "|/": "inset(0 50% 0 0)",
  "|\\": "inset(0 0 0 50%)",
};
const OTHER_SIDE = new Map(
  (Object.keys(BELOW) as Slope[]).flatMap((s): [string, string][] => [
    [BELOW[s], ABOVE[s]],
    [ABOVE[s], BELOW[s]],
  ]),
);

const NEAR = "▒";
const FAR = "░";

export interface PlotLayer {
  fill: (FillCell | null)[][];
  line: string[];
}

/**
 * Stacked areas on a `width` x `height` character grid that starts at 0, one
 * layer per series. `plotted` holds running sums: each series with the ones
 * before it added. Lines are drawn with `_`, `/`, `\` and `|`; each fill runs
 * down to the series below and is denser just under its line.
 */
export function plot(plotted: number[][], width: number, height: number, max: number): PlotLayer[] {
  const length = Math.max(0, ...plotted.map((data) => data.length));
  const lines: ({ layer: number; char: string } | null)[] = Array(width * height).fill(null);
  const fillCells: (FillCell | null)[][] = plotted.map(() => Array(width * height).fill(null));

  const rowAt = (data: number[], x: number) => {
    const p = length > 1 && width > 1 ? (x / (width - 1)) * (length - 1) : 0;
    const i = Math.floor(p);
    if (i >= data.length || (p > i && i + 1 >= data.length)) return null;
    const v = data[i] + ((data[i + 1] ?? data[i]) - data[i]) * (p - i);
    return Math.round((1 - Math.min(1, Math.max(0, v / (max || 1)))) * (height - 1));
  };
  const rows = plotted.map((data) => Array.from({ length: width }, (_, x) => rowAt(data, x)));

  // The cells a step takes up in a column, and which way it goes.
  const step = (row: (number | null)[], x: number) => {
    const r = row[x];
    const prev = row[x - 1] ?? r;
    if (r === null || prev === null || prev === r) return null;
    const slope = r < prev ? "/" : "\\";
    const shape: Slope = Math.abs(prev - r) === 1 ? slope : `|${slope}`;
    return { from: Math.min(r, prev) + 1, to: Math.max(r, prev), shape };
  };

  // A cell holds one whole fill, or two clipped ones on either side of a stroke.
  const fills: { layer: number; cell: FillCell }[][] = Array.from({ length: width * height }, () => []);
  const putFill = (x: number, y: number, layer: number, cell: FillCell) => {
    const taken = fills[y * width + x];
    const clip = cell.clip ?? (taken.length === 1 ? OTHER_SIDE.get(taken[0].cell.clip ?? "") : undefined);
    if (taken.length > 0 && !clip) return;
    if (!taken.some((t) => !t.cell.clip || t.cell.clip === clip)) taken.push({ layer, cell: { char: cell.char, clip } });
  };
  rows.forEach((row, layer) =>
    row.forEach((r, x) => {
      if (r === null) return;
      const own = step(row, x);
      if (own) for (let y = own.from; y <= own.to; y++) putFill(x, y, layer, { char: NEAR, clip: BELOW[own.shape] });
      const top = Math.max(r, row[x - 1] ?? r) + 1;
      const lower = layer > 0 ? rows[layer - 1] : null;
      const below = lower ? step(lower, x) : null;
      const bottom = below ? below.from - 1 : (lower?.[x] ?? height - 1);
      const shade = (y: number) => (y - top < (bottom + 1 - top) / 3 ? NEAR : FAR);
      for (let y = top; y <= bottom; y++) putFill(x, y, layer, { char: shade(y) });
      if (below) {
        for (let y = Math.max(top, below.from); y <= below.to; y++) putFill(x, y, layer, { char: shade(y), clip: ABOVE[below.shape] });
      }
    }),
  );
  fills.forEach((taken, i) => taken.forEach((t) => (fillCells[t.layer][i] = t.cell)));

  // Where lines share a cell, the first series wins, so it is drawn last.
  for (let layer = rows.length - 1; layer >= 0; layer--) {
    const row = rows[layer];
    row.forEach((r, x) => {
      if (r === null) return;
      const put = (y: number, char: string) => (lines[y * width + x] = { layer, char });
      const own = step(row, x);
      if (!own) put(r, "_");
      else if (own.shape === "/" || own.shape === "\\") put(own.to, own.shape);
      else for (let y = own.from; y <= own.to; y++) put(y, "|");
    });
  }

  return plotted.map((_, layer) => ({
    fill: Array.from({ length: height }, (_, y) => fillCells[layer].slice(y * width, (y + 1) * width)),
    line: Array.from({ length: height }, (_, y) =>
      Array.from({ length: width }, (_, x) => {
        const cell = lines[y * width + x];
        return cell?.layer === layer ? cell.char : " ";
      }).join(""),
    ),
  }));
}

const LEVELS = "▁▂▃▄▅▆▇█";

/** One character per value, in eight heights from 0 to the largest value. */
export function sparkline(values: number[]): string {
  const max = Math.max(0, ...values) || 1;
  return values.map((v) => LEVELS[Math.round((Math.max(0, v) / max) * (LEVELS.length - 1))]).join("");
}

/** Averages `values` into at most `count` equal stretches. */
export function condense(values: number[], count: number): number[] {
  if (values.length <= count) return values;
  return Array.from({ length: count }, (_, i) => {
    const part = values.slice(Math.floor((i * values.length) / count), Math.floor(((i + 1) * values.length) / count));
    return part.reduce((sum, v) => sum + v, 0) / part.length;
  });
}

// Bit of each dot in a braille character, by [row][column].
const DOTS = [
  [0x01, 0x08],
  [0x02, 0x10],
  [0x04, 0x20],
  [0x40, 0x80],
];

/** The slice at `turn` (0 to 1, clockwise from the top), given where each slice ends. */
export function sliceAt(ends: number[], turn: number): number {
  const i = ends.findIndex((end) => turn < end);
  return i < 0 ? ends.length - 1 : i;
}

/**
 * A ring in braille, `width` characters across, one layer of rows per value.
 * `inner` (0 to 1) is the size of its hole. It is round in a font 0.6em wide
 * at a line height of 1.2.
 */
export function pie(values: number[], width: number, inner: number): { slices: string[][]; ends: number[] } {
  const w = width * 2;
  const height = Math.ceil(w / 4);
  const h = height * 4;
  const total = values.reduce((sum, v) => sum + Math.max(0, v), 0) || 1;
  let sum = 0;
  const ends = values.map((v) => (sum += Math.max(0, v)) / total);
  const layers = values.map(() => new Uint8Array(width * height));

  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const dx = x + 0.5 - w / 2;
      const dy = y + 0.5 - h / 2;
      const d = Math.hypot(dx, dy);
      if (d > w / 2 || d < (w / 2) * inner) continue;
      const turn = (Math.atan2(dx, -dy) / (Math.PI * 2) + 1) % 1;
      layers[sliceAt(ends, turn)][(y >> 2) * width + (x >> 1)] |= DOTS[y & 3][x & 1];
    }
  }
  return {
    slices: layers.map((cells) =>
      Array.from({ length: height }, (_, r) =>
        Array.from(cells.subarray(r * width, (r + 1) * width), (bits) => String.fromCharCode(0x2800 + bits)).join(""),
      ),
    ),
    ends,
  };
}

const DAY_MS = 86_400_000;

/**
 * Every UTC day from `days` days ago to `now`. The server leaves out days
 * without requests; `empty` makes the point for one of those.
 */
export function fillDays<T extends { date: string }>(points: T[], days: number, now: number, empty: (date: string) => T): T[] {
  const byDate = new Map(points.map((p) => [p.date, p]));
  return Array.from({ length: days + 1 }, (_, i) => {
    const date = new Date(now - (days - i) * DAY_MS).toISOString().slice(0, 10);
    return byDate.get(date) ?? empty(date);
  });
}
