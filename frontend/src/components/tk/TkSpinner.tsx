import { useEffect, useState } from "react";
import { useReducedMotion } from "../../lib/tk/reducedMotion";
import { loaderFrames, spinnerFrames } from "../../lib/tk/spinners";

function useFrame(count: number, ms: number): number {
  const reduced = useReducedMotion();
  const [frame, setFrame] = useState(0);
  useEffect(() => {
    if (reduced) return;
    const id = setInterval(() => setFrame((f) => (f + 1) % count), ms);
    return () => clearInterval(id);
  }, [count, ms, reduced]);
  return reduced ? -1 : frame % count;
}

/** The bare mark, for a control whose own text already says it is busy. */
export function TkSpinnerMark({ className = "" }: { className?: string }) {
  const frame = useFrame(spinnerFrames.length, 150);
  return (
    <span aria-hidden="true" className={`whitespace-pre font-mono ${className}`}>
      {spinnerFrames[frame] ?? "[■■■]"}
    </span>
  );
}

/** Brand-neutral loading mark; `label` is what a screen reader announces. */
export function TkSpinner({ label, className = "" }: { label: string; className?: string }) {
  return (
    <span role="status" className={className}>
      <TkSpinnerMark />
      <span className="sr-only">{label}</span>
    </span>
  );
}

const LOADER = loaderFrames(["tok", "en", "izi", "ng"]);

/** Loading line for the public pages: "tokenizing" typed token by token. */
export function TkLoader({ label, className = "" }: { label: string; className?: string }) {
  const frame = useFrame(LOADER.length, 280);
  return (
    <p role="status" className={`font-mono text-[13px] text-[var(--muted)] ${className}`}>
      <span aria-hidden="true">{LOADER[frame] ?? LOADER.at(-1)}…</span>
      <span className="sr-only">{label}</span>
    </p>
  );
}
