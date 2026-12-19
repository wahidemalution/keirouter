import type { ReactNode } from "react";
import { TkLabel } from "./TkLabel";

/**
 * One ruled row of a public page's frame: the section label in the left
 * column, the content beside it (below it on phones), as on /model. `flush` content meets
 * the frame's lines, for tables and cell grids.
 */
export function TkSection({
  label,
  id,
  flush = false,
  children,
}: {
  label: string;
  id?: string;
  flush?: boolean;
  children: ReactNode;
}) {
  return (
    <section id={id} className="tk-row scroll-mt-(--tk-header) lg:grid lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
      {/* From 1024px the label stays in view until its row scrolls away. */}
      <div className="px-4 pt-8 lg:sticky lg:top-(--tk-header) lg:self-start lg:px-6 lg:pb-8">
        <TkLabel>{label}</TkLabel>
      </div>
      <div className={`min-w-0 lg:border-l lg:border-[var(--line)] ${flush ? "pt-4 lg:pt-0" : "px-4 pb-10 pt-4 lg:px-6 lg:py-8"}`}>
        {children}
      </div>
    </section>
  );
}

export function TkHeading({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <>
      <h2 className="tk-display text-[22px] leading-tight text-[var(--ink)]">{title}</h2>
      {children && <p className="mt-3 max-w-2xl text-[14px] leading-relaxed text-[var(--muted)]">{children}</p>}
    </>
  );
}

/** Label and value joined by dots, like an index page. */
export function TkFacts({ rows }: { rows: { label: string; value: string; note?: string }[] }) {
  return (
    <dl className="space-y-3">
      {rows.map((row) => (
        <div key={row.label} className="flex items-baseline gap-3">
          <dt className="text-[14px] text-[var(--muted)]">
            {row.label}
            {row.note && <span className="block text-[12px]">{row.note}</span>}
          </dt>
          <span className="min-w-4 flex-1 border-b border-dotted border-[var(--line-strong)]" aria-hidden="true" />
          <dd className="tk-display text-[22px] tabular-nums text-[var(--ink)]">{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** Ordered steps drawn as a directory tree. */
export function TkSteps({ steps }: { steps: { title: string; body: string }[] }) {
  return (
    <ol>
      {steps.map((step, i) => {
        const last = i === steps.length - 1;
        return (
          <li key={step.title} className="flex gap-3">
            <span className="flex shrink-0 flex-col whitespace-pre font-mono text-[14px] leading-6 text-[var(--muted)]" aria-hidden="true">
              {last ? "└──" : "├──"}
              {!last && <span className="ml-[0.5ch] flex-1 -translate-x-1/2 border-l border-current" style={{ width: 0 }} />}
            </span>
            <div className={last ? "" : "pb-6"}>
              <h3 className="text-[14px] font-semibold leading-6 text-[var(--ink)]">
                <span className="mr-2 font-mono text-[var(--green)]" aria-hidden="true">0{i + 1}</span>
                {step.title}
              </h3>
              <p className="mt-1 text-[14px] leading-relaxed text-[var(--muted)]">{step.body}</p>
            </div>
          </li>
        );
      })}
    </ol>
  );
}

/**
 * The row under a page's hero: the title with the intro right below it.
 * `children`, such as buttons or a status, sit at the right from 1024px and
 * below the intro on smaller screens.
 */
export function TkIntro({
  id,
  title,
  intro,
  label = "tentang",
  children,
}: {
  id?: string;
  title: ReactNode;
  intro: string;
  label?: string;
  children?: ReactNode;
}) {
  return (
    <TkSection label={label} id={id}>
      <div className="flex flex-col gap-6 lg:flex-row lg:items-center lg:justify-between lg:gap-10">
        <div className="max-w-xl">
          <h1 className="tk-display text-[26px] leading-tight text-[var(--ink)] lg:text-[30px]">{title}</h1>
          <p className="mt-3 text-[14px] leading-relaxed text-[var(--muted)]">{intro}</p>
        </div>
        {children && <div className="shrink-0">{children}</div>}
      </div>
    </TkSection>
  );
}

/** The opening row of a page without a hero, with a fact at the right. */
export function TkPageHead({ title, aside }: { title: string; aside: ReactNode }) {
  return (
    <header className="flex flex-col gap-4 px-4 py-8 lg:flex-row lg:items-end lg:justify-between lg:px-6 lg:py-12">
      <h1 className="tk-display text-[28px] leading-tight text-[var(--ink)] sm:text-[44px]">{title}</h1>
      <div className="shrink-0 text-[13px] text-[var(--muted)]">{aside}</div>
    </header>
  );
}
