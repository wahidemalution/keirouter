import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useEffect, useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { AlertTriangle, CheckCircle2, Clock3, MapPin, Copy, CreditCard, ExternalLink, Eye, EyeOff, MessageCircle, RefreshCw, Ticket, X, XCircle } from "lucide-react";
import {
  checkPortalHostingCoupon,
  createPortalHostingOrder,
  fetchPortalHosting,
  fetchPortalHostingPassword,
  fetchPortalStatus,
  PortalAPIError,
  type HostingCouponCheck,
  type HostingRegionOffer,
  type PortalHostingInstance,
} from "../../lib/api";
import { Badge, Button } from "../../components/ui";
import { TurnstileWidget, useTurnstileSiteKey } from "../../components/TurnstileWidget";
import { useToast } from "../../components/Toast";
import { TkSpinnerMark } from "../../components/tk/TkSpinner";
import { portal } from "../../lib/portalRoutes";
import { safeHttpUrl } from "../../lib/safeUrl";
import { cn } from "@/lib/utils";
import { Empty, LoadError, ORDER, PageHeader, PanelCard, SUMMARY, Spinner } from "./components";
import { LINK_BUTTON } from "./tokenPackage";

const HOSTING_QK = ["portal-hosting"] as const;
const CONFIRM_POLL_MS = 3 * 60_000;

function formatIDR(n: number): string {
  return new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 }).format(n);
}

// CHECKOUT_MINUTES matches hosting.CheckoutWindow on the server.
const CHECKOUT_MINUTES = 5;

/** Seconds left until `until` (RFC3339), ticking each second; null without a date. */
function useSecondsLeft(until?: string): number | null {
  const end = until ? new Date(until).getTime() : NaN;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (Number.isNaN(end)) return;
    setNow(Date.now());
    const t = window.setInterval(() => {
      const at = Date.now();
      setNow(at);
      if (at >= end) window.clearInterval(t);
    }, 1000);
    return () => window.clearInterval(t);
  }, [end]);
  return Number.isNaN(end) ? null : Math.max(0, Math.ceil((end - now) / 1000));
}

function formatMMSS(seconds: number): string {
  const m = Math.floor(seconds / 60);
  const s = seconds % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

function formatDateLong(value: string): string {
  const d = new Date(value);
  if (!value || Number.isNaN(d.getTime())) return "-";
  return d.toLocaleDateString(copy("id-ID", "en-GB"), { day: "numeric", month: "long", year: "numeric" });
}

type Tone = "success" | "warning" | "danger" | "neutral" | "accent";

// waitingActivation: paid, but the admin has not finished creating it yet.
// Customers do not need the admin-side steps (paid, provisioning, a failed
// attempt); they all mean "waiting for activation".
function waitingActivation(s: PortalHostingInstance["status"]): boolean {
  return s === "paid" || s === "provisioning" || s === "failed";
}

function statusView(s: PortalHostingInstance["status"]): { label: string; tone: Tone } {
  switch (s) {
    case "awaiting_payment":
      return { label: copy("Menunggu pembayaran", "Awaiting payment"), tone: "warning" };
    case "paid":
    case "provisioning":
    case "failed":
      return { label: copy("Menunggu aktivasi", "Awaiting activation"), tone: "accent" };
    case "active":
      return { label: copy("Aktif", "Active"), tone: "success" };
    case "expired":
      return { label: copy("Kedaluwarsa", "Expired"), tone: "danger" };
    case "stopped":
      return { label: copy("Dihentikan", "Stopped"), tone: "neutral" };
    default:
      return { label: s, tone: "neutral" };
  }
}


export function PortalHostingPage() {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const termsId = useId();
  const [params] = useSearchParams();
  const returnStatus = params.get("status");
  const wantedRegion = params.get("region");

  const { data: status, isLoading: statusLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });

  // Back from the gateway, the webhook may land a few seconds later: poll
  // until no instance awaits payment, for at most CONFIRM_POLL_MS.
  const [pollExpired, setPollExpired] = useState(false);
  useEffect(() => {
    if (returnStatus !== "success") return;
    const t = setTimeout(() => setPollExpired(true), CONFIRM_POLL_MS);
    return () => clearTimeout(t);
  }, [returnStatus]);
  const hosting = useQuery({
    queryKey: HOSTING_QK,
    queryFn: fetchPortalHosting,
    retry: false,
    enabled: !!status?.has_key,
    refetchInterval: (q) =>
      returnStatus === "success" &&
      !pollExpired &&
      (q.state.data?.instances ?? []).some((i) => i.status === "awaiting_payment")
        ? 4000
        : false,
  });

  const [accepted, setAccepted] = useState(false);
  const [termsNotice, setTermsNotice] = useState<string | null>(null);
  const siteKey = useTurnstileSiteKey();
  const [turnstileToken, setTurnstileToken] = useState("");
  const [resetSignal, setResetSignal] = useState(0);
  const [couponInput, setCouponInput] = useState("");
  const [coupon, setCoupon] = useState<Extract<HostingCouponCheck, { valid: true }> | null>(null);
  const [couponError, setCouponError] = useState<string | null>(null);
  const [pickedRegion, setPickedRegion] = useState<string | null>(null);
  const [freeOrdered, setFreeOrdered] = useState(false);

  // The region asked for in the link, else the first one with stock.
  const regionOffers = hosting.data?.regions ?? [];
  const regionId =
    pickedRegion ??
    regionOffers.find((r) => r.id === wantedRegion && !r.sold_out)?.id ??
    regionOffers.find((r) => !r.sold_out)?.id ??
    regionOffers[0]?.id ??
    "";
  const region = regionOffers.find((r) => r.id === regionId) ?? null;

  const checkCoupon = useMutation({
    mutationFn: (code: string) => checkPortalHostingCoupon(code, { region: regionId || undefined }),
    onSuccess: (res) => {
      if (res.valid) {
        setCoupon(res);
        setCouponError(null);
      } else {
        setCoupon(null);
        setCouponError(res.message);
      }
    },
    onError: (e: Error) => {
      setCoupon(null);
      setCouponError(e instanceof PortalAPIError && e.status === 429 ? copy("Terlalu banyak percobaan. Tunggu 1 menit.", "Too many attempts. Wait one minute.") : copy("Gagal mengecek kupon. Coba lagi.", "Could not verify the coupon. Try again."));
    },
  });
  const clearCoupon = () => {
    setCoupon(null);
    setCouponError(null);
    setCouponInput("");
  };

  // Back from the gateway: refresh so the paid instance shows its new state.
  useEffect(() => {
    if (returnStatus === "success" || returnStatus === "cancel") {
      qc.invalidateQueries({ queryKey: HOSTING_QK });
    }
  }, [returnStatus, qc]);

  const order = useMutation({
    mutationFn: (instanceId?: string) =>
      createPortalHostingOrder({
        instance_id: instanceId,
        accept_terms: accepted,
        terms_version: hosting.data?.terms_version ?? "",
        idempotency_key: crypto.randomUUID(),
        turnstile_token: turnstileToken || undefined,
        coupon_code: coupon?.coupon_code,
        region: instanceId ? undefined : regionId || undefined,
      }),
    onSuccess: (o) => {
      // A free coupon settles the order at checkout: nothing to pay.
      if (o.status === "completed") {
        clearCoupon();
        setAccepted(false);
        setFreeOrdered(true);
        qc.invalidateQueries({ queryKey: HOSTING_QK });
        window.scrollTo({ top: 0, behavior: "smooth" });
        return;
      }
      const link = safeHttpUrl(o.payment_link_url);
      if (link) {
        window.location.href = link;
      } else {
        toast.error(copy("Link pembayaran tidak valid", "Invalid payment link"));
      }
    },
    onError: (e: Error) => {
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
      const code = e instanceof PortalAPIError ? e.code : undefined;
      if (code === "terms_outdated") {
        setAccepted(false);
        setTermsNotice(copy("Ketentuan layanan hosting baru saja diperbarui. Baca lagi ketentuannya, lalu centang persetujuan untuk melanjutkan.", "The hosting terms have been updated. Read them again and check the consent box to continue."));
        qc.invalidateQueries({ queryKey: HOSTING_QK });
        return;
      }
      if (code === "terms_required") {
        setAccepted(false);
        setTermsNotice(copy("Centang persetujuan Ketentuan Layanan Hosting 9router sebelum memesan.", "Accept the 9router Hosting Terms of Service before ordering."));
        return;
      }
      if (code === "region_sold_out" || code === "region_unavailable") {
        toast.error(copy("Region tidak tersedia", "Region unavailable"), e.message);
        qc.invalidateQueries({ queryKey: HOSTING_QK });
        return;
      }
      if (code?.startsWith("coupon_")) {
        setCoupon(null);
        setCouponError(e.message);
        return;
      }
      if (e instanceof PortalAPIError && e.status === 503) {
        toast.error(copy("Hosting belum tersedia", "Hosting unavailable"), copy("Pemesanan hosting sedang ditutup. Coba lagi nanti.", "Hosting orders are closed for now. Check back later."));
        qc.invalidateQueries({ queryKey: HOSTING_QK });
        return;
      }
      toast.error(copy("Pembayaran gagal dibuat", "Could not create payment"), e.message);
    },
  });

  if (statusLoading) return <Spinner />;
  if (!status) return <LoadError message={copy("Gagal memuat status portal", "Could not load portal status")} />;

  if (status.has_key === false) {
    return (
      <div className="tk-page">
        <PageHeader title="Hosting 9router" />
        <Empty
          title={copy("Belum ada API key", "You don't have an API key yet")}
          hint={copy("Buat API key dulu untuk memesan hosting 9router.", "Create an API key to order 9router hosting.")}
          action={<Link to={portal("/key")} className={LINK_BUTTON}>{copy("Buat API key", "Create API key")}</Link>}
        />
      </div>
    );
  }

  if (hosting.isLoading) return <Spinner />;
  if (hosting.isError || !hosting.data) {
    const msg = hosting.error instanceof Error ? hosting.error.message : copy("Gagal memuat data hosting", "Could not load hosting details");
    return <LoadError message={msg} />;
  }

  const cfg = hosting.data;
  const instances = cfg.instances ?? [];
  const confirming = instances.some((i) => i.status === "awaiting_payment");
  const confirmTimedOut = confirming && pollExpired;
  const termsUrl = cfg.terms_url || "/ketentuan#hosting";
  const periodDays = cfg.period_days || 30;
  // Renewing an existing instance needs no stock; a new order needs a region
  // that is not sold out.
  const canRenewAny = cfg.enabled;
  const canOrder = cfg.enabled && !!region && !region.sold_out && region.price_idr > 0;
  const formReady = accepted && !order.isPending && (!siteKey || !!turnstileToken);
  const ready = canOrder && formReady;
  const pendingFor = order.isPending ? (order.variables ?? "") : null;
  const supportUrl = safeHttpUrl(cfg.support_url);
  const basePrice = region?.price_idr ?? 0;
  const finalPrice = coupon ? coupon.final_idr : basePrice;
  const isFree = coupon?.kind === "free";

  const formBlocked = !accepted
    ? copy("Centang persetujuan ketentuan dulu.", "Accept the terms first.")
    : siteKey && !turnstileToken
      ? copy("Selesaikan verifikasi di atas dulu.", "Complete the verification above.")
      : undefined;
  const blockedReason = !cfg.enabled
    ? copy("Pemesanan hosting sedang ditutup.", "Hosting orders are currently closed.")
    : region?.sold_out
      ? copy(`Stok region ${region.name} sedang habis.`, `${region.name} is currently out of stock.`)
      : !accepted
      ? copy("Centang persetujuan ketentuan dulu.", "Accept the terms first.")
      : siteKey && !turnstileToken
        ? copy("Selesaikan verifikasi di atas dulu.", "Complete the verification above.")
        : undefined;

  return (
    <div className="tk-page">
      <PageHeader
        title="Hosting 9router"
        subtitle={copy("9router siap pakai di server kami, dengan subdomain HTTPS sendiri.", "Ready-to-use 9router on our servers, with your own HTTPS subdomain.")}
      />

      {freeOrdered && (
        <div role="status" className="flex flex-col gap-3 rounded-2xl border border-ok/30 bg-ok/10 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-ok" strokeWidth={1.75} aria-hidden="true" />
            <p className="text-[13px] text-fg">
              {copy("Pesanan gratis diterima, tanpa pembayaran. Instance Anda berstatus ", "Your free order is confirmed, with no payment required. Your instance is ")}<strong>{copy("Menunggu aktivasi", "Awaiting activation")}</strong> {copy("dan akan diaktifkan admin paling lambat 1x24 jam pada hari kerja.", "and will be activated by an administrator within 24 hours on business days.")}</p>
          </div>
          {supportUrl && <SupportLink href={supportUrl} />}
        </div>
      )}
      {returnStatus === "success" && confirming && (
        <div role="status" className="flex flex-col gap-3 rounded-2xl border border-line bg-subtle px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            {confirmTimedOut ? (
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
            ) : (
              <TkSpinnerMark />
            )}
            <p className="text-[13px] text-fg">
              {confirmTimedOut
                ? copy("Konfirmasi pembayaran belum kami terima. Jika saldo Anda sudah terpotong, hubungi admin dan sertakan bukti pembayaran.", "We have not received payment confirmation yet. If you have been charged, contact an administrator with proof of payment.")
                : copy("Menunggu konfirmasi pembayaran dari gateway. Halaman ini diperbarui otomatis.", "Waiting for payment confirmation from the gateway. This page refreshes automatically.")}
            </p>
          </div>
          {confirmTimedOut && supportUrl && <SupportLink href={supportUrl} />}
        </div>
      )}
      {returnStatus === "success" && !confirming && (
        <div role="status" className="flex flex-col gap-3 rounded-2xl border border-ok/30 bg-ok/10 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-ok" strokeWidth={1.75} aria-hidden="true" />
            <p className="text-[13px] text-fg">
              {copy("Pembayaran diterima. Instance Anda berstatus ", "Payment received. Your instance is ")}<strong>{copy("Menunggu aktivasi", "Awaiting activation")}</strong> {copy("dan akan diaktifkan admin paling lambat 1x24 jam pada hari kerja.", "and will be activated by an administrator within 24 hours on business days.")}</p>
          </div>
          {supportUrl && <SupportLink href={supportUrl} />}
        </div>
      )}
      {returnStatus === "cancel" && (
        <div role="status" className="flex items-start gap-3 rounded-2xl border border-line bg-subtle px-4 py-3">
          <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-fg-muted" strokeWidth={1.75} aria-hidden="true" />
          <p className="text-[13px] text-fg-muted">{copy("Pembayaran dibatalkan, tidak ada biaya yang ditagih.", "Payment cancelled. No charge was made.")}</p>
        </div>
      )}

      <PanelCard title={copy("Pesan hosting", "Order hosting")}>
        <div className={ORDER}>
          <div className="min-w-0 space-y-4 px-4 py-6 lg:px-6">
            <ul className="list-disc space-y-1.5 pl-5 text-[13px] text-fg-muted">
              <li>{copy("Satu container 9router di subdomain HTTPS acak milik Anda sendiri.", "One 9router container on your own randomly assigned HTTPS subdomain.")}</li>
              <li>{copy("Masa aktif ", "Valid for ")}{periodDays} {copy("hari per pembayaran. Tidak ada perpanjangan otomatis.", "days per payment. No automatic renewal.")}</li>
              <li>{copy("Instance dibuat manual oleh admin setelah pembayaran berhasil, paling lambat 1x24 jam pada hari kerja.", "An administrator provisions your instance after successful payment, within 24 hours on business days.")}</li>
              <li>{copy("Masa ", "The ")}{periodDays} {copy("hari dihitung sejak instance aktif, bukan sejak pembayaran.", "-day period begins when your instance is activated, not when you pay.")}</li>
            </ul>

            <div className="rounded-xl border border-line bg-subtle px-3.5 py-3">
              <label htmlFor={termsId} className="flex cursor-pointer items-start gap-2.5 text-[13px] text-fg">
                <input
                  id={termsId}
                  type="checkbox"
                  className="mt-0.5 h-4 w-4 shrink-0 rounded border-input accent-accent-500"
                  checked={accepted}
                  onChange={(e) => {
                    setAccepted(e.target.checked);
                    if (e.target.checked) setTermsNotice(null);
                  }}
                />
                <span>
                  {copy("Saya telah membaca dan menyetujui", "I have read and agree to the")}{" "}
                  <a href={termsUrl} target="_blank" rel="noopener noreferrer" className="font-medium text-link hover:underline">
                    {copy("Ketentuan Layanan Hosting 9router", "9router Hosting Terms of Service")}</a>
                  .
                </span>
              </label>
              <p className="mt-1.5 pl-[26px] text-[12px] text-fg-muted">
                {copy("Berlaku untuk pesanan baru dan perpanjangan. Versi ", "Applies to new orders and renewals. Version ")}{cfg.terms_version}.
              </p>
            </div>

            <CouponField
              value={couponInput}
              onChange={(v) => {
                setCouponInput(v);
                setCouponError(null);
              }}
              applied={coupon}
              error={couponError}
              checking={checkCoupon.isPending}
              disabled={!canOrder}
              onCheck={() => {
                const code = couponInput.trim();
                if (!code) {
                  setCouponError(copy("Masukkan kode kupon.", "Enter a coupon code."));
                  return;
                }
                checkCoupon.mutate(code);
              }}
              onClear={clearCoupon}
            />

            {termsNotice && (
              <div role="alert" className="flex items-start gap-2.5 rounded-xl border border-warn/30 bg-warn/10 px-3.5 py-2.5">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                <p className="text-[13px] text-fg">{termsNotice}</p>
              </div>
            )}
          </div>

          <div className={SUMMARY}>
            {regionOffers.length > 0 && (
              <RegionPicker
                regions={regionOffers}
                value={regionId}
                periodDays={periodDays}
                disabled={!cfg.enabled || order.isPending}
                onChange={(id) => {
                  if (id === regionId) return;
                  setPickedRegion(id);
                  // A coupon was priced for the old region; check it again.
                  setCoupon(null);
                  setCouponError(null);
                }}
              />
            )}
            <dl className="mt-4 space-y-1">
              <dt className="text-[13px] text-fg-muted">
                {copy("Harga per ", "Price per ")}{periodDays} {copy("hari", "days")}{coupon?.bonus_days ? copy(` + ${coupon.bonus_days} hari bonus`, ` + ${coupon.bonus_days} bonus days`) : ""}
              </dt>
              <dd className="flex flex-wrap items-baseline gap-x-2">
                <span className="tk-display text-[22px] tabular-nums text-fg">{basePrice > 0 ? formatIDR(finalPrice) : "-"}</span>
                {coupon && coupon.discount_idr > 0 && (
                  <span className="text-[13px] tabular-nums text-fg-muted line-through">{formatIDR(coupon.base_idr)}</span>
                )}
              </dd>
              {coupon && (
                <dd className="text-[12.5px] text-ok">
                  {copy("Kupon ", "Coupon ")}{coupon.coupon_code}:{" "}
                  {coupon.discount_idr > 0 ? copy(`hemat ${formatIDR(coupon.discount_idr)}`, `save ${formatIDR(coupon.discount_idr)}`) : copy(`masa aktif ${periodDays + coupon.bonus_days} hari`, `valid for ${periodDays + coupon.bonus_days} days`)}
                </dd>
              )}
            </dl>
            {!cfg.enabled ? (
              <p className="mt-2 text-[12.5px] text-fg-muted" role="status">
                {copy("Pemesanan hosting sedang ditutup. Instance yang sudah ada tetap tampil di bawah.", "Hosting orders are currently closed. Your existing instances remain listed below.")}</p>
            ) : region?.sold_out ? (
              <p className="mt-2 text-[12.5px] text-fg-muted" role="status">
                {copy("Stok ", "The ")}{region.name} {copy("sedang habis. Pilih region lain, atau cek lagi nanti. Perpanjangan instance tetap bisa.", "region is out of stock. Choose another region or check back later. Existing instances can still be renewed.")}</p>
            ) : null}
            {canRenewAny && (
              <TurnstileWidget
                siteKey={siteKey}
                onToken={setTurnstileToken}
                resetSignal={resetSignal}
                className="mt-4 flex justify-center"
              />
            )}
            <Button className="mt-4 w-full" onClick={() => order.mutate(undefined)} disabled={!ready} title={blockedReason}>
              {pendingFor === "" ? <TkSpinnerMark /> : <CreditCard aria-hidden="true" />}
              {pendingFor === ""
                ? isFree
                  ? copy("Memproses pesanan…", "Processing order…")
                  : copy("Membuka pembayaran…", "Opening payment…")
                : region?.sold_out
                  ? copy("Stok habis", "Out of stock")
                  : isFree
                    ? copy("Pesan gratis", "Order for free")
                    : copy("Pesan sekarang", "Order now")}
            </Button>
            <p className="mt-2 text-center text-[12.5px] text-fg-muted">
              {isFree
                ? copy("Tanpa pembayaran. Instance langsung masuk antrean aktivasi.", "No payment required. Your instance goes straight into the activation queue.")
                : copy(`Link pembayaran berlaku ${CHECKOUT_MINUTES} menit. Slot Anda ditahan selama itu.`, `The payment link is valid for ${CHECKOUT_MINUTES} minutes. Your slot is reserved for that time.`)}
            </p>
          </div>
        </div>
      </PanelCard>

      <PanelCard title={copy("Instance saya", "My instances")} count={instances.length}>
        {instances.length === 0 ? (
          <Empty title={copy("Belum ada instance", "No instances yet")} hint={copy("Instance yang Anda pesan akan muncul di sini.", "Your hosting instances will appear here after you place an order.")} />
        ) : (
          <ul className="divide-y divide-line border-t border-line">
            {instances.map((inst) => (
              <InstanceRow
                key={inst.id}
                inst={inst}
                periodDays={periodDays}
                canRenew={canRenewAny && formReady}
                renewTitle={!cfg.enabled ? copy("Pemesanan hosting sedang ditutup.", "Hosting orders are currently closed.") : formBlocked}
                pending={pendingFor === inst.id}
                onRenew={() => order.mutate(inst.id)}
                supportUrl={supportUrl}
              />
            ))}
          </ul>
        )}
      </PanelCard>
    </div>
  );
}

function InstanceRow({
  inst,
  periodDays,
  canRenew,
  renewTitle,
  pending,
  onRenew,
  supportUrl,
}: {
  inst: PortalHostingInstance;
  periodDays: number;
  canRenew: boolean;
  renewTitle?: string;
  pending: boolean;
  onRenew: () => void;
  supportUrl: string | null;
}) {
  usePublicLanguage();
  const qc = useQueryClient();
  const view = statusView(inst.status);
  const url = safeHttpUrl(inst.url);
  const secondsLeft = useSecondsLeft(inst.pending_payment_link ? inst.pending_expires_at : undefined);
  // The link stops working for us at the deadline; reload to show the new state.
  useEffect(() => {
    if (secondsLeft === 0) qc.invalidateQueries({ queryKey: HOSTING_QK });
  }, [secondsLeft, qc]);
  const payLink = secondsLeft === 0 ? null : safeHttpUrl(inst.pending_payment_link);
  const awaiting = inst.status === "awaiting_payment";
  const waiting = waitingActivation(inst.status);

  let period: string | null = null;
  if (inst.paid_until) {
    period = copy(`${inst.status === "expired" ? "Berakhir" : "Aktif sampai"} ${formatDateLong(inst.paid_until)}`, `${inst.status === "expired" ? "Expired on" : "Active until"} ${formatDateLong(inst.paid_until)}`);
    if (inst.prepaid_days > 0) period += copy(` (+${inst.prepaid_days} hari berikutnya sudah dibayar)`, ` (+${inst.prepaid_days} additional days already paid)`);
  } else if (inst.prepaid_days > 0) {
    period = copy(`${inst.prepaid_days} hari, dimulai saat instance aktif`, `${inst.prepaid_days} days, starting on activation`);
  }

  return (
    <li className="flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between lg:px-6">
      <div className="min-w-0 space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={view.tone}>{view.label}</Badge>
          {url ? (
            <a
              href={url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex min-w-0 items-center gap-1 break-all font-mono text-[13px] text-link hover:underline"
            >
              {url.replace(/^https?:\/\//, "")}
              <ExternalLink className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            </a>
          ) : (
            <span className="text-[13px] text-fg-muted">
              {awaiting
                ? payLink
                  ? copy("Selesaikan pembayaran untuk memproses pesanan.", "Complete payment to process your order.")
                  : copy("Waktu pembayaran habis. Buat tagihan baru untuk melanjutkan.", "The payment link has expired. Create a new invoice to continue.")
                : waiting
                  ? copy("Pembayaran diterima. Instance sedang menunggu aktivasi oleh admin.", "Payment received. Your instance is awaiting activation by an administrator.")
                  : inst.status === "stopped"
                    ? copy("Instance tidak berjalan.", "The instance is not running.")
                    : copy("Alamat muncul setelah instance aktif.", "The address will appear when your instance is active.")}
            </span>
          )}
        </div>
        {payLink && secondsLeft !== null && (
          <p className="flex items-center gap-1.5 text-[12.5px] text-fg-muted">
            <Clock3 className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            {copy("Link pembayaran berlaku", "Payment link expires in")}{" "}
            <span role="timer" className="font-mono font-medium tabular-nums text-fg">
              {formatMMSS(secondsLeft)}
            </span>
            {copy("lagi", "")}</p>
        )}
        {waiting && (
          <p className="flex items-start gap-1.5 text-[12.5px] text-fg-muted">
            <Clock3 className="mt-0.5 h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            {copy("Aktivasi paling lambat 1x24 jam pada hari kerja. URL dan password muncul di sini setelah aktif.", "Activation takes up to 24 hours on business days. Your URL and password appear here once the instance is active.")}</p>
        )}
        {inst.region_name && (
          <p className="flex items-center gap-1.5 text-[12.5px] text-fg-muted">
            <MapPin className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            {inst.region_name}
            {inst.price_idr > 0 && copy(` · ${formatIDR(inst.price_idr)} per ${periodDays} hari`, ` · ${formatIDR(inst.price_idr)} per ${periodDays} days`)}
          </p>
        )}
        {period && <p className="text-[12.5px] text-fg-muted">{period}</p>}
        {inst.has_password && inst.status === "active" && <PasswordReveal instanceId={inst.id} />}
        {inst.status === "expired" && (
          <p className="text-[12.5px] text-fg-muted">{copy("Perpanjang untuk menambah ", "Renew to add ")}{periodDays} {copy("hari. Data dapat dihapus 7 hari setelah tanggal berakhir.", "days. Data may be deleted seven days after expiry.")}</p>
        )}
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {waiting && supportUrl && <SupportLink href={supportUrl} />}
        {payLink && (
          <a
            href={payLink}
            className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-[13px] font-medium text-fg transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
          >
            <CreditCard className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
            {copy("Lanjutkan pembayaran", "Continue to payment")}</a>
        )}
        {!(awaiting && payLink) && !waiting && (
          <Button variant="secondary" onClick={onRenew} disabled={!canRenew} title={renewTitle}>
            {pending ? <TkSpinnerMark /> : <RefreshCw aria-hidden="true" />}
            {awaiting ? copy("Buat tagihan baru", "Create new invoice") : copy("Perpanjang", "Renew")}
          </Button>
        )}
      </div>
    </li>
  );
}

/** Radio cards for the region of a new instance, with price and stock. */
function RegionPicker({
  regions,
  value,
  periodDays,
  disabled,
  onChange,
}: {
  regions: HostingRegionOffer[];
  value: string;
  periodDays: number;
  disabled: boolean;
  onChange: (id: string) => void;
}) {
  usePublicLanguage();
  const name = useId();
  return (
    <fieldset>
      <legend className="text-[13px] font-medium text-fg">Region</legend>
      <div className="mt-2 grid grid-cols-1 gap-2">
        {regions.map((r) => {
          const checked = r.id === value;
          const stock = r.sold_out ? copy("Habis", "Out of stock") : r.stock < 0 ? copy("Tersedia", "Available") : copy(`Sisa ${r.stock}`, `${r.stock} left`);
          return (
            <label
              key={r.id}
              className={cn(
                "flex cursor-pointer items-center gap-3 rounded-xl border bg-surface px-3 py-2.5 transition-colors focus-within:ring-2 focus-within:ring-accent-500",
                checked ? "border-accent-500" : "border-line hover:bg-hover",
                (disabled || r.sold_out) && "cursor-not-allowed opacity-60",
              )}
            >
              <input
                type="radio"
                name={name}
                value={r.id}
                checked={checked}
                disabled={disabled || r.sold_out}
                onChange={() => onChange(r.id)}
                className="h-4 w-4 shrink-0 accent-accent-500"
              />
              <span className="min-w-0 flex-1">
                <span className="block text-[13px] font-medium text-fg">{r.name}</span>
                <span className="block text-[12px] tabular-nums text-fg-muted">
                  {formatIDR(r.price_idr)} / {periodDays} {copy("hari", "days")}</span>
              </span>
              <span className={cn("shrink-0 text-[12px] tabular-nums", r.sold_out ? "text-bad" : "text-fg-muted")}>{stock}</span>
            </label>
          );
        })}
      </div>
    </fieldset>
  );
}

/** Contact button for customers waiting on activation. */
function SupportLink({ href }: { href: string }) {
  usePublicLanguage();
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-[13px] font-medium text-fg transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
    >
      <MessageCircle className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
      {copy("Hubungi admin", "Contact administrator")}</a>
  );
}

/** Coupon code input with a "check" button and the check result. */
function CouponField({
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
  applied: Extract<HostingCouponCheck, { valid: true }> | null;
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
          <span className="min-w-0">
            {copy("Kupon ", "Coupon ")}<span className="font-mono font-medium">{applied.coupon_code}</span> {copy("terpasang:", "applied:")}{" "}
            {applied.kind === "free"
              ? copy(`gratis ${applied.period_days} hari, tanpa pembayaran`, `free for ${applied.period_days} days, no payment required`)
              : applied.kind === "bonus_days"
              ? copy(`bonus ${applied.bonus_days} hari masa aktif`, `${applied.bonus_days} bonus days`)
              : // A percent cut held at the minimum price shows the real amount.
                applied.discount_type === "percent" && applied.discount_idr === Math.floor((applied.base_idr * applied.discount_value) / 100)
                ? copy(`diskon ${applied.discount_value}%`, `${applied.discount_value}% off`)
                : copy(`potongan ${formatIDR(applied.discount_idr)}`, `save ${formatIDR(applied.discount_idr)}`)}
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

/**
 * The instance's initial dashboard password, hidden until asked for, like an
 * API key. It is fetched on first reveal or copy and kept only in state.
 */
function PasswordReveal({ instanceId }: { instanceId: string }) {
  usePublicLanguage();
  const toast = useToast();
  const [password, setPassword] = useState<string | null>(null);
  const [visible, setVisible] = useState(false);
  const load = useMutation({
    mutationFn: () => fetchPortalHostingPassword(instanceId),
    onError: () => toast.error(copy("Gagal memuat password", "Could not load password"), copy("Coba lagi sebentar lagi.", "Try again in a moment.")),
  });

  const ensure = async (): Promise<string | null> => {
    if (password !== null) return password;
    try {
      const pw = await load.mutateAsync();
      setPassword(pw);
      return pw;
    } catch {
      return null;
    }
  };

  return (
    <div className="space-y-1">
      <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
        <span className="text-fg-muted">Password:</span>
        <code className="rounded bg-hover px-1.5 py-0.5 font-mono text-[12.5px] text-fg">
          {visible && password !== null ? password : "••••••••••••"}
        </code>
        <button
          type="button"
          disabled={load.isPending}
          onClick={async () => {
            if (visible) {
              setVisible(false);
              return;
            }
            if (await ensure()) setVisible(true);
          }}
          aria-label={visible ? copy("Sembunyikan password", "Hide password") : copy("Tampilkan password", "Show password")}
          className="inline-flex h-7 w-7 items-center justify-center rounded text-fg-muted hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:opacity-60"
        >
          {load.isPending ? (
            <TkSpinnerMark />
          ) : visible ? (
            <EyeOff className="h-3.5 w-3.5" aria-hidden="true" />
          ) : (
            <Eye className="h-3.5 w-3.5" aria-hidden="true" />
          )}
        </button>
        <button
          type="button"
          disabled={load.isPending}
          onClick={async () => {
            const pw = await ensure();
            if (!pw) return;
            navigator.clipboard?.writeText(pw).then(
              () => toast.success(copy("Password disalin", "Password copied")),
              () => toast.error(copy("Gagal menyalin password", "Could not copy password")),
            );
          }}
          aria-label={copy("Salin password", "Copy password")}
          className="inline-flex h-7 w-7 items-center justify-center rounded text-fg-muted hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:opacity-60"
        >
          <Copy className="h-3.5 w-3.5" aria-hidden="true" />
        </button>
      </div>
      <p className="text-[12px] text-fg-muted">{copy("Segera ganti password ini dari dashboard 9router setelah login pertama.", "Change this password in the 9router dashboard immediately after your first login.")}</p>
    </div>
  );
}
