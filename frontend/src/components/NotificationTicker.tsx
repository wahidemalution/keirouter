// Announcements as running text, under the public and portal headers. It shows
// a short version of each; an item that links nowhere opens the full list.

import { useEffect, useRef, useState, type CSSProperties, type FocusEvent, type MouseEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { fetchPublicNotifications, type LandingNotification } from "../lib/publicApi";
import { safeHref } from "../lib/sanitizeHtml";
import { usePublicLanguage } from "../lib/publicLanguage";
import { announcementKey, clipText, htmlToText, localizeAnnouncement, parseClosed, tickerPlan } from "../lib/ticker";
import { MAX_NOTIFICATIONS } from "./NotificationPopup";
import { TkLabel } from "./tk/TkLabel";

const MAX_BODY = 140;

// Shared by the public pages and the portal: closed on one, closed on both.
const CLOSED_STORAGE_KEY = "keirouter-announcements-closed";

function storedClosed(): string[] {
  try {
    return parseClosed(localStorage.getItem(CLOSED_STORAGE_KEY));
  } catch {
    return [];
  }
}

const FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--green)]";
const ITEM = `group flex h-11 items-center gap-2.5 whitespace-nowrap px-5 text-[13px] text-[var(--muted)] no-underline active:bg-[var(--soft)] ${FOCUS}`;

// A mouse press must not focus the item: Escape, which closes the popup, would
// turn that into keyboard focus, and the text would stay stopped.
const keepFocus = (event: MouseEvent) => event.preventDefault();

function Item({ item, onOpen, repeat }: { item: LandingNotification; onOpen: () => void; repeat: boolean }) {
  const href = item.href ? safeHref(item.href) : null;
  const tabIndex = repeat ? -1 : undefined;
  const content = (
    <>
      {item.tag && (
        <span className="bg-[var(--tag-bg)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--tag-ink)]">{item.tag}</span>
      )}
      <span className="font-semibold text-[var(--ink)] group-hover:underline">{htmlToText(item.title)}</span>
      <span>{clipText(htmlToText(item.body), MAX_BODY)}</span>
    </>
  );
  return href ? (
    <a href={href} target="_blank" rel="noopener noreferrer" tabIndex={tabIndex} onMouseDown={keepFocus} className={ITEM}>{content}</a>
  ) : (
    <button type="button" onClick={onOpen} tabIndex={tabIndex} onMouseDown={keepFocus} className={ITEM}>{content}</button>
  );
}

/**
 * `onOpen` shows the full list, for items that link nowhere. `framed` puts it
 * in the public pages' frame, with its label in the left column. Closed items
 * stay away until they change; new ones still run.
 */
export function NotificationTicker({
  onOpen, label = "Pengumuman", closeLabel = "Tutup pengumuman", framed = true,
}: {
  onOpen: () => void;
  label?: string;
  closeLabel?: string;
  framed?: boolean;
}) {
  const row = framed ? "tk-ticker-row tk-frame" : "tk-ticker-row";
  const { data, isLoading } = useQuery({ queryKey: ["public-notifications"], queryFn: fetchPublicNotifications });
  const language = usePublicLanguage();
  const [closed, setClosed] = useState(storedClosed);
  const latest = (data ?? []).slice(0, MAX_NOTIFICATIONS);
  const items = latest.filter((item) => !closed.includes(announcementKey(item)));
  const [sizes, setSizes] = useState({ run: 0, box: 0 });
  const boxRef = useRef<HTMLDivElement>(null);
  const runRef = useRef<HTMLUListElement>(null);
  const shown = items.length > 0;

  useEffect(() => {
    const box = boxRef.current;
    const run = runRef.current;
    if (!box || !run) return;
    // Also fires when the web font arrives and changes the run's width.
    const observer = new ResizeObserver(() => setSizes({ run: run.offsetWidth, box: box.clientWidth }));
    observer.observe(box);
    observer.observe(run);
    return () => observer.disconnect();
  }, [shown]);

  // Keyboard focus stops the track at its start (tk.css), so an item that had
  // scrolled away can be brought into view by scrolling the box.
  const reveal = (event: FocusEvent<HTMLElement>) => {
    const target = event.target;
    requestAnimationFrame(() => {
      if (target.matches(":focus-visible")) target.scrollIntoView({ block: "nearest", inline: "nearest" });
    });
  };
  const rewind = (event: FocusEvent<HTMLElement>) => {
    if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.scrollLeft = 0;
  };

  const close = () => {
    const keys = latest.map(announcementKey);
    try {
      localStorage.setItem(CLOSED_STORAGE_KEY, JSON.stringify(keys));
    } catch {
      /* storage unavailable: they stay closed on this page only */
    }
    setClosed(keys);
  };

  // The row holds its height while loading, so the page does not jump. After
  // closing one, there is most likely nothing to wait for.
  if (!shown) return isLoading && closed.length === 0 ?<div className={row} aria-hidden="true" /> : null;

  const { copies, seconds } = tickerPlan(sizes.run, sizes.box);
  return (
    <section aria-label={label} className={`${row} flex`}>
      {framed && (
        <div className="hidden w-(--tk-rail) shrink-0 items-center px-6 lg:flex">
          <TkLabel>info</TkLabel>
        </div>
      )}
      <div
        ref={boxRef}
        className={`tk-ticker ${framed ? "lg:border-l lg:border-[var(--line)]" : ""}`}
        onFocus={reveal}
        onBlur={rewind}
      >
        <div
          className="tk-ticker-track"
          style={{ "--run": `${sizes.run}px`, "--seconds": `${seconds}s` } as CSSProperties}
        >
          {Array.from({ length: copies }, (_, copy) => (
            <ul
              key={copy}
              ref={copy === 0 ? runRef : undefined}
              // Repeats only fill the row, so they are not read or tabbed to.
              // They stay clickable: at any moment one may be the one in view.
              aria-hidden={copy > 0 || undefined}
              data-copy={copy > 0 || undefined}
              className="flex shrink-0"
            >
              {items.map((item) => (
                <li key={item.id} className="flex items-center">
                  <Item item={localizeAnnouncement(item, language)} onOpen={onOpen} repeat={copy > 0} />
                  <span className="text-[var(--line-strong)]" aria-hidden="true">│</span>
                </li>
              ))}
            </ul>
          ))}
        </div>
      </div>
      <button
        type="button"
        onClick={close}
        aria-label={closeLabel}
        title={closeLabel}
        className={`group flex w-(--tk-end) shrink-0 items-center justify-center border-l border-[var(--line)] hover:bg-[var(--paper)] active:bg-[var(--soft)] ${FOCUS}`}
      >
        <span className="flex h-6 w-6 items-center justify-center bg-bad text-[var(--tk-paper)] transition-opacity group-hover:opacity-85">
          <X className="h-4 w-4" strokeWidth={2.25} aria-hidden="true" />
        </span>
      </button>
    </section>
  );
}
