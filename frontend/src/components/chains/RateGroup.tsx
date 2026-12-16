import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";

// RateGroup names the unit once in a legend so the four per-1M fields can use
// short labels and sit two to a row in the narrow step inspector.
export function RateGroup({ legend, children }: { legend: string; children: ReactNode }) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-1.5 text-[12px] text-fg-muted">{legend}</legend>
      <div className="grid grid-cols-2 gap-2">{children}</div>
    </fieldset>
  );
}

// SyntaxHelp holds reference text that is needed now and then, not on every
// edit, so it stays one line until opened.
export function SyntaxHelp({ summary, children }: { summary: string; children: ReactNode }) {
  return (
    <details className="group mt-1.5 text-[12px] leading-5 text-fg-muted">
      <summary className="inline-flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md px-1 font-medium text-fg-muted hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 sm:min-h-7 [&::-webkit-details-marker]:hidden">
        <ChevronRight className="h-3.5 w-3.5 shrink-0 transition-transform group-open:rotate-90 motion-reduce:transition-none" strokeWidth={1.75} aria-hidden="true" />
        {summary}
      </summary>
      <div className="mt-1 space-y-1.5 pl-5">{children}</div>
    </details>
  );
}
