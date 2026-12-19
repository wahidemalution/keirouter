// Public shell: sticky header (nav and running announcements), mobile bottom
// dock and footer, all inside one ruled frame (.tk-frame). It does not import the
// dashboard Layout. Tokens come from `.landing-root` (index.css), restyled by
// styles/tk.css.

import { useEffect, useState, type ReactNode } from "react";
import { NotificationPopup } from "./NotificationPopup";
import { NotificationTicker } from "./NotificationTicker";
import { storedDashboardTheme } from "./ThemeProvider";
import { CELL_FOCUS, externalProps, PublicDock, PublicNavBar, TELEGRAM_URL } from "./PublicNav";
import { TkLabel } from "./tk/TkLabel";
import { SHOW_HOSTING } from "../lib/publicFlags";
import { useTkScope } from "../lib/tk/scope";

type Theme = "light" | "dark";

// Separate from the dashboard and portal theme keys. Read by index.html too,
// which sets the same default before the first paint.
const THEME_STORAGE_KEY = "keirouter-public-theme";
export { TELEGRAM_URL };

/** Light until the visitor picks dark, whatever the system prefers. */
function storedTheme(): Theme {
  try {
    return localStorage.getItem(THEME_STORAGE_KEY) === "dark" ? "dark" : "light";
  } catch {
    return "light";
  }
}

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
  return (
    <div className="landing-root relative min-h-dvh overflow-x-clip" data-theme={theme}>
      <header className="sticky top-0 z-30 bg-[var(--nav-surface)]">
        <PublicNavBar active={active} theme={theme} onToggleTheme={toggleTheme} />
        <NotificationTicker onOpen={() => setAnnouncementOpen(true)} />
        {/* Its top border is the header's bottom line, kept inside the frame. */}
        <div className="tk-frame relative border-t border-[var(--line)]">
          <NotificationPopup open={announcementOpen} onClose={() => setAnnouncementOpen(false)} />
        </div>
      </header>

      <PublicDock active={active} />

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
