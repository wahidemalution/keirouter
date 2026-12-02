import type { ReactNode } from "react";

/** Prompt-style section label. Not a heading: pair it with a real one. */
export function TkLabel({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <p className={`font-mono text-[13px] text-[var(--tk-muted)] ${className}`}>
      <span aria-hidden="true">$ </span>
      {children}
    </p>
  );
}
