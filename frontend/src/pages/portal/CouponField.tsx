import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useId } from "react";
import { Ticket, X } from "lucide-react";
import { Button } from "../../components/ui";
import { TkSpinnerMark } from "../../components/tk/TkSpinner";

/** Coupon code input with a "check" button and the check result. */
export function CouponField({
  value,
  onChange,
  applied,
  error,
  checking,
  disabled,
  onCheck,
  onClear,
}: {
  value: string;
  onChange: (v: string) => void;
  /** The coupon in use and what it gives, in a few words. */
  applied: { code: string; benefit: string } | null;
  error: string | null;
  checking: boolean;
  disabled: boolean;
  onCheck: () => void;
  onClear: () => void;
}) {
  usePublicLanguage();
  const inputId = useId();
  const msgId = useId();
  if (applied) {
    return (
      <div className="flex items-center justify-between gap-3 rounded-xl border border-ok/30 bg-ok/10 px-3.5 py-2.5" role="status">
        <div className="flex min-w-0 items-center gap-2 text-[13px] text-fg">
          <Ticket className="h-4 w-4 shrink-0 text-ok" strokeWidth={1.75} aria-hidden="true" />
          <span className="min-w-0 [overflow-wrap:anywhere]">
            {copy("Kupon ", "Coupon ")}<span className="font-mono font-medium">{applied.code}</span> {copy("terpasang:", "applied:")}{" "}
            {applied.benefit}
          </span>
        </div>
        <button
          type="button"
          onClick={onClear}
          aria-label={copy("Hapus kupon", "Remove coupon")}
          className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded text-fg-muted hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </div>
    );
  }
  return (
    <div className="space-y-1.5">
      <label htmlFor={inputId} className="text-[13px] font-medium text-fg">
        {copy("Kode kupon ", "Coupon code ")}<span className="font-normal text-fg-muted">{copy("(opsional)", "(optional)")}</span>
      </label>
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          onCheck();
        }}
      >
        <input
          id={inputId}
          value={value}
          onChange={(e) => onChange(e.target.value.toUpperCase())}
          placeholder={copy("KODEKUPON", "COUPONCODE")}
          maxLength={32}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
          aria-invalid={!!error}
          aria-describedby={error ? msgId : undefined}
          className="h-9 min-w-0 flex-1 rounded-lg border border-input bg-surface px-3 font-mono text-[13px] uppercase text-fg placeholder:text-fg-faint focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:opacity-60"
        />
        <Button type="submit" variant="secondary" disabled={disabled || checking}>
          {checking ? <TkSpinnerMark /> : null}
          {copy("Cek", "Apply")}</Button>
      </form>
      {error && (
        <p id={msgId} role="alert" className="text-[12.5px] text-bad">
          {error}
        </p>
      )}
    </div>
  );
}
