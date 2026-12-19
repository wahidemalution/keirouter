// Menu of the public pages and the portal's sign-in page. Colours come from
// styles/tk.css, under .landing-root or .tk-portal.

import type { ReactNode } from "react";
import { Boxes, Coins, Gift, Home, Moon, Send, Server, Sun, type LucideIcon } from "lucide-react";
import { TkLogo } from "./tk/TkLogo";
import { publicCopy, type PublicLanguage } from "../lib/publicLanguage";
import { SHOW_HOSTING } from "../lib/publicFlags";

export const TELEGRAM_URL = "https://t.me/+F2C4PaeMgv1hYjE1";

const tabs = (language: PublicLanguage): { id: string; label: string; href: string; icon: LucideIcon }[] => {
  const { t } = publicCopy(language);
  return [
    { id: "overview", label: t("Beranda", "Home"), href: "/", icon: Home },
    { id: "models", label: t("Model", "Models"), href: "/model", icon: Boxes },
    { id: "tokens", label: t("Token", "Tokens"), href: "/token-pack", icon: Coins },
    ...(SHOW_HOSTING ? [{ id: "hosting", label: "9router", href: "/9router", icon: Server }] : []),
    { id: "bansos", label: t("Bansos", "Free API"), href: "/bansos", icon: Gift },
    { id: "telegram", label: "Telegram", href: TELEGRAM_URL, icon: Send },
  ];
};

// Cells touch the frame's lines, so the focus ring is drawn inside them.
export const CELL_FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--green)]";
const CELL = `font-mono flex h-14 items-center justify-center border-l border-[var(--line)] no-underline transition-colors active:bg-[var(--soft)] ${CELL_FOCUS}`;

export const externalProps = (href: string) =>
  href.startsWith("http") ? { target: "_blank", rel: "noopener noreferrer" } : {};

/** The header row. `active` is a TABS id, or "portal" on the sign-in page. */
export function PublicNavBar({
  active,
  theme,
  onToggleTheme,
  brand,
  language = "id",
  onToggleLanguage,
}: {
  active: string;
  theme: "light" | "dark";
  onToggleTheme: () => void;
  brand?: ReactNode;
  language?: PublicLanguage;
  onToggleLanguage?: () => void;
}) {
  const { t } = publicCopy(language);
  const themeLabel = theme === "dark" ? t("Mode terang", "Light mode") : t("Mode gelap", "Dark mode");
  return (
    <div className="tk-frame flex">
      <a href="/" className={`flex h-14 min-w-0 flex-1 items-center gap-2.5 px-4 no-underline lg:w-(--tk-rail) lg:flex-none lg:px-6 ${CELL_FOCUS}`}>
        {brand ?? (
          <>
            <TkLogo size={32} className="text-[var(--ink)]" />
            <strong className="tk-display truncate text-[15px] text-[var(--ink)] max-[339px]:sr-only sm:text-[17px]">Tokenizer</strong>
          </>
        )}
      </a>
      <nav className="hidden flex-1 lg:flex" aria-label={t("Navigasi utama", "Main navigation")}>
        {tabs(language).map((tab) => (
          <a
            key={tab.id}
            href={tab.href}
            aria-current={active === tab.id ? "page" : undefined}
            {...externalProps(tab.href)}
            className={`flex-1 px-2 text-[13px] ${CELL} ${
              active === tab.id
                ? "bg-[var(--ink)] font-semibold text-[var(--bg)]"
                : "text-[var(--muted)] hover:bg-[var(--paper)] hover:text-[var(--ink)]"
            }`}
          >
            {tab.label}
          </a>
        ))}
      </nav>
      {onToggleLanguage && (
        <button
          type="button"
          onClick={onToggleLanguage}
          title={t("Ganti ke English", "Switch to Bahasa Indonesia")}
          aria-label={t("Ganti ke English", "Switch to Bahasa Indonesia")}
          className={`w-12 shrink-0 text-[12px] font-semibold text-[var(--ink)] hover:bg-[var(--paper)] ${CELL}`}
        >
          {language.toUpperCase()}
        </button>
      )}
      <button
        type="button"
        onClick={onToggleTheme}
        title={themeLabel}
        aria-label={themeLabel}
        className={`w-11 text-[var(--muted)] hover:bg-[var(--paper)] hover:text-[var(--ink)] sm:w-14 ${CELL}`}
      >
        {theme === "dark" ? (
          <Sun className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
        ) : (
          <Moon className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
        )}
      </button>
      <a
        href="/portal"
        aria-current={active === "portal" ? "page" : undefined}
        className={`w-(--tk-end) shrink-0 whitespace-pre text-[13px] ${CELL} ${
          active === "portal"
            ? "bg-[var(--ink)] font-semibold text-[var(--bg)]"
            : "text-[var(--ink)] hover:bg-[var(--ink)] hover:text-[var(--bg)]"
        }`}
      >
        [ {t("masuk", "login")}<span className="sr-only"> portal</span> ]
      </a>
    </div>
  );
}

/** Under 1024px the menu is a dock fixed to the bottom. */
export function PublicDock({ active, language = "id" }: { active: string; language?: PublicLanguage }) {
  const { t } = publicCopy(language);
  return (
    <nav
      className="fixed inset-x-0 bottom-0 z-30 grid auto-cols-fr grid-flow-col border-t border-[var(--line)] bg-[var(--bg)] pb-[env(safe-area-inset-bottom)] lg:hidden"
      aria-label={t("Navigasi utama", "Main navigation")}
    >
      {tabs(language).map((tab) => (
        <a
          key={tab.id}
          href={tab.href}
          aria-current={active === tab.id ? "page" : undefined}
          {...externalProps(tab.href)}
          className={`flex min-w-0 flex-col items-center gap-1 border-t-2 px-0.5 py-2 text-[10.5px] tracking-[-0.3px] no-underline active:bg-[var(--soft)] ${CELL_FOCUS} ${
            active === tab.id ? "border-[var(--green)] font-semibold text-[var(--ink)]" : "border-transparent text-[var(--muted)]"
          }`}
        >
          <tab.icon className="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
          {tab.label}
        </a>
      ))}
    </nav>
  );
}
