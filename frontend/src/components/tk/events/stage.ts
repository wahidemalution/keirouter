import type { Palette } from "ascii-things";

export type Tone = "quiet" | "faint" | "muted" | "ink" | "accent";

/** What an event draws on: a grid of characters sized to the hero. */
export interface Stage {
  cols: number;
  rows: number;
  phone: boolean;
  /** Free rows above and below the letters, and free columns beside them. */
  gap: number;
  side: number;
  /** One character in a cell. A space hides what is behind it. */
  put(x: number, y: number, char: string, tone: Tone): void;
  /** Lines of text. Spaces outside a line's ends stay transparent. */
  sprite(x: number, y: number, lines: string[], tone: Tone): void;
  /** A shaded cell, from 0 (nearly empty) to 1 (dense). */
  shade(x: number, y: number, level: number, tone?: Tone): void;
  /** A character between cells and behind the grid, for smooth movement. */
  float(x: number, y: number, char: string, tone: Tone): void;
}

/** Prepares an event for a stage and returns what draws it at a time in seconds. */
export type EventArt = (stage: Stage) => (time: number) => void;

const FRAME_MS = 1000 / 15;
const RAMP = ".:-=+*#%";

export const clamp = (value: number, low = 0, high = 1) => Math.min(high, Math.max(low, value));

export function random(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state * 48271) % 2147483647;
    return state / 2147483647;
  };
}

/** Small characters that blink in place. */
export function twinkle(stage: Stage, count: number, bottom: number, seed: number) {
  const next = random(seed);
  const stars = Array.from({ length: count }, () => [next() * stage.cols, next() * bottom, next() * 6.28, 0.5 + next()]);
  return (time: number) => {
    for (const [x, y, phase, speed] of stars) {
      const glow = Math.sin(time * speed + phase);
      if (glow > -0.4) stage.float(x, y, glow > 0.8 ? "*" : glow > 0.3 ? "+" : "·", glow > 0.3 ? "muted" : "quiet");
    }
  };
}

/** A crescent open towards the left (-1) or the right (1). */
export function crescent(stage: Stage, cx: number, cy: number, radius: number, open: -1 | 1) {
  for (let y = Math.floor(cy - radius); y <= Math.ceil(cy + radius); y++) {
    for (let x = Math.floor(cx - radius * 2); x <= Math.ceil(cx + radius * 2); x++) {
      const outer = Math.hypot((x - cx) / (radius * 2), (y - cy) / radius);
      const inner = Math.hypot((x - cx - open * radius * 0.85) / (radius * 1.8), (y - cy) / (radius * 0.86));
      if (outer < 1 && inner > 1) stage.shade(x, y, clamp(0.55 + (inner - 1) * 0.8), "ink");
    }
  }
}

/**
 * Runs an event on a canvas. It draws only while on screen in a visible tab,
 * and one still frame while paused or under reduced motion.
 */
export function createEventScene(art: EventArt, canvas: HTMLCanvasElement, setup: { palette: Palette; fontFamily: string }) {
  const ctx = canvas.getContext("2d");
  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)");
  let colors = tones(setup.palette);
  let width = 0;
  let height = 0;
  let size = 10;
  let cols = 0;
  let rows = 0;
  let chars: string[] = [];
  let inks: Tone[] = [];
  let drawEvent: (time: number) => void = () => {};
  let onScreen = true;
  let paused = false;
  let frame = 0;
  let last = 0;
  // Not 0, so a still frame already has things under way.
  let time = 4;

  const put = (x: number, y: number, char: string, tone: Tone) => {
    const column = Math.round(x);
    const row = Math.round(y);
    if (column < 0 || row < 0 || column >= cols || row >= rows) return;
    chars[row * cols + column] = char;
    inks[row * cols + column] = tone;
  };

  const draw = () => {
    if (!ctx || !cols) return;
    const cell = width / cols;
    const line = height / rows;
    chars.fill("");
    ctx.clearRect(0, 0, width, height);
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.font = `${Math.max(size, 11)}px ${setup.fontFamily}`;
    drawEvent(time);
    ctx.font = `${size}px ${setup.fontFamily}`;
    for (let i = 0; i < chars.length; i++) {
      if (!chars[i]) continue;
      const x = (i % cols) * cell;
      const y = Math.floor(i / cols) * line;
      ctx.clearRect(x, y, cell, line);
      if (chars[i] === " ") continue;
      ctx.fillStyle = colors[inks[i]];
      ctx.fillText(chars[i], x + cell / 2, y + line / 2);
    }
  };

  const step = (now: number) => {
    frame = requestAnimationFrame(step);
    if (now - last < FRAME_MS) return;
    // A long gap is a pause, not time to catch up on.
    time += Math.min(now - last, 100) / 1000;
    last = now;
    draw();
  };

  const run = () => {
    cancelAnimationFrame(frame);
    if (onScreen && !paused && !document.hidden && !reduced.matches) frame = requestAnimationFrame(step);
  };

  const resize = () => {
    const ratio = Math.min(window.devicePixelRatio || 1, 2);
    width = canvas.clientWidth;
    height = canvas.clientHeight;
    if (!width || !height) return;
    canvas.width = Math.round(width * ratio);
    canvas.height = Math.round(height * ratio);
    ctx?.setTransform(ratio, 0, 0, ratio, 0, 0);
    const phone = width < 640;
    size = phone ? 7 : Math.min(11, width * 0.0095, height / 30);
    cols = Math.floor(width / (size * 0.6));
    rows = Math.floor(height / (size * 1.2));
    chars = new Array<string>(cols * rows).fill("");
    inks = new Array<Tone>(cols * rows).fill("quiet");

    const letters = [...(canvas.parentElement?.querySelectorAll<HTMLElement>(".tk-letters") ?? [])].find((el) => el.offsetHeight);
    const gap = Math.floor(((height - (letters?.offsetHeight ?? 0)) / 2 / height) * rows);
    const side = Math.floor(((width - (letters?.offsetWidth ?? 0)) / 2 / width) * cols);
    drawEvent = art({
      cols,
      rows,
      phone,
      gap,
      side,
      put,
      sprite(x, y, lines, tone) {
        lines.forEach((text, row) => {
          const start = text.search(/\S/);
          for (let i = Math.max(start, 0); i < text.trimEnd().length; i++) put(x + i, y + row, text[i], tone);
        });
      },
      shade(x, y, level, tone) {
        const char = RAMP[Math.min(RAMP.length - 1, Math.floor(clamp(level) * RAMP.length))];
        put(x, y, char, tone ?? (level > 0.7 ? "ink" : level > 0.4 ? "muted" : "quiet"));
      },
      float(x, y, char, tone) {
        if (!ctx) return;
        ctx.fillStyle = colors[tone];
        ctx.fillText(char, ((x + 0.5) * width) / cols, ((y + 0.5) * height) / rows);
      },
    });
    draw();
  };

  const sizes = new ResizeObserver(resize);
  sizes.observe(canvas);
  const visible = new IntersectionObserver(([entry]) => {
    onScreen = entry.isIntersecting;
    run();
  });
  visible.observe(canvas);
  document.addEventListener("visibilitychange", run);
  reduced.addEventListener("change", run);
  resize();
  run();

  return {
    resize,
    setOptions(options: { palette: Palette }) {
      colors = tones(options.palette);
      draw();
    },
    pause() {
      paused = true;
      run();
    },
    resume() {
      paused = false;
      run();
    },
    destroy() {
      cancelAnimationFrame(frame);
      sizes.disconnect();
      visible.disconnect();
      document.removeEventListener("visibilitychange", run);
      reduced.removeEventListener("change", run);
    },
  };
}

function tones(palette: Palette): Record<Tone, string> {
  const [quiet, faint, muted, , ink] = palette.fish;
  return { quiet, faint, muted, ink, accent: palette.eye };
}
