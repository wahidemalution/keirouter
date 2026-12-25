/*
  The hero scene of each event. Their subjects are adapted from ascii-magic-art
  (https://github.com/kailashsr38/ascii-magic-art): christmas-tree,
  lunar-new-year, valentine-hearts, ramadan-lanterns, eid-moon, easter-eggs and
  halloween-pumpkin. They are redrawn around the hero's letters, without their
  backgrounds and in the page's own colours.

  MIT License. Copyright (c) 2026 ASCII Magic (ascii-magic.com)

  Permission is hereby granted, free of charge, to any person obtaining a copy
  of this software and associated documentation files (the "Software"), to deal
  in the Software without restriction, including without limitation the rights
  to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
  copies of the Software, and to permit persons to whom the Software is
  furnished to do so, subject to the following conditions:

  The above copyright notice and this permission notice shall be included in
  all copies or substantial portions of the Software.

  THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
  IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
  FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
  AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
  LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
  OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
  SOFTWARE.
*/

import type { HeroEvent } from "../../../lib/tk/heroEvents";
import { clamp, crescent, random, twinkle, type EventArt, type Stage, type Tone } from "./stage";

const fract = (value: number) => value - Math.floor(value);

// ---- Christmas --------------------------------------------------------------

/** Rows from, rows to, and half the width at each end. */
type Tier = [top: number, bottom: number, from: number, to: number];

const TREE: { tiers: Tier[]; rows: number; lights: number } = {
  tiers: [[3, 6, 1, 5], [7, 10, 3, 8], [11, 14, 5, 11], [15, 18, 7, 13]],
  rows: 21,
  lights: 20,
};
const SMALL_TREE: typeof TREE = { tiers: [[1, 2, 0, 2], [3, 4, 1, 4], [5, 6, 2, 5]], rows: 8, lights: 5 };

function treeHalf(tiers: Tier[], y: number): number {
  const tier = tiers.find(([top, bottom]) => y >= top && y <= bottom);
  if (!tier) return -1;
  const [top, bottom, from, to] = tier;
  return Math.round(from + ((y - top) / (bottom - top)) * (to - from));
}

function fir(stage: Stage, cx: number, seed: number) {
  const tree = stage.phone ? SMALL_TREE : TREE;
  const top = stage.rows - tree.rows;
  const first = tree.tiers[0][0];
  const foot = tree.tiers[tree.tiers.length - 1][1];
  const next = random(seed);
  const lights: { x: number; y: number; phase: number; speed: number }[] = [];
  for (let tries = 0; lights.length < tree.lights && tries < 2000; tries++) {
    const y = first + 1 + Math.floor(next() * (foot - first - 1));
    const room = treeHalf(tree.tiers, y) - 1;
    if (room < 0) continue;
    const x = Math.round((next() * 2 - 1) * room);
    if (lights.some((l) => Math.abs(l.x - x) < 3 && Math.abs(l.y - y) < 2)) continue;
    lights.push({ x, y, phase: next() * 6.28, speed: 0.6 + next() });
  }
  return (time: number) => {
    for (let y = first; y <= foot; y++) {
      const half = treeHalf(tree.tiers, y);
      const tip = tree.tiers.some(([, bottom]) => bottom === y);
      for (let x = -half; x <= half; x++) {
        if (half > 0 && Math.abs(x) === half) stage.put(cx + x, top + y, x < 0 ? "/" : "\\", "ink");
        else if (tip) stage.put(cx + x, top + y, (x * 7 + 70) % 5 < 2 ? "*" : "^", "faint");
        else stage.put(cx + x, top + y, (x * 5 + y * 3 + 100) % 4 === 0 ? " " : (x + y) % 2 ? ":" : "^", "quiet");
      }
    }
    const trunk = stage.phone ? 0 : 1;
    for (let y = foot + 1; y < tree.rows; y++) {
      for (let x = -trunk; x <= trunk; x++) stage.put(cx + x, top + y, "|", "faint");
    }
    lights.forEach((light, i) => {
      const on = Math.sin(time * light.speed + light.phase) > -0.3;
      stage.put(cx + light.x, top + light.y, on ? "•" : "·", i % 3 === 0 ? "accent" : "ink");
    });
    stage.put(cx, top + first - 1, "*", "accent");
    if (!stage.phone) {
      stage.put(cx - 1, top + first - 1, "-", "accent");
      stage.put(cx + 1, top + first - 1, "-", "accent");
      stage.put(cx, top + first - 2, "'", "accent");
    }
  };
}

const christmas: EventArt = (stage) => {
  const next = random(3);
  const flakes = Array.from({ length: stage.phone ? 26 : 60 }, () => [next(), next(), 0.6 + next() * 1.1, next() * 6.28]);
  const inset = Math.round(stage.phone ? stage.cols * 0.15 : stage.cols * 0.085);
  const trees = [fir(stage, inset, 11), fir(stage, stage.cols - 1 - inset, 29)];
  return (time) => {
    for (const [x, y, speed, phase] of flakes) {
      stage.float(
        x * stage.cols + Math.sin(time * 0.6 + phase) * 1.3,
        fract(y + (time * speed * 1.1) / stage.rows) * stage.rows,
        speed > 1.5 ? "*" : speed > 1 ? "•" : "·",
        speed > 1.3 ? "muted" : "quiet",
      );
    }
    for (const tree of trees) tree(time);
  };
};

// ---- Lunar New Year ---------------------------------------------------------

const PAPER_LANTERN = [" .===. ", "( ||| )", "( ||| )", " '===' ", "   |   ", "   '   "];
const DRAGON_HEAD = [
  "    \\\\  //      ",
  "  .--\\\\//--.    ",
  " /   o      '--.",
  "|           ' '|",
  "|   .vvvvvvvvv' ",
  " \\  '^^^^^^^^.  ",
  "  '----------'  ",
];

const lunarNewYear: EventArt = (stage) => {
  const { cols, rows, gap, phone } = stage;
  const lanterns = (phone ? [0.09, 0.91] : [0.045, 0.125, 0.3, 0.5, 0.7, 0.875, 0.955])
    .map((x, i) => ({ x: Math.round(x * cols), drop: phone ? 5 : 5 - (i % 2) * 3, phase: i * 1.7 }))
    // Those over the letters need room for the whole lantern.
    .filter((l) => gap >= l.drop + 6 || l.x < stage.side - 3 || l.x > cols - stage.side + 3);
  const sparks = twinkle(stage, phone ? 12 : 30, rows - gap, 8);
  const tail = Math.round(cols * (phone ? 0.04 : 0.1));
  const neck = Math.round(cols * (phone ? 0.78 : 0.84));
  const thick = gap >= 9 ? 2.2 : 1.5;
  const sway = clamp(gap / 2 - thick - 0.8, 0.8, 2.4);
  const middle = rows - 1.5 - thick - sway;
  const spine = (x: number, time: number) => middle + sway * Math.sin(x * 0.12 - time * 1.5);
  return (time) => {
    sparks(time);
    for (let x = 0; x < cols; x++) stage.put(x, 0, x % 2 ? "-" : "~", "quiet");
    for (const lantern of lanterns) {
      const x = lantern.x + Math.round(Math.sin(time * 0.9 + lantern.phase) * 0.7);
      for (let y = 1; y < lantern.drop; y++) stage.put(y < lantern.drop - 1 ? lantern.x : x, y, "|", "faint");
      stage.sprite(x - 3, lantern.drop, PAPER_LANTERN, "ink");
      for (const y of [1, 2]) stage.put(x, lantern.drop + y, Math.sin(time * 2 + lantern.phase) > -0.5 ? "#" : "|", "accent");
    }
    for (let x = tail; x < neck + 3; x++) {
      const centre = spine(x, time);
      const half = thick * Math.min(1, 0.35 + (x - tail) / (cols * 0.12));
      const top = Math.round(centre - half);
      const bottom = Math.round(centre + half);
      if (x % 4 === 0) stage.put(x, top - 1, "^", "accent");
      for (let y = top; y <= bottom; y++) {
        if (y === top) stage.put(x, y, "=", "ink");
        else if (y === bottom) stage.put(x, y, x % 3 ? "-" : "+", "muted");
        else if (x % 10 === 0) stage.put(x, y, "|", "ink");
        else stage.put(x, y, (x + y * 2) % 4 === 0 ? ")" : (x + y * 2) % 4 === 2 ? ":" : " ", "muted");
      }
    }
    const end = Math.round(spine(tail, time));
    stage.sprite(tail - 4, end - 1, ["~~.", " ~~~", "~~'"], "faint");
    const head = Math.min(rows - DRAGON_HEAD.length, Math.round(spine(neck, time)) - 3);
    stage.sprite(neck, head, DRAGON_HEAD, "ink");
    stage.put(neck + 5, head + 2, "o", "accent");
    for (let i = 0; i < 5; i++) stage.put(neck - 1 - i, head + 1 + ((i * 2 + Math.floor(time * 3)) % 5), "~", "faint");
  };
};

// ---- Valentine --------------------------------------------------------------

const HEARTS = [
  [" .-..-. ", "(      )", " '.  .' ", "   ''   "],
  ["  .--. .--.  ", " /    V    \\ ", " \\         / ", "  '.     .'  ", "    '. .'    ", "      '      "],
  [
    "   .---.   .---.   ",
    " .'     '.'     '. ",
    " |               | ",
    " |               | ",
    "  \\             /  ",
    "   '.         .'   ",
    "     '.     .'     ",
    "       '. .'       ",
    "         '         ",
  ],
];

const valentine: EventArt = (stage) => {
  const next = random(14);
  const count = stage.phone ? 7 : 13;
  const hearts = Array.from({ length: count }, (_, i) => ({
    lines: HEARTS[stage.phone ? i % 2 : (i * 2) % 3],
    x: ((i + 0.2 + next() * 0.6) / count) * stage.cols,
    phase: fract(i * 0.618),
    sway: next() * 6.28,
    tone: (i % 3 === 1 ? "accent" : "ink") as Tone,
  })).sort((a, b) => a.lines.length - b.lines.length);
  const dots = Array.from({ length: stage.phone ? 14 : 32 }, () => [next(), next(), 0.03 + next() * 0.03, next() * 6.28]);
  return (time) => {
    for (const [x, phase, speed, sway] of dots) {
      const y = (1 - fract(time * speed + phase)) * stage.rows;
      stage.float(x * stage.cols + Math.sin(time + sway), y, Math.sin(time * 2 + sway) > 0 ? "•" : "·", "quiet");
    }
    for (const { lines, x, phase, sway, tone } of hearts) {
      const travel = stage.rows + lines.length;
      // Larger hearts seem nearer, so they rise faster.
      const top = Math.round(stage.rows - fract(time * (0.02 + lines.length * 0.003) + phase) * travel);
      const left = Math.round(x + Math.sin(time * 0.8 + sway) * 1.5 - lines[0].length / 2);
      stage.sprite(left, top, lines, tone);
      lines.forEach((line, row) => {
        const start = line.search(/\S/);
        for (let i = start + 1; i < line.trimEnd().length - 1; i++) {
          if (line[i] === " " && (i + row * 2) % 3 === 0) stage.put(left + i, top + row, row + i < line.length / 2 ? "." : ":", tone === "accent" ? tone : "quiet");
        }
      });
    }
  };
};

// ---- Ramadan ----------------------------------------------------------------

const LANTERN = ["    o    ", "   /^\\   ", "  /___\\  ", " /_____\\ ", " |     | ", " |     | ", " |     | ", " |     | ", " \\=====/ ", "   \\_/   ", "    '    "];
const SMALL_LANTERN = ["   o   ", "  /_\\  ", " /___\\ ", " |   | ", " |   | ", " \\===/ ", "   '   "];

const ramadan: EventArt = (stage) => {
  const { cols, rows, gap, phone } = stage;
  const spots: { x: number; drop: number; small: boolean }[] = phone
    ? [
        { x: 0.07, drop: 0.3, small: true },
        { x: 0.24, drop: 0.02, small: true },
        { x: 0.76, drop: 0.04, small: true },
        { x: 0.93, drop: 0.42, small: true },
      ]
    : [
        { x: 0.06, drop: 0.2, small: false },
        { x: 0.125, drop: 0.5, small: false },
        { x: 0.26, drop: 0.05, small: true },
        { x: 0.38, drop: 0.08, small: true },
        { x: 0.62, drop: 0.08, small: true },
        { x: 0.74, drop: 0.05, small: true },
        { x: 0.875, drop: 0.5, small: false },
        { x: 0.94, drop: 0.2, small: false },
      ];
  const stars = twinkle(stage, phone ? 18 : 46, rows, 30);
  return (time) => {
    stars(time);
    const radius = clamp((gap - 2) / 2, 2, 4);
    crescent(stage, cols / 2, radius + 0.8, radius, 1);
    spots.forEach((spot, i) => {
      const lines = spot.small ? SMALL_LANTERN : LANTERN;
      const wide = lines[0].length;
      const top = Math.max(1, Math.round(spot.drop * rows));
      const hook = Math.round(spot.x * cols);
      const x = hook + Math.round(Math.sin(time * 0.7 + i * 1.9) * (top > 5 ? 1.2 : 0.6));
      for (let y = 0; y < top; y++) stage.put(hook + ((x - hook) * y) / top, y, y % 2 ? ":" : "|", "faint");
      const left = x - (wide - 1) / 2;
      stage.sprite(left, top, lines, "ink");
      const glass = spot.small ? { from: 3, to: 4, half: 1 } : { from: 4, to: 7, half: 2 };
      const flame = 0.75 + 0.25 * Math.sin(time * 5 + i * 2) * Math.sin(time * 3.1 + i);
      const centre = (glass.from + glass.to) / 2;
      for (let y = glass.from; y <= glass.to; y++) {
        for (let gx = -glass.half; gx <= glass.half; gx++) {
          const far = Math.abs(gx) / (glass.half + 1) + Math.abs(y - centre) / (glass.to - glass.from + 1);
          stage.shade(x + gx, top + y, flame - far * 0.75, far < 0.45 ? "accent" : "muted");
        }
      }
    });
  };
};

// ---- Eid --------------------------------------------------------------------

const eid: EventArt = (stage) => {
  const { cols, rows, gap, side, phone } = stage;
  const next = random(1447);
  const solid = new Set<number>();
  const windows: { x: number; y: number; phase: number }[] = [];
  const finials: [number, number][] = [];
  const fill = (x: number, y: number) => {
    if (x >= 0 && x < cols && y < rows) solid.add(Math.round(y) * cols + Math.round(x));
  };
  const light = (x: number, y: number) => {
    if (y < rows - 1) windows.push({ x, y, phase: next() * 6.28 });
  };
  const low = Math.max(2, Math.round(gap * 0.3));

  for (let x = 0; x < cols; ) {
    const wide = 7 + Math.floor(next() * 7);
    const tall = low + Math.floor(next() * 2);
    for (let i = 0; i < wide; i++) for (let y = rows - tall; y < rows; y++) fill(x + i, y);
    x += wide;
  }
  const dome = (share: number, halfWide: number, high: number, base: number) => {
    const cx = Math.round(share * cols);
    const foot = rows - base;
    for (let y = foot - high; y < rows; y++) {
      const up = Math.max(0, (foot - y) / high);
      const half = y < foot ? halfWide * Math.sqrt(Math.max(0, 1 - up * up)) * (1 + 0.3 * Math.sin(up * Math.PI) * (1 - up)) : halfWide;
      for (let i = -Math.round(half); i <= Math.round(half); i++) fill(cx + i, y);
    }
    finials.push([cx, foot - high - 1]);
    for (let i = -halfWide + 3; i <= halfWide - 3; i += 4) light(cx + i, foot + 1);
  };
  const minaret = (cx: number, tall: number) => {
    const top = rows - tall;
    for (let y = top; y < rows; y++) for (let i = -1; i <= 1; i++) fill(cx + i, y);
    fill(cx, top - 1);
    for (const y of [top + 4, top + 9]) if (y < rows - low) for (let i = -2; i <= 2; i++) fill(cx + i, y);
    finials.push([cx, top - 2]);
    light(cx, top + 2);
    light(cx, top + 7);
  };

  const centre = Math.max(5, gap - 2);
  dome(0.5, phone ? 9 : 13, Math.ceil(centre * 0.55), Math.floor(centre * 0.4));
  if (!phone) {
    dome(0.31, 9, Math.ceil(centre * 0.42), Math.floor(centre * 0.36));
    dome(0.69, 9, Math.ceil(centre * 0.42), Math.floor(centre * 0.36));
  }
  const edge = phone ? 0.13 : 0.075;
  const sideHalf = phone ? 6 : Math.min(9, Math.floor(side / 2) - 4);
  const sideHigh = phone ? centre : Math.max(centre, Math.round(rows * 0.36));
  dome(edge, sideHalf, Math.ceil(sideHigh * 0.45), Math.floor(sideHigh * 0.5));
  dome(1 - edge, sideHalf, Math.ceil(sideHigh * 0.45), Math.floor(sideHigh * 0.5));
  const tower = phone ? 4 : Math.max(3, side - 4);
  const tall = Math.round(rows * (phone ? 0.42 : 0.5));
  minaret(tower, tall);
  minaret(cols - 1 - tower, tall);

  const isSolid = (x: number, y: number) => x < 0 || x >= cols || y >= rows || solid.has(y * cols + x);
  const cells = [...solid].map((i) => {
    const x = i % cols;
    const y = Math.floor(i / cols);
    const left = !isSolid(x - 1, y);
    const right = !isSolid(x + 1, y);
    const above = !isSolid(x, y - 1);
    if (left && right) return { x, y, char: "|", tone: "ink" as Tone };
    if (left) return { x, y, char: above ? "/" : "|", tone: "ink" as Tone };
    if (right) return { x, y, char: above ? "\\" : "|", tone: "ink" as Tone };
    if (above) return { x, y, char: "-", tone: "ink" as Tone };
    return { x, y, char: (x + y * 2) % 4 === 0 ? ":" : (x + y * 2) % 4 === 2 ? "." : " ", tone: "quiet" as Tone };
  });
  const stars = twinkle(stage, phone ? 20 : 50, rows - gap * 0.6, 77);
  const moon = clamp((gap - 1) / 2, 2.4, 4.2);
  const moonX = cols * (phone ? 0.7 : 0.8);
  return (time) => {
    stars(time);
    crescent(stage, moonX, moon + 0.5, moon, -1);
    stage.put(moonX - moon * 1.1, moon * 0.8, "*", "accent");
    for (const { x, y, char, tone } of cells) stage.put(x, y, char, tone);
    for (const { x, y, phase } of windows) {
      const on = Math.sin(time * 0.6 + phase) > -0.6;
      stage.put(x, y, on ? "#" : ":", on ? "accent" : "faint");
    }
    for (const [x, y] of finials) stage.put(x, y, "+", "accent");
  };
};

// ---- Easter -----------------------------------------------------------------

const easter: EventArt = (stage) => {
  const { cols, rows, gap, phone } = stage;
  const spots = phone ? [0.1, 0.37, 0.63, 0.9] : [0.085, 0.29, 0.5, 0.71, 0.915];
  const eggs = spots.map((x, i) => {
    const outer = i === 0 || i === spots.length - 1;
    const tall = outer && !phone ? Math.max(gap, 13) : gap - 2;
    return { x: Math.round(x * cols), high: tall / 2, wide: tall * 0.62, phase: i * 1.25, pattern: i % 3 };
  });
  const foot = rows - 2;
  const next = random(4);
  const flowers = Array.from({ length: phone ? 9 : 20 }, () => [Math.floor(next() * cols), rows - 1 - Math.floor(next() * 2), next() * 6.28]);
  const petals = twinkle(stage, phone ? 8 : 20, rows - gap, 21);
  return (time) => {
    petals(time);
    for (const egg of eggs) {
      const push = Math.max(0, Math.sin(time * 0.7 + egg.phase)) ** 4;
      const angle = push * 0.24 * Math.sin(time * 6 + egg.phase);
      const cos = Math.cos(angle);
      const sin = Math.sin(angle);
      const reach = Math.ceil(egg.wide * 1.5);
      const cover = (x: number, y: number) => {
        // In half rows from the foot, so the egg rocks on its base.
        const px = x - egg.x;
        const py = (y - foot) * 2;
        const u = (px * cos + py * sin) / egg.wide;
        const w = (-px * sin + py * cos + egg.high * 2) / (egg.high * 2);
        const half = Math.abs(w) > 1 ? -1 : Math.sqrt(1 - w * w) * (1 + 0.16 * w);
        return { u, w, inside: Math.abs(u) <= half };
      };
      for (let y = Math.floor(foot - egg.high * 2 - 1); y <= foot; y++) {
        for (let x = egg.x - reach; x <= egg.x + reach; x++) {
          const { u, w, inside } = cover(x, y);
          if (!inside) continue;
          if (!cover(x - 1, y).inside || !cover(x + 1, y).inside) {
            if (!cover(x - 1, y).inside && !cover(x + 1, y).inside) {
              stage.put(x, y, "-", "ink");
              continue;
            }
            const slope = w < -0.35 ? 1 : w > 0.5 ? -1 : 0;
            stage.put(x, y, slope === 0 ? "|" : (u < 0) === slope > 0 ? "/" : "\\", "ink");
            continue;
          }
          const column = Math.round(u * egg.wide) + 60;
          const band = (Math.floor((w + 1) * 2.6) + egg.pattern) % 3;
          if (band === 0) stage.put(x, y, column % 3 === 0 ? "o" : " ", "accent");
          else if (band === 1) stage.put(x, y, column % 2 ? "/" : "\\", "muted");
          else stage.put(x, y, column % 2 ? "=" : "-", "faint");
        }
      }
    }
    for (let y = rows - 2; y < rows; y++) {
      for (let x = 0; x < cols; x++) {
        const tuft = (x * 7 + y * 5) % 11;
        if (y === rows - 2 && tuft > 4) continue;
        const wind = Math.sin(time * 1.4 + x * 0.25);
        stage.put(x, y, wind > 0.4 ? "/" : wind < -0.4 ? "\\" : "|", tuft < 3 ? "muted" : "quiet");
      }
    }
    for (const [x, y, phase] of flowers) stage.put(x, y, Math.sin(time + phase) > 0.7 ? "+" : "*", "ink");
  };
};

// ---- Halloween --------------------------------------------------------------

const SMALL_PUMPKIN = ["      _|       ", "  .-'\"'\"'\"'-.  ", " /  A  .  A  \\ ", "(   _     _   )", " \\  \\/\\/\\/  / ", "  '-._____.-'  "];
const BAT = [
  ["\\_     _/", "  \\\\o//  "],
  ["  __o__  ", "_/     \\_"],
];

function pumpkin(stage: Stage, cx: number, wide: number, phase: number) {
  const high = wide * 0.5;
  const cy = stage.rows - 1 - high;
  const scale = wide / 19;
  const carved = (x: number, y: number) => {
    const px = (x - cx) / scale;
    const py = (y - cy) / scale;
    const eye = py + 4.6;
    if (eye >= -2 && eye <= 1.6 && Math.abs(Math.abs(px) - 7) <= (eye + 2) * 1.1 + 0.3) return true;
    const u = px / 11.5;
    if (Math.abs(u) > 1) return false;
    const top = 2.6 - 1.4 * u * u;
    const bottom = 6 - 3.4 * u * u;
    if (py < top || py > bottom) return false;
    return !(Math.abs(Math.abs(px) - 4.2) <= 1 && py < top + 1.5);
  };
  return (time: number) => {
    const glow = 0.8 + 0.2 * Math.sin(time * 7 + phase) * Math.sin(time * 4.3 + phase);
    for (let y = Math.floor(cy - high); y < stage.rows; y++) {
      for (let x = Math.floor(cx - wide); x <= cx + wide; x++) {
        const u = (x - cx) / wide;
        const w = (y - cy) / high;
        const far = Math.hypot(u, w * (1 - 0.1 * Math.cos(u * 3)));
        if (far >= 1) continue;
        if (carved(x, y)) {
          stage.shade(x, y, glow, "accent");
          continue;
        }
        const rib = Math.abs(Math.cos(Math.asin(clamp(u, -0.999, 0.999)) * 3.5));
        if (far > 0.88) stage.shade(x, y, 0.55, "ink");
        else if (rib < 0.3) stage.put(x, y, u < -0.15 ? "(" : u > 0.15 ? ")" : "|", "faint");
        else stage.put(x, y, (x + y * 2) % 4 === 0 ? "." : " ", "quiet");
      }
    }
    stage.sprite(cx - 1, Math.floor(cy - high) - 2, ["  _/", " ||", " ||"], "ink");
  };
}

const halloween: EventArt = (stage) => {
  const { cols, rows, gap, side, phone } = stage;
  const next = random(13);
  const bats = Array.from({ length: phone ? 3 : 6 }, (_, i) => ({
    speed: 4 + next() * 4,
    y: 1 + ((i * 0.37) % 1) * Math.max(1, gap - 5),
    phase: (i / (phone ? 3 : 6)) * (cols + 20),
    flap: 4 + next() * 2,
    way: i % 3 === 0 ? -1 : 1,
  }));
  const stars = twinkle(stage, phone ? 14 : 36, rows - gap, 5);
  const wide = Math.min(14, side / 2 - 0.5);
  const inset = Math.round(cols * 0.085);
  const lamps = phone ? [] : [pumpkin(stage, inset, wide, 0), pumpkin(stage, cols - 1 - inset, wide, 2)];
  const moon = clamp((gap - 2) / 2, 2.2, 4);
  const moonX = cols * (phone ? 0.68 : 0.76);
  return (time) => {
    stars(time);
    for (let y = 0; y <= moon * 2 + 1; y++) {
      for (let x = Math.floor(moonX - moon * 2); x <= moonX + moon * 2; x++) {
        const far = Math.hypot((x - moonX) / (moon * 2), (y - moon - 0.5) / moon);
        if (far < 1) stage.shade(x, y, far > 0.8 ? 0.5 : (x * 3 + y * 5) % 7 === 0 ? 0.3 : 0.12, far > 0.8 ? "muted" : "quiet");
      }
    }
    for (const lamp of lamps) lamp(time);
    if (phone) {
      for (const [x, phase] of [[1, 0], [cols - SMALL_PUMPKIN[0].length - 1, 2]]) {
        const top = rows - SMALL_PUMPKIN.length;
        stage.sprite(x, top, SMALL_PUMPKIN, "ink");
        const face: Tone = Math.sin(time * 5 + phase) > -0.8 ? "accent" : "muted";
        stage.put(x + 4, top + 2, "A", face);
        stage.put(x + 10, top + 2, "A", face);
        for (let i = 0; i < 6; i++) stage.put(x + 4 + i, top + 4, i % 2 ? "/" : "\\", face);
      }
    }
    for (const bat of bats) {
      const span = cols + 20;
      const x = ((((time * bat.speed * bat.way + bat.phase) % span) + span) % span) - 10;
      const y = bat.y + Math.sin(time * 1.2 + bat.phase) * 1.2;
      stage.sprite(x, Math.max(0, y), BAT[Math.sin(time * bat.flap + bat.phase) > 0 ? 0 : 1], "ink");
    }
  };
};

export const EVENT_ART: Record<HeroEvent, EventArt> = {
  christmas,
  "lunar-new-year": lunarNewYear,
  valentine,
  ramadan,
  eid,
  easter,
  halloween,
};
