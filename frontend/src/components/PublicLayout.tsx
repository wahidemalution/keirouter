// Public shell: sticky header (nav and running announcements), mobile bottom
// dock and footer, all inside one ruled frame (.tk-frame). It does not import the
// dashboard Layout. Tokens come from `.landing-root` (index.css), restyled by
// styles/tk.css.

import { useEffect, useState, type ReactNode } from "react";
import { Boxes, Coins, Gift, Home, Moon, Send, Server, Sun, type LucideIcon } from "lucide-react";
import { NotificationPopup } from "./NotificationPopup";
import { NotificationTicker } from "./NotificationTicker";
import { storedDashboardTheme } from "./ThemeProvider";
import { TkLabel } from "./tk/TkLabel";
import { TkLogo } from "./tk/TkLogo";
import { SHOW_HOSTING } from "../lib/publicFlags";
import { useTkScope } from "../lib/tk/scope";

type Theme = "light" | "dark";

// Separate from the dashboard theme key: the dashboard's light default must
// not switch public pages away from their dark default. Read by index.html.
const THEME_STORAGE_KEY = "keirouter-public-theme";
export const TELEGRAM_URL = "https://t.me/+F2C4PaeMgv1hYjE1";

function storedTheme(): Theme {
  try {
    if (localStorage.getItem(THEME_STORAGE_KEY) === "light") return "light";
    // Public pages open in dark mode until the visitor picks a theme.
    return "dark";
  } catch {
    return "dark";
  }
}

const TABS: { id: string; label: string; href: string; icon: LucideIcon }[] = [
  { id: "overview", label: "Home", href: "/", icon: Home },
  { id: "models", label: "Model", href: "/model", icon: Boxes },
  { id: "tokens", label: "Token", href: "/token-pack", icon: Coins },
  ...(SHOW_HOSTING ? [{ id: "hosting", label: "9router", href: "/9router", icon: Server }] : []),
  { id: "bansos", label: "Bansos", href: "/bansos", icon: Gift },
  { id: "telegram", label: "Telegram", href: TELEGRAM_URL, icon: Send },
];

const FOOTER_LINKS: { label: string; links: { label: string; href: string }[] }[] = [
  {
    label: "Layanan",
    links: [
      { label: "Model & harga", href: "/model" },
      { label: "Token AI Frontier", href: "/token-pack" },
      ...(SHOW_HOSTING ? [{ label: "Hosting 9router", href: "/9router" }] : []),
      { label: "Bansos", href: "/bansos" },
      { label: "Portal pengguna", href: "/portal" },
    ],
  },
  {
    label: "Bantuan",
    links: [
      { label: "Komunitas Telegram", href: TELEGRAM_URL },
      { label: "Ketentuan Layanan", href: "/ketentuan" },
    ],
  },
];

// Cells touch the frame's lines, so the focus ring is drawn inside them.
const CELL_FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--green)]";
const CELL = `font-mono flex h-14 items-center justify-center border-l border-[var(--line)] no-underline transition-colors active:bg-[var(--soft)] ${CELL_FOCUS}`;

const externalProps = (href: string) =>
  href.startsWith("http") ? { target: "_blank", rel: "noopener noreferrer" } : {};

export function PublicLayout({ children }: { children: ReactNode }) {
  useTkScope();
  const [theme, setTheme] = useState<Theme>(storedTheme);
  const [active] = useState(() => {
    const p = window.location.pathname;
    if (p.startsWith("/bansos")) return "bansos";
    if (p.startsWith("/9router")) return "hosting";
    if (p.startsWith("/token-pack")) return "tokens";
    if (p.startsWith("/model")) return "models";
    return p === "/" ? "overview" : "";
  });
  const [announcementOpen, setAnnouncementOpen] = useState(false);

  // Keep the page background (html.dark) on the public theme; hand the root
  // back to the dashboard theme when leaving for the portal or dashboard.
  useEffect(() => {
    document.documentElement.classList.toggle("dark", theme === "dark");
  }, [theme]);
  useEffect(() => () => void document.documentElement.classList.toggle("dark", storedDashboardTheme() === "dark"), []);

  const toggleTheme = () => {
    const next: Theme = theme === "dark" ? "light" : "dark";
    try {
      localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      /* storage unavailable: the choice lasts for this page only */
    }
    setTheme(next);
  };
  const themeLabel = theme === "dark" ? "Mode terang" : "Mode gelap";

  return (
    <div className="landing-root relative min-h-dvh overflow-x-clip" data-theme={theme}>
      <header className="sticky top-0 z-30 bg-[var(--nav-surface)]">
        <div className="tk-frame flex">
          <a href="/" className={`flex h-14 min-w-0 flex-1 items-center gap-2.5 px-4 no-underline lg:w-(--tk-rail) lg:flex-none lg:px-6 ${CELL_FOCUS}`}>
            <TkLogo size={32} className="text-[var(--ink)]" />
            <strong className="tk-display truncate text-[15px] text-[var(--ink)] max-[339px]:sr-only sm:text-[17px]">Tokenizer</strong>
          </a>
          <nav className="hidden flex-1 lg:flex" aria-label="Navigasi utama">
            {TABS.map((tab) => (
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
          <button
            type="button"
            onClick={toggleTheme}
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
            className={`w-(--tk-end) shrink-0 whitespace-pre text-[13px] text-[var(--ink)] hover:bg-[var(--ink)] hover:text-[var(--bg)] ${CELL}`}
          >
            [ masuk<span className="sr-only"> portal</span> ]
          </a>
        </div>
        <NotificationTicker onOpen={() => setAnnouncementOpen(true)} />
        {/* Its top border is the header's bottom line, kept inside the frame. */}
        <div className="tk-frame relative border-t border-[var(--line)]">
          <NotificationPopup open={announcementOpen} onClose={() => setAnnouncementOpen(false)} />
        </div>
      </header>

      {/* Mobile: fixed bottom dock. */}
      <nav
        className="fixed inset-x-0 bottom-0 z-30 grid auto-cols-fr grid-flow-col border-t border-[var(--line)] bg-[var(--nav-surface)] pb-[env(safe-area-inset-bottom)] lg:hidden"
        aria-label="Navigasi utama"
      >
        {TABS.map((tab) => (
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

      <main className="tk-frame relative z-10">{children}</main>

      <footer className="tk-frame tk-row relative z-10 pb-[calc(72px+env(safe-area-inset-bottom))] lg:pb-0">
        {FOOTER_LINKS.map((group) => (
          <div key={group.label} className="border-b border-[var(--line)] lg:grid lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
            <div className="px-4 pt-4 lg:flex lg:items-center lg:px-6 lg:py-3">
              <TkLabel>{group.label}</TkLabel>
            </div>
            <ul className="flex flex-wrap gap-x-6 px-4 pb-2 text-[13px] lg:border-l lg:border-[var(--line)] lg:px-6 lg:py-3">
              {group.links.map((link) => (
                <li key={link.href}>
                  <a
                    href={link.href}
                    {...externalProps(link.href)}
                    className={`inline-flex min-h-11 items-center text-[var(--ink)] no-underline hover:underline active:text-[var(--green)] lg:min-h-8 ${CELL_FOCUS}`}
                  >
                    {link.label}
                  </a>
                </li>
              ))}
            </ul>
          </div>
        ))}
        <div className="flex flex-col gap-2 px-4 py-6 text-[12px] text-[var(--muted)] lg:flex-row lg:justify-between lg:px-6">
          <p>Gateway AI pay-as-you-go. Satu API key untuk model frontier, bayar sesuai token yang dipakai.</p>
          <p className="shrink-0">© {new Date().getFullYear()} Tokenizer</p>
        </div>
      </footer>
    </div>
  );
}
