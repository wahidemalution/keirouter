import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { Suspense, useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { setPublicLanguage } from "../../lib/publicLanguage";
import { Outlet } from "react-router-dom";
import { devLoginPortal, fetchPortalStatus } from "../../lib/api";
import { useBranding } from "../../contexts/BrandingContext";
import { useTheme } from "../../components/ThemeProvider";
import { PublicDock, PublicNavBar } from "../../components/PublicNav";
import { Button } from "../../components/ui";
import { PORTAL } from "../../components/tk/heroLetters";
import { sharks } from "../../components/tk/heroScenes";
import { PageHero } from "../../components/tk/PageHero";
import { TkLabel } from "../../components/tk/TkLabel";
import { TkSpinner } from "../../components/tk/TkSpinner";
import { TkLogo } from "../../components/tk/TkLogo";
import { TurnstileWidget, useTurnstileSiteKey } from "../../components/TurnstileWidget";
import { rememberPortalReturn } from "../../lib/portalReturn";
import { useTkScope } from "../../lib/tk/scope";

// Not from ./components: that would load the portal's pages to sign in.
const CTA = "min-h-11 px-5 text-[14px] font-semibold";

function SignInCard({ devLogin }: { devLogin: boolean }) {
  const language = usePublicLanguage();
  const { branding, logoSrc } = useBranding();
  const { resolved, setTheme } = useTheme();
  const siteKey = useTurnstileSiteKey();
  const [token, setToken] = useState("");
  const failed = new URLSearchParams(window.location.search).get("turnstile") === "failed";
  const ready = !siteKey || !!token;
  const queryClient = useQueryClient();
  const devSignIn = useMutation({
    mutationFn: devLoginPortal,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["portal-status"] }),
  });

  const start = () => {
    if (!ready) return;
    rememberPortalReturn();
    window.location.href = siteKey
      ? `/portal/auth/google/start?token=${encodeURIComponent(token)}`
      : "/portal/auth/google/start";
  };

  return (
    // data-theme: the hero's scene takes its colours from it.
    <div className="tk-portal tk-signin min-h-dvh bg-canvas text-fg" data-theme={resolved}>
      <header className="sticky top-0 z-30 bg-canvas pt-[env(safe-area-inset-top)]">
        <PublicNavBar
          active="portal"
          language={language}
          onToggleLanguage={() => setPublicLanguage(language === "id" ? "en" : "id")}
          theme={resolved}
          onToggleTheme={() => setTheme(resolved === "dark" ? "light" : "dark")}
          brand={
            branding.logo_url ? (
              <img src={logoSrc} alt={branding.name || "KeiRouter"} className="h-8 max-w-[180px] object-contain object-left" />
            ) : (
              <>
                <TkLogo size={32} className="text-fg" />
                <strong className="tk-display truncate text-[15px] max-[339px]:sr-only sm:text-[17px]">{branding.name || "KeiRouter"}</strong>
              </>
            )
          }
        />
      </header>
      <PublicDock active="portal" language={language} />
      <div className="tk-frame min-h-[calc(100dvh-var(--tk-header))] pb-[calc(72px+env(safe-area-inset-bottom))] lg:pb-0">
        <main className="tk-row">
          <PageHero scene={sharks} rows={PORTAL} />
          <div className="tk-row border-b border-line lg:grid lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
            <div className="px-4 pt-6 lg:px-6 lg:py-10">
              <TkLabel>{copy("masuk", "sign in")}</TkLabel>
            </div>
            <div className="flex flex-col gap-6 px-4 pb-8 pt-4 md:flex-row md:items-center md:justify-between md:gap-10 lg:border-l lg:border-line lg:px-6 lg:py-8">
              <div className="max-w-md">
                <h1 className="tk-display text-[26px] leading-tight lg:text-[30px]">{copy("Masuk ke Portal", "Portal Access")}</h1>
                <p className="mt-3 text-pretty text-[14px] leading-relaxed text-fg-muted">
                  {branding.tagline || copy("Masuk dengan Google untuk mengelola API key dan memantau pemakaianmu.", "Sign in with Google to manage your API key and monitor usage.")}
                </p>
              </div>
              <div className="w-full shrink-0 space-y-3 md:w-[300px]">
                <TurnstileWidget siteKey={siteKey} onToken={setToken} />
                {failed && (
                  <p role="alert" className="text-[13px] text-bad">
                    {copy("Verifikasi gagal. Selesaikan verifikasi lalu coba lagi.", "Verification failed. Please complete the challenge and try again.")}</p>
                )}
                <Button className={`w-full ${CTA}`} onClick={start} disabled={!ready}>
                  <GoogleGlyph />
                  {copy("Masuk dengan Google", "Sign in with Google")}</Button>
                {devLogin && (
                  <Button
                    variant="secondary"
                    className={`w-full ${CTA}`}
                    onClick={() => devSignIn.mutate()}
                    disabled={devSignIn.isPending}
                  >
                    {devSignIn.isPending ? copy("Sedang masuk", "Signing in") : copy("Masuk sebagai developer", "Dev sign-in")}
                  </Button>
                )}
                {devSignIn.isError && (
                  <p role="alert" className="text-[13px] text-bad">
                    {devSignIn.error.message}
                  </p>
                )}
              </div>
            </div>
          </div>
        </main>
      </div>
    </div>
  );
}

function GoogleGlyph() {
  usePublicLanguage();
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path fill="#4285F4" d="M22.6 12.3c0-.8-.1-1.6-.2-2.3H12v4.3h5.9a5 5 0 0 1-2.2 3.3v2.8h3.6c2.1-1.9 3.3-4.8 3.3-8.1Z" />
      <path fill="#34A853" d="M12 23c3 0 5.5-1 7.3-2.7l-3.6-2.8c-1 .7-2.2 1.1-3.7 1.1-2.9 0-5.3-1.9-6.2-4.5H2.1v2.9A11 11 0 0 0 12 23Z" />
      <path fill="#FBBC05" d="M5.8 14.1a6.6 6.6 0 0 1 0-4.2V7H2.1a11 11 0 0 0 0 10l3.7-2.9Z" />
      <path fill="#EA4335" d="M12 5.4c1.6 0 3.1.6 4.2 1.7l3.2-3.2A11 11 0 0 0 2.1 7l3.7 2.9C6.7 7.3 9.1 5.4 12 5.4Z" />
    </svg>
  );
}

function FullPageSpinner() {
  usePublicLanguage();
  return (
    <div className="flex h-dvh items-center justify-center bg-canvas">
      <TkSpinner label={copy("Memuat", "Loading")} className="text-fg-muted" />
    </div>
  );
}

export function PortalRootPage() {
  const language = usePublicLanguage();
  useEffect(() => { document.documentElement.lang = language; }, [language]);
  useTkScope();
  const { data: status, isLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });
  if (isLoading) return <FullPageSpinner />;
  if (!status?.authenticated) return <SignInCard devLogin={!!status?.dev_login} />;
  // Caught here: suspending above this page would run useTkScope's cleanup and
  // drop the style until the layout chunk arrives.
  return (
    <Suspense fallback={<FullPageSpinner />}>
      <Outlet />
    </Suspense>
  );
}
