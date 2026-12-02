import { useLayoutEffect } from "react";

const TK_CLASS = "tk-root";

interface ClassTarget {
  classList: { add(name: string): void; remove(name: string): void };
}

export function setTkScope(target: ClassTarget, active: boolean): void {
  if (active) target.classList.add(TK_CLASS);
  else target.classList.remove(TK_CLASS);
}

/**
 * Applies the tk style (styles/tk.css) while the calling page is mounted. The
 * class sits on <body> so Radix menus and dialogs, which render there, get it.
 */
export function useTkScope(): void {
  useLayoutEffect(() => {
    setTkScope(document.body, true);
    return () => setTkScope(document.body, false);
  }, []);
}
