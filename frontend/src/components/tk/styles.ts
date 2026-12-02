// Class names shared by the public pages' links and buttons.
export const FOCUS =
  "focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--green)] focus-visible:ring-offset-2 focus-visible:ring-offset-[var(--bg)]";
export const PRIMARY = `inline-flex min-h-11 items-center justify-center border border-[var(--action)] bg-[var(--action)] px-5 py-2 text-center text-[14px] font-semibold text-[var(--action-fg)] no-underline transition-opacity hover:opacity-90 active:opacity-75 ${FOCUS}`;
export const SECONDARY = `inline-flex min-h-11 items-center justify-center border border-[var(--line-strong)] px-5 py-2 text-center text-[14px] text-[var(--ink)] no-underline transition-colors hover:border-[var(--ink)] hover:bg-[var(--paper)] active:bg-[var(--soft)] ${FOCUS}`;
export const DISABLED =
  "inline-flex min-h-11 cursor-not-allowed items-center justify-center border border-[var(--line)] bg-[var(--soft)] px-5 py-2 text-[14px] text-[var(--muted)]";
