// The portal's charts, drawn in characters. The area and pie charts are
// adapted from asciicn (asciicn.sumak.dev), with the portal's colours and CSS
// instead of its animation library. Screen readers get a table of the values.

import { memo, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { condense, niceTick, pie, plot, sliceAt, sparkline, type FillCell, type PlotLayer } from "../../lib/tk/asciiCharts";

export interface ChartSeries {
  label: string;
  data: number[];
  /** A CSS colour. */
  color: string;
}

const CHART =
  "block font-mono text-[14px] whitespace-pre tabular-nums focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 focus-visible:ring-offset-4 focus-visible:ring-offset-canvas";

// Lifting a finger also counts as leaving; the tapped value stays on show.
const leftByMouse = (e: PointerEvent) => e.pointerType === "mouse";

/** Arrow keys, Home and End move through `count` items; Escape clears. */
function useCursor(count: number, start: number) {
  const [cursor, setCursor] = useState<number | null>(null);
  const onKeyDown = (e: KeyboardEvent) => {
    const current = cursor ?? start;
    const first = cursor === null;
    const moves: Record<string, number | null> = {
      ArrowLeft: first ? start : Math.max(0, current - 1),
      ArrowRight: first ? start : Math.min(count - 1, current + 1),
      Home: 0,
      End: count - 1,
      Escape: null,
    };
    if (!(e.key in moves) || (e.key === "Escape" && first)) return;
    e.preventDefault();
    setCursor(moves[e.key]);
  };
  // Fewer days can arrive while a later one is selected.
  return { cursor: cursor !== null && cursor < count ? cursor : null, setCursor, onKeyDown };
}

function ValueTable({ label, head, rows }: { label: string; head: string[]; rows: string[][] }) {
  return (
    <div className="sr-only">
      <table aria-label={label}>
        <thead>
          <tr>{head.map((h) => <th key={h} scope="col">{h}</th>)}</tr>
        </thead>
        <tbody>
          {rows.map(([name, ...values]) => (
            <tr key={name}>
              <th scope="row">{name}</th>
              {values.map((v, i) => <td key={i}>{v}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Rows are exactly 1em tall, so `_` meets the stroke and fill of the next row.
function Rows({ rows }: { rows: string[] }) {
  return rows.map((row, i) => <div key={i} className="h-[1em] overflow-hidden leading-none">{row}</div>);
}

function FillRow({ cells }: { cells: (FillCell | null)[] }) {
  // Only clipped cells need an element of their own; the rest are plain text.
  const parts: (string | FillCell)[] = [];
  for (const cell of cells) {
    const last = parts.at(-1);
    if (cell?.clip) parts.push(cell);
    else if (typeof last === "string") parts[parts.length - 1] = last + (cell?.char ?? " ");
    else parts.push(cell?.char ?? " ");
  }
  return (
    <div className="h-[1em] overflow-hidden leading-none">
      {parts.map((part, i) =>
        typeof part === "string" ? part : (
          <span key={i} className="inline-block align-top" style={{ clipPath: part.clip }}>{part.char}</span>
        ),
      )}
    </div>
  );
}

/** Kept apart from the cursor, so moving it does not redraw the areas. */
const Areas = memo(function Areas({ layers, colors }: { layers: PlotLayer[]; colors: string }) {
  const color = colors.split("|");
  return (
    <div className="tk-chart-draw grid *:[grid-area:1/1]">
      {layers.map((layer, i) => (
        <div key={`fill-${i}`} className="opacity-70" style={{ color: color[i] }}>
          {layer.fill.map((cells, y) => <FillRow key={y} cells={cells} />)}
        </div>
      ))}
      {layers.map((layer, i) => (
        <div key={`line-${i}`} style={{ color: color[i] }}><Rows rows={layer.line} /></div>
      ))}
    </div>
  );
});

/**
 * Stacked areas from 0, as wide as their container. The top line is the
 * total. The line above the plot is the legend and the values of the last
 * point, or of the one under the pointer or picked with the arrow keys.
 */
export function AsciiAreaChart({ label, labels, series, format, height = 16 }: {
  label: string;
  labels: string[];
  series: ChartSeries[];
  format: (value: number) => string;
  height?: number;
}) {
  const count = labels.length;
  const { cursor, setCursor, onKeyDown } = useCursor(count, count - 1);
  const [cols, setCols] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);
  const axisRef = useRef<HTMLDivElement>(null);
  const probeRef = useRef<HTMLSpanElement>(null);

  useLayoutEffect(() => {
    const root = rootRef.current;
    const axis = axisRef.current;
    const probe = probeRef.current;
    if (!root || !axis || !probe) return;
    // Also fires when the web font arrives or the axis labels get wider.
    const observer = new ResizeObserver(() => {
      const ch = probe.getBoundingClientRect().width / 10;
      setCols(Math.max(4, Math.floor((root.clientWidth - axis.offsetWidth) / ch)));
    });
    [root, axis, probe].forEach((el) => observer.observe(el));
    return () => observer.disconnect();
  }, []);

  const { layers, max } = useMemo(() => {
    const sums = series.map((_, k) =>
      labels.map((_, i) => series.slice(0, k + 1).reduce((sum, s) => sum + (s.data[i] ?? 0), 0)),
    );
    const top = Math.max(0, ...sums.flat()) || 1;
    return { layers: plot(sums, cols, height, top), max: top };
  }, [series, labels, cols, height]);

  const middle = Math.floor((height - 1) / 2);
  const ticks = new Map([
    [0, format(niceTick(max, max, 3))],
    [middle, format(niceTick(max * (1 - middle / (height - 1)), max, 2))],
    [height - 1, format(0)],
  ]);
  const pad = Math.max(...[...ticks.values()].map((t) => t.length));
  const yAxis = Array.from({ length: height }, (_, r) => (ticks.has(r) ? `${ticks.get(r)!.padStart(pad)} ┤` : `${" ".repeat(pad)} │`));

  const left = (i: number) => `${(((count > 1 ? Math.round((i / (count - 1)) * (cols - 1)) : 0) + 0.5) / cols) * 100}%`;
  const xCount = Math.min(count, Math.max(2, Math.floor(cols / 14)));
  const xTicks = Array.from({ length: xCount }, (_, j) => Math.round((j * (count - 1)) / Math.max(1, xCount - 1)));

  const scrub = (e: PointerEvent<HTMLDivElement>) => {
    const box = e.currentTarget.getBoundingClientRect();
    const x = ((e.clientX - box.left) / box.width) * cols - 0.5;
    setCursor(Math.min(count - 1, Math.max(0, Math.round((x / Math.max(1, cols - 1)) * (count - 1)))));
  };

  const shown = cursor ?? count - 1;
  return (
    <div
      ref={rootRef}
      role="group"
      aria-label={`${label}. Use the arrow keys to read each day.`}
      tabIndex={0}
      onKeyDown={onKeyDown}
      onBlur={() => setCursor(null)}
      className={`${CHART} relative w-full contain-inline-size`}
    >
      <div aria-hidden="true" className="mb-3 flex flex-wrap gap-x-[2ch] text-[13px]">
        <span className="text-fg-muted">{labels[shown]}</span>
        {series.map((s) => (
          <span key={s.label} className="text-fg-muted">
            <span style={{ color: s.color }}>■</span> {s.label} <span className="text-fg">{format(s.data[shown] ?? 0)}</span>
          </span>
        ))}
      </div>
      <div aria-hidden="true" className="grid w-fit grid-cols-[auto_auto] text-fg-muted">
        <div ref={axisRef}><Rows rows={yAxis} /></div>
        <div
          className="relative touch-pan-y"
          onPointerMove={scrub}
          onPointerDown={scrub}
          onPointerLeave={(e) => leftByMouse(e) && setCursor(null)}
        >
          <Areas layers={layers} colors={series.map((s) => s.color).join("|")} />
          {cursor !== null && (
            <div className="pointer-events-none absolute inset-y-0 -translate-x-1/2 text-fg" style={{ left: left(cursor) }}>
              <Rows rows={Array(height).fill("┊")} />
            </div>
          )}
        </div>
        <div><Rows rows={[`${" ".repeat(pad + 1)}└`]} /></div>
        <div><Rows rows={["─".repeat(cols)]} /></div>
        <div />
        <div className="relative h-[1.5em] text-[12px]">
          {xTicks.map((i, j) => (
            <span
              key={i}
              className={`absolute top-1 ${j === 0 ? "" : j === xTicks.length - 1 ? "-translate-x-full" : "-translate-x-1/2"}`}
              style={{ left: j === 0 ? 0 : j === xTicks.length - 1 ? "100%" : left(i) }}
            >
              {labels[i]}
            </span>
          ))}
        </div>
      </div>
      <span ref={probeRef} aria-hidden="true" className="invisible absolute left-0 top-0">──────────</span>
      <ValueTable
        label={label}
        head={["Day", ...series.map((s) => s.label)]}
        rows={labels.map((name, i) => [name, ...series.map((s) => format(s.data[i] ?? 0))])}
      />
      <p aria-live="polite" className="sr-only">
        {cursor !== null && `${labels[cursor]}: ${series.map((s) => `${s.label} ${format(s.data[cursor] ?? 0)}`).join(", ")}`}
      </p>
    </div>
  );
}

const PIE_WIDTH = 20;
const PIE_HOLE = 0.62;

/** A ring with its total in the middle, and a legend with each part's share. */
export function AsciiPieChart({ label, unit, data, format }: {
  label: string;
  /** What the total counts, such as "tokens". */
  unit: string;
  data: { label: string; value: number; color: string }[];
  format: (value: number) => string;
}) {
  const { cursor: active, setCursor: setActive, onKeyDown } = useCursor(data.length, 0);
  const total = data.reduce((sum, d) => sum + d.value, 0);
  const ring = useMemo(() => pie(data.map((d) => d.value), PIE_WIDTH, PIE_HOLE), [data]);
  const share = (value: number) => `${Math.round((value / (total || 1)) * 100)}%`;
  const fade = (i: number) => (active === null || active === i ? "" : "opacity-40");

  const hit = (e: PointerEvent<HTMLDivElement>) => {
    const box = e.currentTarget.getBoundingClientRect();
    const dx = (e.clientX - box.left) / box.width - 0.5;
    const dy = (e.clientY - box.top) / box.height - 0.5;
    const d = Math.hypot(dx, dy) * 2;
    setActive(d > 1 || d < PIE_HOLE ? null : sliceAt(ring.ends, (Math.atan2(dx, -dy) / (Math.PI * 2) + 1) % 1));
  };

  return (
    <div
      role="group"
      aria-label={`${label}. Use the arrow keys to read each part.`}
      tabIndex={0}
      onKeyDown={onKeyDown}
      onBlur={() => setActive(null)}
      className={`${CHART} relative flex flex-wrap items-center gap-x-8 gap-y-5`}
    >
      <div
        aria-hidden="true"
        className="relative grid shrink-0 leading-[1.2] *:[grid-area:1/1]"
        onPointerMove={hit}
        onPointerDown={hit}
        onPointerLeave={(e) => leftByMouse(e) && setActive(null)}
      >
        {ring.slices.map((rows, i) => (
          <div key={data[i].label} className={`transition-opacity ${fade(i)}`} style={{ color: data[i].color }}>
            {rows.map((row, y) => <div key={y} className="h-[1.2em]">{row}</div>)}
          </div>
        ))}
        <div className="pointer-events-none flex flex-col items-center justify-center">
          <span className="text-[16px] font-semibold text-fg">{format(active === null ? total : data[active].value)}</span>
          <span className="text-[12px] text-fg-muted">{active === null ? unit : data[active].label}</span>
        </div>
      </div>
      <ul aria-hidden="true" className="min-w-[200px] max-w-sm flex-1 divide-y divide-line text-[13px]">
        {data.map((d, i) => (
          <li
            key={d.label}
            className={`flex items-baseline gap-[1ch] py-2.5 transition-opacity ${fade(i)}`}
            onPointerEnter={() => setActive(i)}
            onPointerLeave={(e) => leftByMouse(e) && setActive(null)}
          >
            <span style={{ color: d.color }}>■</span>
            <span className="text-fg-muted">{d.label}</span>
            <span className="ml-auto text-fg">{format(d.value)}</span>
            <span className="w-[4ch] text-right text-fg-muted">{share(d.value)}</span>
          </li>
        ))}
      </ul>
      <ValueTable label={label} head={["Part", "Value", "Share"]} rows={data.map((d) => [d.label, format(d.value), share(d.value)])} />
      <p aria-live="polite" className="sr-only">
        {active !== null && `${data[active].label}: ${format(data[active].value)}, ${share(data[active].value)}`}
      </p>
    </div>
  );
}

const SPARK_POINTS = 16;

/** A one-line trend beside a figure that already gives the value. */
export function AsciiSparkline({ values, className = "" }: { values: number[]; className?: string }) {
  return (
    <span aria-hidden="true" className={`whitespace-pre font-mono ${className}`}>
      {sparkline(condense(values, SPARK_POINTS))}
    </span>
  );
}

// Wider than any bar; the box clips the rest.
const BAR_CELLS = 320;

/** A bar of block characters, `pct` percent full, as wide as its container.
 * `fill` is the background under the filled part; it must match the surface
 * the bar sits on so the track does not show through. */
export function AsciiBar({ pct, color = "text-link", className = "", fill = "bg-surface" }: { pct: number; color?: string; className?: string; fill?: string }) {
  return (
    <div aria-hidden="true" className={`relative h-[1em] min-w-0 overflow-hidden whitespace-pre font-mono text-[12px] leading-none ${className}`}>
      <span className="absolute inset-y-0 left-0 text-line-strong">{"░".repeat(BAR_CELLS)}</span>
      <span
        className={`absolute inset-y-0 left-0 overflow-hidden ${fill} ${color}`}
        style={{ width: `${Math.min(100, Math.max(0, pct))}%` }}
      >
        {"█".repeat(BAR_CELLS)}
      </span>
    </div>
  );
}
