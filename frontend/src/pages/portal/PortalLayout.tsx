import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { setPublicLanguage } from "../../lib/publicLanguage";
import { Link, NavLink, Outlet, useLocation, useNavigate, useNavigationType } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import {
  Coins, KeyRound, LayoutDashboard, LogOut, Menu, Monitor, Moon, Sun, Wallet, X, type LucideIcon,
} from "lucide-react";
import {
  fetchPortalStatus, fetchPortalTopups, getPortalTokenStatus, PORTAL_DEV_EMAIL, portalLogout,
} from "../../lib/api";
import { formatCostUSD } from "../../lib/format";
import { takePortalReturn } from "../../lib/portalReturn";
import { useBranding } from "../../contexts/BrandingContext";
import { useTheme, type Theme } from "../../components/ThemeProvider";
import { TkLogo } from "../../components/tk/TkLogo";
import { NotificationPopup } from "../../components/NotificationPopup";
import { NotificationTicker } from "../../components/NotificationTicker";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel,
  DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from "../../components/ui/dropdown-menu";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "../../components/ui/sheet";
import { portal } from "../../lib/portalRoutes";
import { SHOW_HOSTING } from "../../lib/publicFlags";
import { TOKEN_STATUS_QK } from "./tokenPackage";

interface NavItem { to: string; label: string; end?: boolean }
// product: the heading names a product and prefixes its page titles, since
// both products have a "Usage" page.
interface NavGroup { heading?: string; product?: boolean; items: NavItem[] }

// No trailing slash: NavLink's `end` would not match the /portal URL.
const HOME = portal("");

const NAV_GROUPS: NavGroup[] = [
  {
    items: [{ to: HOME, label: "Dashboard", end: true }],
  },
  {
    heading: "AI PAYG",
    product: true,
    items: [
      { to: portal("/key"), label: "Overview" },
      { to: portal("/usage"), label: "Usage" },
      { to: portal("/models"), label: "Models" },
      { to: portal("/topup"), label: "Topup" },
    ],
  },
  {
    heading: "Token Package",
    product: true,
    items: [
      { to: portal("/token"), label: "Token keys", end: true },
      { to: portal("/token/buy"), label: "Buy Package" },
      { to: portal("/token/orders"), label: "Orders" },
      { to: portal("/token/usage"), label: "Usage" },
      { to: portal("/token/management-keys"), label: "Management keys" },
    ],
  },
  {
    heading: "Tools",
    items: [{ to: portal("/images"), label: "Buat Gambar" }],
  },
  ...(SHOW_HOSTING ? [{ heading: "Hosting", items: [{ to: portal("/hosting"), label: "9router" }] }] : []),
  {
    heading: "Help",
    items: [{ to: portal("/docs"), label: "Docs" }],
  },
];

// The phone and tablet menu; its last cell opens the full one.
const DOCK: (NavItem & { icon: LucideIcon })[] = [
  { to: HOME, label: "Dashboard", icon: LayoutDashboard, end: true },
  { to: portal("/key"), label: "PAYG", icon: KeyRound },
  { to: portal("/topup"), label: "Topup", icon: Wallet },
  { to: portal("/token"), label: "Token", icon: Coins },
];

const TITLES: Record<string, string> = {
  "/portal": "Dashboard",
  "/portal/key": "Overview",
  "/portal/usage": "Usage",
  "/portal/images": "Buat Gambar",
  "/portal/models": "Models",
  "/portal/models/settings": "Model Settings",
  "/portal/topup": "Topup",
  "/portal/token": "Token keys",
  "/portal/token/buy": "Buy Package",
  "/portal/token/orders": "Orders",
  "/portal/token/usage": "Usage",
  "/portal/token/management-keys": "Management keys",
  "/portal/hosting": "Hosting 9router",
  "/portal/docs": "Docs",
};

function ownsPath(item: NavItem, pathname: string): boolean {
  const path = pathname.replace(/\/+$/, "") || HOME;
  return item.end ? path === item.to : path === item.to || path.startsWith(`${item.to}/`);
}

// The nav group that owns a path.
function groupForPath(pathname: string): NavGroup | undefined {
  return NAV_GROUPS.find((g) => g.items.some((item) => ownsPath(item, pathname)));
}

// Cells touch the lines around them, so the focus ring is drawn inside them.
const CELL_FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500";
const CELL = `flex h-14 w-14 shrink-0 items-center justify-center border-l border-line text-fg-muted transition-colors hover:bg-hover hover:text-fg active:bg-subtle ${CELL_FOCUS}`;
const DOCK_CELL = `flex min-w-0 flex-col items-center gap-1 border-t-2 px-0.5 py-2 text-[10.5px] tracking-[-0.3px] active:bg-subtle ${CELL_FOCUS}`;
const dockTone = (active: boolean) => (active ? "border-link font-semibold text-fg" : "border-transparent text-fg-muted");

function Brand() {
  usePublicLanguage();
  const { branding } = useBranding();
  const name = branding.name || "KeiRouter";
  return branding.logo_url ? (
    <img src={branding.logo_url} alt={name} className="h-7 max-w-[150px] object-contain object-left" />
  ) : (
    <>
      <TkLogo size={32} className="text-fg" />
      <span className="tk-display truncate text-[15px] text-fg sm:text-[17px]">{name}</span>
    </>
  );
}

/** A page's place under its heading, drawn as a branch of a directory tree. */
function Branch({ last }: { last: boolean }) {
  usePublicLanguage();
  return (
    <span aria-hidden="true" className="relative w-5 shrink-0 self-stretch text-line-strong">
      <span className={`absolute left-1 top-0 border-l border-current ${last ? "h-1/2" : "h-full"}`} />
      <span className="absolute left-1 top-1/2 w-2.5 border-t border-current" />
    </span>
  );
}

// Short screens get tighter rows, so the menu fits without a scrollbar. Touch
// screens keep their 44px.
const SHORT_ROW = "[@media(max-height:46rem)_and_(pointer:fine)]:h-8 [@media(max-height:46rem)_and_(pointer:fine)]:min-h-8";

// As tall as the announcements beside it, so one line runs under both.
const TICKER_ROW = "h-11";

/** Every page, grouped by product. */
function PortalNav({ onNavigate }: { onNavigate?: () => void }) {
  usePublicLanguage();
  const navId = useId();
  return (
    <nav aria-label="Portal" className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      {NAV_GROUPS.map((group, gi) => (
        <div key={gi} className="border-b border-line">
          {/* A filled band in the text font, so it does not pass for a page. */}
          {group.heading && (
            <div id={`${navId}-g${gi}`} className={`flex h-9 items-center gap-2 border-b border-line bg-subtle px-4 lg:px-6 ${SHORT_ROW}`}>
              <span className="font-mono text-[13px] text-link" aria-hidden="true">$</span>
              <span className="text-[13px] font-semibold text-fg">{moduleCopy(group.heading)}</span>
            </div>
          )}
          <ul aria-labelledby={group.heading ? `${navId}-g${gi}` : undefined}>
            {group.items.map((item, i) => (
              <li key={item.to}>
                <NavLink
                  to={item.to}
                  end={item.end}
                  onClick={onNavigate}
                  className={({ isActive }) =>
                    `flex items-center px-4 font-mono text-[13px] transition-colors lg:px-6 ${
                      group.heading ? `min-h-10 [@media(pointer:coarse)]:min-h-11 ${SHORT_ROW}` : TICKER_ROW
                    } ${CELL_FOCUS} ${
                      isActive ? "bg-fg font-semibold text-canvas" : "text-fg-muted hover:bg-hover hover:text-fg active:bg-subtle"
                    }`
                  }
                >
                  {group.heading && <Branch last={i === group.items.length - 1} />}
                  <span className="truncate">{moduleCopy(item.label)}</span>
                </NavLink>
              </li>
            ))}
          </ul>
        </div>
      ))}
    <a href="/ketentuan" className={`block min-h-11 px-4 py-3 font-mono text-[13px] text-fg-muted hover:text-fg lg:px-6 ${CELL_FOCUS}`}>{copy("Ketentuan layanan", "Terms of Service")}</a>
    </nav>
  );
}

/** Label and amount joined by dots, like TkFacts. `problem` replaces the amount. */
function BalanceRow({ to, label, amount, problem, onNavigate }: {
  to: string;
  label: string;
  amount: string;
  problem?: string;
  onNavigate?: () => void;
}) {
  usePublicLanguage();
  return (
    <Link
      to={to}
      onClick={onNavigate}
      className={`flex h-11 items-center gap-2 border-t border-line px-4 transition-colors hover:bg-hover active:bg-subtle lg:px-6 [@media(max-height:46rem)_and_(pointer:fine)]:h-9 ${CELL_FOCUS}`}
    >
      <span className="shrink-0 text-[13px] text-fg-muted">{label}</span>
      <span className="mt-2 min-w-2 flex-1 border-b border-dotted border-line-strong" aria-hidden="true" />
      <span className={`truncate text-[15px] font-semibold tabular-nums ${problem ? "text-bad" : "text-fg"}`}>
        {problem ?? amount}
      </span>
    </Link>
  );
}

/**
 * What is left to spend, at the foot of the menu. It reads the same queries as
 * the Dashboard, Topup and Token Package pages, so opening one of them or a
 * payment updates it too. It does not poll: the token status is costly to
 * compute. A key with no USD limit has no PAYG row, and a user without an
 * token key has no token row.
 */
function Balances({ hasKey, onNavigate }: { hasKey: boolean; onNavigate?: () => void }) {
  usePublicLanguage();
  const options = { retry: false, enabled: hasKey };
  const payg = useQuery({ queryKey: ["portal-topups"], queryFn: fetchPortalTopups, ...options });
  const token = useQuery({ queryKey: TOKEN_STATUS_QK, queryFn: getPortalTokenStatus, ...options });

  const balance = payg.data?.balance;
  const showPayg = hasKey && (payg.data ? !!balance && balance.limit_usd > 0 : true);
  const left = balance?.usd_remaining ?? 0;
  const tokenKeys = token.data?.token_keys ?? 0;
  const activeKeys = token.data?.active_keys ?? 0;
  const showToken = tokenKeys > 0;
  if (!showPayg && !showToken) return null;

  return (
    <section aria-label={copy("Saldo", "Balance")} className="shrink-0">
      {showPayg && (
        <BalanceRow
          to={portal("/topup")}
          label={copy("Saldo PAYG", "PAYG credit")}
          amount={payg.data ? formatCostUSD(left) : "…"}
          problem={payg.data ? (left <= 0 ? copy("Habis", "Used up") : undefined) : payg.isError ? copy("Tidak tersedia", "Not available") : undefined}
          onNavigate={onNavigate}
        />
      )}
      {showToken && (
        <BalanceRow
          to={portal("/token")}
          label={copy("Key token", "Token keys")}
          amount={copy(`${activeKeys.toLocaleString("id-ID")} aktif`, `${activeKeys.toLocaleString("en-US")} active`)}
          problem={activeKeys === 0 ? copy("Tidak ada yang aktif", "None active") : undefined}
          onNavigate={onNavigate}
        />
      )}
    </section>
  );
}

const THEME_OPTIONS: { value: Theme; label: string; icon: LucideIcon }[] = [
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
  { value: "system", label: "System", icon: Monitor },
];

function AccountMenu({ email, onLogout }: { email?: string; onLogout: () => void }) {
  usePublicLanguage();
  const { theme, setTheme } = useTheme();
  const themeLabelId = useId();
  const initial = (email || "U").slice(0, 1).toUpperCase();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={copy("Akun dan tema", "Account and theme")}
        className={`${CELL} w-(--tk-end)!`}
      >
        <span className="font-mono text-[13px] font-semibold text-fg" aria-hidden="true">[{initial}]</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuLabel>
          <span className="block text-[13px] font-medium text-fg">{copy("Masuk", "Signed in")}</span>
          <span className="block truncate">{email || copy("Sesi portal", "Portal session")}</span>
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuLabel className="pb-1 pt-1" id={themeLabelId}>{copy("Tema", "Theme")}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as Theme)} aria-labelledby={themeLabelId}>
          {THEME_OPTIONS.map((opt) => (
            <DropdownMenuRadioItem key={opt.value} value={opt.value}>
              <opt.icon aria-hidden="true" />
              {moduleCopy(opt.label)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem tone="danger" onSelect={onLogout}>
          <LogOut aria-hidden="true" />
          {copy("Keluar", "Sign out")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function PortalLayoutPage() {
  const language = usePublicLanguage();
  const location = useLocation();
  const { branding } = useBranding();
  const [open, setOpen] = useState(false);
  const menuRef = useRef<HTMLButtonElement>(null);
  const [notifOpen, setNotifOpen] = useState(false);

  // Same cached query PortalRoot already resolved; read here for the email.
  const status = useQuery({ queryKey: ["portal-status"], queryFn: fetchPortalStatus, retry: false });

  const title = moduleCopy(TITLES[location.pathname.replace(/\/+$/, "") || "/portal"] ?? "Portal");
  const group = groupForPath(location.pathname);
  const section = group?.product && group.heading ? moduleCopy(group.heading) : undefined;

  useEffect(() => {
    document.title = `${branding.name || "KeiRouter"} - ${section ? `${section} ${title}` : title}`;
  }, [title, section, branding.name]);

  // Back from Google sign-in: go to the page the visitor asked for.
  const navigate = useNavigate();
  useEffect(() => {
    const to = takePortalReturn();
    if (to && to !== location.pathname + location.search) navigate(to, { replace: true });
    // Only once, right after sign-in.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A link opens its page at the top; Back and Forward keep their position.
  const navigation = useNavigationType();
  useLayoutEffect(() => {
    if (navigation !== "POP") window.scrollTo(0, 0);
    // Only when the page changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.pathname]);

  const inDock = DOCK.some((item) => ownsPath(item, location.pathname));

  const handleLogout = async () => {
    await portalLogout();
    window.location.href = "/portal";
  };

  return (
    <div className="tk-portal flex min-h-dvh flex-col bg-canvas text-fg">
      <header className="sticky top-0 z-30 shrink-0 bg-canvas pt-[env(safe-area-inset-top)]">
        {status.data?.email === PORTAL_DEV_EMAIL && (
          <p className="tk-dev-note truncate bg-warn/12 px-4 text-center text-[12px] font-medium text-warn">
            {copy("Login pengembangan. Bukan untuk produksi.", "Development sign-in. Not for production.")}</p>
        )}
        <div className="relative flex border-b border-line">
          <Link to={HOME} className={`flex h-14 min-w-0 flex-1 items-center gap-2.5 px-4 lg:w-(--tk-rail) lg:flex-none lg:px-6 ${CELL_FOCUS}`}>
            <Brand />
          </Link>
          <div className="hidden min-w-0 flex-1 items-center justify-between gap-6 border-l border-line px-6 lg:flex">
            <nav aria-label={copy("Lokasi halaman", "Breadcrumb")} className="flex shrink-0 items-center gap-2 font-mono text-[13px] text-fg-muted">
              <span aria-hidden="true">$</span>
              {section && (
                <>
                  <span>{section}</span>
                  <span aria-hidden="true">/</span>
                </>
              )}
              <span className="text-fg" aria-current="page">{title}</span>
            </nav>
            {status.data?.email && (
              <span className="min-w-0 truncate text-[13px] text-fg-muted">{status.data.email}</span>
            )}
          </div>
          <button type="button" className={CELL} aria-label={copy("Ganti ke English", "Switch to Bahasa Indonesia")} title={copy("Ganti ke English", "Switch to Bahasa Indonesia")} onClick={() => setPublicLanguage(language === "id" ? "en" : "id")}><span className="font-mono text-[13px] font-semibold">{language.toUpperCase()}</span></button>
          <AccountMenu email={status.data?.email} onLogout={handleLogout} />
        </div>
      </header>

      <div className="grid flex-1 lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
        <div className="sticky top-(--tk-header) hidden h-[calc(100dvh-var(--tk-header))] flex-col self-start lg:flex">
          <PortalNav />
          <Balances hasKey={!!status.data?.has_key} />
        </div>
        <div className="min-w-0 pb-[calc(72px+env(safe-area-inset-bottom))] lg:border-l lg:border-line lg:pb-0">
          {/* Beside the menu, not over it, so the menu keeps its height. */}
          <div className="sticky top-(--tk-header) z-20 bg-canvas">
            <NotificationTicker
              label={copy("Pengumuman", "Announcements")}
              closeLabel={copy("Tutup pengumuman", "Close announcements")}
              framed={false}
              onOpen={() => setNotifOpen(true)}
            />
            <div className="relative">
              <NotificationPopup title={copy("Pengumuman", "Announcements")} open={notifOpen} onClose={() => setNotifOpen(false)} />
            </div>
          </div>
          <main>
            <Outlet />
          </main>
        </div>
      </div>

      <nav
        aria-label={copy("Halaman utama", "Main pages")}
        className="fixed inset-x-0 bottom-0 z-30 grid auto-cols-fr grid-flow-col border-t border-line bg-canvas pb-[env(safe-area-inset-bottom)] lg:hidden"
      >
        {DOCK.map((item) => (
          <NavLink key={item.to} to={item.to} end={item.end} className={({ isActive }) => `${DOCK_CELL} ${dockTone(isActive)}`}>
            <item.icon className="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
            {moduleCopy(item.label)}
          </NavLink>
        ))}
        {/* Marked while the current page is one of those it holds. */}
        <button
          ref={menuRef}
          type="button"
          onClick={() => setOpen(true)}
          aria-haspopup="dialog"
          aria-expanded={open}
          className={`${DOCK_CELL} ${dockTone(!inDock)}`}
        >
          <Menu className="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
          Menu
        </button>
      </nav>

      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="left"
          className="w-72 border-line bg-canvas lg:hidden"
          aria-describedby={undefined}
          // There is no SheetTrigger for Radix to give the focus back to.
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            menuRef.current?.focus({ preventScroll: true });
          }}
        >
          <SheetTitle className="sr-only">{copy("Navigasi", "Navigation")}</SheetTitle>
          <div className="flex shrink-0 border-b border-line">
            <div className="flex h-14 min-w-0 flex-1 items-center gap-2.5 px-4">
              <Brand />
            </div>
            <SheetClose aria-label={copy("Tutup navigasi", "Close navigation")} className={CELL}>
              <X className="h-4 w-4" aria-hidden="true" />
            </SheetClose>
          </div>
          <PortalNav onNavigate={() => setOpen(false)} />
          <Balances hasKey={!!status.data?.has_key} onNavigate={() => setOpen(false)} />
        </SheetContent>
      </Sheet>
    </div>
  );
}

const moduleTranslations: Record<string, readonly [string, string]> = {
  "Model Settings": ["Pengaturan model", "Model Settings"],
  "Dashboard": [
    "Dasbor",
    "Dashboard"
  ],
  "Overview": [
    "Ringkasan",
    "Overview"
  ],
  "Usage": [
    "Pemakaian",
    "Usage"
  ],
  "Models": [
    "Model",
    "Models"
  ],
  "Topup": [
    "Isi saldo",
    "Topup"
  ],
  "Token Package": [
    "Paket Token",
    "Token Package"
  ],
  "Token keys": [
    "Key token",
    "Token keys"
  ],
  "Buy Package": [
    "Beli paket",
    "Buy Package"
  ],
  "Orders": [
    "Pesanan",
    "Orders"
  ],
  "Management keys": [
    "Management key",
    "Management keys"
  ],
  "Tools": [
    "Alat",
    "Tools"
  ],
  "Buat Gambar": [
    "Buat Gambar",
    "Generate Images"
  ],
  "Help": [
    "Bantuan",
    "Help"
  ],
  "Docs": [
    "Dokumentasi",
    "Docs"
  ],
  "Light": [
    "Terang",
    "Light"
  ],
  "Dark": [
    "Gelap",
    "Dark"
  ],
  "System": [
    "Sistem",
    "System"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };
