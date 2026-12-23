import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { AlertTriangle, CreditCard, Wallet } from "lucide-react";
import {
  checkPortalTokenCoupon,
  createPortalTokenOrder,
  fetchPortalPaymentConfig,
  getPortalTokenKey,
  getPortalTokenPackages,
  getPortalTokenQuote,
  listPortalTokenKeys,
  PortalAPIError,
  priceChangedQuote,
  type PortalTokenQuote,
  type TokenKeyFamily,
  type TokenKeyView,
  type TokenPackageOffer,
} from "../../lib/api";
import { Badge, Button, Input, SegmentedControl, Select } from "../../components/ui";
import { TurnstileWidget, useTurnstileSiteKey } from "../../components/TurnstileWidget";
import { useToast } from "../../components/Toast";
import { formatTokens } from "../../lib/format";
import { groupOffersByFamily } from "../../lib/publicApi";
import { safeHttpUrl } from "../../lib/safeUrl";
import {
  KEY_NAME_MAX, UNKNOWN_PURCHASE_OUTCOME, afterPurchase, discountedIDR, formatMicrosUSD, idrToMicrosUp, keyLabel, keyNameError, purchaseAttempt,
  provesNotBought, purchaseResultOf, purchaseSig, quoteIsComplete, type PurchaseAttempt, type TokenErrorInfo,
} from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import { CouponField } from "./CouponField";
import { CTA, ChoiceCell, Empty, LoadError, ORDER, PageHeader, PanelCard, SUMMARY, TEXT_LINK, Spinner } from "./components";
import {
  ErrorNote, KeyShownModal, RequireCreditKey, TOKEN_KEYS_QK, TOKEN_ORDERS_QK, TOKEN_PACKAGES_QK, TOKEN_STATUS_QK, discountPct,
  errorInfo, formatDate, formatIDR,
} from "./tokenPackage";

const TITLE = "Buy Package";
const QUOTE_QK = "portal-token-quote";
const COUPON_QK = "portal-token-coupon";
/** The key picker lists this many keys; Top up on the key list reaches the rest. */
const KEY_PICKER_LIMIT = 100;

const COUNT = new Intl.NumberFormat("en-US");

type Target = "new" | "existing";
type PayMethod = "balance" | "gateway";

/** Validity and key limits of a tokens package, in one line. */
function packageTerms(p: TokenPackageOffer): string {
  const parts = [copy(`${p.days} hari`, `${p.days} ${p.days === 1 ? "day" : "days"}`)];
  if (p.rpm_limit != null) parts.push(`${COUNT.format(p.rpm_limit)} RPM`);
  if (p.concurrency_limit != null) parts.push(copy(`${COUNT.format(p.concurrency_limit)} request bersamaan`, `${COUNT.format(p.concurrency_limit)} concurrent`));
  return parts.join(" · ");
}

/**
 * A price, with the normal price struck through when the user's discount
 * lowers it, and the price in dollars underneath once the rate is known.
 */
function Price({ normal, pay, usdMicros, className }: { normal: number; pay: number; usdMicros?: number | null; className: string }) {
  usePublicLanguage();
  const discounted = pay < normal;
  return (
    <span className="flex flex-col items-end leading-tight">
      {discounted && (
        <s className="text-[12px] font-normal tabular-nums text-fg-muted">
          <span className="sr-only">{copy("Harga normal ", "Normal price ")}</span>
          {formatIDR(normal)}
        </s>
      )}
      <span className={className}>
        {discounted && <span className="sr-only">{copy("Hargamu ", "Your price ")}</span>}
        {formatIDR(discounted ? pay : normal)}
      </span>
      {usdMicros != null && (
        <span className="mt-0.5 text-[12px] font-normal tabular-nums text-fg-muted">
          <span className="sr-only">{copy("Dalam USD, sekitar ", "In US dollars, about ")}</span>
          <span aria-hidden="true">≈ </span>
          {formatMicrosUSD(usdMicros)}
        </span>
      )}
    </span>
  );
}

function PackageRow({
  pkg, selected, volumeSave, userDiscount, rateMicros, onSelect,
}: {
  pkg: TokenPackageOffer;
  selected: boolean;
  volumeSave: number;
  userDiscount: number;
  /** Micro-IDR per USD from the quote; 0 until it loads. */
  rateMicros: number;
  onSelect: () => void;
}) {
  usePublicLanguage();
  const isDays = pkg.kind === "days";
  const pay = discountedIDR(pkg.price_idr, userDiscount);
  return (
    <ChoiceCell selected={selected} onSelect={onSelect} className="border-b border-r border-line">
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="text-[14px] leading-5 text-fg-muted">{pkg.name}</span>
          {pkg.featured && <Badge tone="accent">{copy("Rekomendasi", "Recommended")}</Badge>}
          {volumeSave > 0 && <Badge tone="success">{copy("Hemat ", "Save ")}{volumeSave}%</Badge>}
        </span>
        <span className="tk-display text-[18px] leading-tight tabular-nums text-fg">
          {isDays ? copy(`+${pkg.days} hari`, `+${pkg.days} days`) : copy(`${formatTokens(pkg.tokens)} token`, `${formatTokens(pkg.tokens)} tokens`)}
        </span>
        <span className="text-[12px] tabular-nums text-fg-muted">
          {isDays ? copy(`Perpanjang masa aktif ${pkg.family.name} pada key, tanpa menambah token`, `Extends the key's ${pkg.family.name} expiry, no tokens`) : packageTerms(pkg)}
        </span>
      </span>
      <span className="shrink-0 self-center">
        <Price
          normal={pkg.price_idr}
          pay={pay}
          usdMicros={idrToMicrosUp(pay, rateMicros)}
          className="text-[16px] font-semibold tabular-nums text-fg"
        />
      </span>
    </ChoiceCell>
  );
}

/** A titled list of packages to choose from. */
function PackageGroup({ legend, children }: { legend: string; children: ReactNode }) {
  usePublicLanguage();
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="overflow-hidden border-t border-line">
      <p id={id} className="border-b border-line px-4 py-2.5 text-[12px] font-medium text-fg-muted lg:px-6">{legend}</p>
      {/* Each cell draws its own right and bottom line; the outer ones are
          clipped, so an unfinished last row stays open. */}
      <div className="-mb-px -mr-px grid grid-cols-1 xl:grid-cols-2">{children}</div>
    </div>
  );
}

/** Where the chosen key stands in a family, in a few words. */
function balanceNote(f: TokenKeyFamily | undefined, target: Target): string {
  if (target === "new") return copy("Key baru, belum ada saldo", "New key, no balance yet");
  if (!f) return copy("Key ini belum memiliki saldo", "No balance on this key yet");
  if (!f.active) return copy(`Kedaluwarsa ${formatDate(f.expires_at)}`, `Expired ${formatDate(f.expires_at)}`);
  return copy(`Sisa ${formatTokens(f.tokens_left)} token hingga ${formatDate(f.expires_at)}`, `${formatTokens(f.tokens_left)} tokens left, until ${formatDate(f.expires_at)}`);
}

/** One family's packages, with its models and the chosen key's balance in it. */
function FamilyBlock({ name, models, note, children }: {
  name: string;
  models: string[];
  note: string;
  children: ReactNode;
}) {
  usePublicLanguage();
  const id = useId();
  return (
    <section aria-labelledby={id} className="border-b border-line last:border-b-0">
      <div className="space-y-1 px-4 py-4 lg:px-6">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
          <h3 id={id} className="tk-display text-[16px] text-fg">{name}</h3>
          <p className="text-[12.5px] tabular-nums text-fg-muted">{note}</p>
        </div>
        <p className="font-mono text-[12.5px] text-fg-muted [overflow-wrap:anywhere]">
          {models.length > 0 ? models.join(", ") : copy("Belum ada model yang tersedia", "No model listed right now")}
        </p>
      </div>
      {children}
    </section>
  );
}

/** One way to pay, drawn as a choice cell; a disabled one says why. */
function PayOption({ selected, disabled, onSelect, icon: Icon, title, children }: {
  selected: boolean;
  disabled: boolean;
  onSelect: () => void;
  icon: typeof Wallet;
  title: string;
  children: ReactNode;
}) {
  usePublicLanguage();
  return (
    <button
      type="button"
      aria-pressed={selected}
      disabled={disabled}
      onClick={onSelect}
      className={`flex w-full items-start gap-3 border-b border-line px-3 py-3 text-left transition-colors last:border-b-0 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500 disabled:cursor-not-allowed ${
        selected ? "bg-subtle" : "bg-surface hover:bg-hover"
      }`}
    >
      <span className={`whitespace-pre font-mono text-[13px] leading-5 ${selected ? "text-link" : "text-fg-muted"}`} aria-hidden="true">
        {selected ? "(x)" : "( )"}
      </span>
      <span className="min-w-0 flex-1">
        <span className={`flex items-center gap-1.5 text-[13px] font-medium ${disabled ? "text-fg-muted" : "text-fg"}`}>
          <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {title}
        </span>
        <span className="mt-0.5 block text-[12.5px] leading-relaxed text-fg-muted">{children}</span>
      </span>
    </button>
  );
}

export function PortalTokenBuyPage() {
  usePublicLanguage();
  return (
    <RequireCreditKey title={moduleCopy(TITLE)}>
      <TokenBuy />
    </RequireCreditKey>
  );
}

function TokenBuy() {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const wantKey = params.get("key");
  const wantFamily = params.get("family");

  const offers = useQuery({ queryKey: TOKEN_PACKAGES_QK, queryFn: getPortalTokenPackages, retry: false });
  const keyList = useQuery({
    queryKey: [...TOKEN_KEYS_QK, "picker"],
    queryFn: () => listPortalTokenKeys({ limit: KEY_PICKER_LIMIT }),
    retry: false,
  });
  // A key from the list's Top up may sit past the picker's first page.
  const wanted = useQuery({
    queryKey: [...TOKEN_KEYS_QK, "one", wantKey],
    queryFn: () => getPortalTokenKey(wantKey ?? ""),
    enabled: !!wantKey && !!keyList.data && !keyList.data.items.some((k) => k.id === wantKey),
    retry: false,
  });
  const payCfg = useQuery({ queryKey: ["portal-payment-config"], queryFn: fetchPortalPaymentConfig, retry: false });

  const [pickedId, setPickedId] = useState<string | null>(() => params.get("package"));
  const [target, setTarget] = useState<Target>(wantKey ? "existing" : "new");
  const [keyId, setKeyId] = useState<string>(wantKey ?? "");
  const [keyName, setKeyName] = useState("");
  const [payMethod, setPayMethod] = useState<PayMethod>("balance");
  const [refusal, setRefusal] = useState<TokenErrorInfo | null>(null);
  const [couponInput, setCouponInput] = useState("");
  /** The code being priced; "" for none. */
  const [couponCode, setCouponCode] = useState("");
  const [couponNote, setCouponNote] = useState<string | null>(null);
  /**
   * The coupon quote of a purchase whose outcome is unknown. If that purchase
   * went through, a new check answers "already used"; falling back to the
   * normal price then would make the next press of Pay a second purchase.
   */
  const [unconfirmedQuote, setUnconfirmedQuote] = useState<PortalTokenQuote | null>(null);
  const siteKey = useTurnstileSiteKey();
  const [turnstileToken, setTurnstileToken] = useState("");
  const [resetSignal, setResetSignal] = useState(0);
  const termsId = useId();
  const nameId = useId();
  const [accepted, setAccepted] = useState(false);
  const [termsNotice, setTermsNotice] = useState<string | null>(null);
  const [newKey, setNewKey] = useState<string | null>(null);

  // Keys that can be topped up: enabled ones, plus the wanted one.
  const keys: TokenKeyView[] = (() => {
    const list = (keyList.data?.items ?? []).filter((k) => !k.disabled);
    if (wanted.data && !wanted.data.disabled && !list.some((k) => k.id === wanted.data.id)) list.unshift(wanted.data);
    return list;
  })();
  const targetKey = target === "existing" ? keys.find((k) => k.id === keyId) : undefined;

  // With no key chosen yet, pick the first one once the list is in.
  useEffect(() => {
    if (target === "existing" && !keyId && keys.length > 0) setKeyId(keys[0].id);
  }, [target, keyId, keys]);

  const onSale = offers.data?.on_sale ?? false;
  const balances = new Map((targetKey?.families ?? []).map((f) => [f.id, f]));
  const groups = groupOffersByFamily(offers.data?.packages ?? [])
    .map((g) => {
      const tokens = g.packages.filter((p) => p.kind === "tokens");
      // Extra days only extend a balance on this key that is still running.
      const days = balances.get(g.id)?.active ? g.packages.filter((p) => p.kind === "days") : [];
      const base = tokens.reduce<TokenPackageOffer | undefined>((a, p) => (!a || p.tokens < a.tokens ? p : a), undefined);
      return { ...g, tokens, days, base, hiddenDays: g.packages.some((p) => p.kind === "days") && days.length === 0 };
    })
    .filter((g) => g.tokens.length > 0 || g.days.length > 0)
    .sort((a, b) => Number(b.id === wantFamily) - Number(a.id === wantFamily));
  const all = groups.flatMap((g) => [...g.tokens, ...g.days]);
  const picked = all.find((p) => p.id === pickedId) ?? null;

  // The discount is the same for every package, so before a pick the first
  // package's quote is enough to show the user's prices.
  const quoteFor = picked?.id ?? all[0]?.id ?? "";
  const quote = useQuery({
    queryKey: [QUOTE_QK, quoteFor],
    queryFn: () => getPortalTokenQuote(quoteFor),
    enabled: !!quoteFor && onSale,
    retry: false,
  });
  const q = quote.data && quote.data.package_id === quoteFor ? quote.data : undefined;
  const userDiscount = q?.discount_pct ?? 0;
  // The admin's USD rate, manual or auto-refreshed, as the quote used it.
  const rateMicros = q?.rate_micros ?? 0;
  const plainQuote = picked && q?.package_id === picked.id ? q : undefined;

  // The coupon is priced again for each package it is tried on.
  const pickedPkgId = picked?.id ?? "";
  const couponQuery = useQuery({
    queryKey: [COUPON_QK, couponCode, pickedPkgId],
    queryFn: () => checkPortalTokenCoupon(couponCode, pickedPkgId),
    enabled: !!couponCode && !!pickedPkgId && onSale,
    retry: false,
  });
  const couponChecking = !!couponCode && !!pickedPkgId && couponQuery.isFetching;
  // A refused coupon keeps its reason in the field, and the price shown (and
  // paid) is the one without it.
  const heldQuote = unconfirmedQuote && unconfirmedQuote.package_id === pickedPkgId ? unconfirmedQuote : undefined;
  const couponQuote = heldQuote ?? (couponCode && pickedPkgId && !couponQuery.isError ? couponQuery.data : undefined);
  const couponError = couponNote ?? (!heldQuote && couponCode && pickedPkgId && couponQuery.isError && !couponQuery.isFetching ? errorInfo(couponQuery.error).message : null);
  const pickedQuote = couponQuote ?? plainQuote;

  const minGateway = payCfg.data?.min_topup_idr ? formatIDR(payCfg.data.min_topup_idr) : undefined;
  const gatewayAllowed = pickedQuote ? pickedQuote.gateway_allowed : true;
  const balanceShort = !!pickedQuote && pickedQuote.pay_micros > pickedQuote.balance_micros;
  const method: PayMethod = payMethod === "gateway" && !gatewayAllowed ? "balance" : payMethod;

  const nameError = target === "new" ? localizedNameError(keyName, false) : null;
  const targetMissing = target === "existing" && !targetKey;

  // One idempotency key per purchase attempt: pressing Pay again for the same
  // choice reuses it, so a purchase whose answer was lost is not paid twice.
  const attempt = useRef<PurchaseAttempt | null>(null);
  // A second answer in the same tick must not hide a key that is on screen.
  const keyOnScreen = useRef(false);
  const refreshAfterPurchase = () => {
    qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
    qc.invalidateQueries({ queryKey: TOKEN_ORDERS_QK });
    qc.invalidateQueries({ queryKey: TOKEN_KEYS_QK });
    qc.invalidateQueries({ queryKey: [QUOTE_QK] });
    qc.invalidateQueries({ queryKey: ["portal-topups"] });
    qc.invalidateQueries({ queryKey: [COUPON_QK] });
  };
  const buy = useMutation({
    // The answer can hold a new key's plaintext; keep it out of the cache.
    gcTime: 0,
    mutationFn: ({ pkg, quoted }: { pkg: TokenPackageOffer; quoted: PortalTokenQuote }) => {
      const keyIdArg = target === "existing" ? keyId : undefined;
      const newName = target === "existing" ? undefined : keyName.trim() || undefined;
      const sig = purchaseSig({ packageId: pkg.id, payMethod: method, keyId: keyIdArg, newName, coupon: quoted.coupon_code });
      attempt.current = purchaseAttempt(attempt.current, sig, () => crypto.randomUUID());
      return createPortalTokenOrder({
        package_id: pkg.id,
        terms_version: offers.data?.terms_version ?? "",
        idempotency_key: attempt.current.key,
        turnstile_token: turnstileToken || undefined,
        pay_method: method,
        ...(method === "balance" ? { expected_pay_micros: quoted.pay_micros } : { expected_pay_idr: quoted.pay_idr }),
        ...(target === "existing" ? { key_id: keyId } : { key_name: newName }),
        ...(quoted.coupon_code ? { coupon_code: quoted.coupon_code } : {}),
      });
    },
    onSuccess: (res) => {
      attempt.current = afterPurchase(attempt.current, { kind: "success" });
      setUnconfirmedQuote(null);
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
      refreshAfterPurchase();
      if (method === "gateway") {
        const link = safeHttpUrl(res.payment_link_url ?? "");
        if (link) {
          window.location.href = link;
        } else {
          toast.error(copy("Tautan pembayaran tidak valid", "Invalid payment link"));
          buy.reset();
        }
        return;
      }
      if (res.key) {
        keyOnScreen.current = true;
        setNewKey(res.key);
        return;
      }
      if (keyOnScreen.current) return;
      toast.success(copy("Paket berhasil dibeli", "Package bought"), target === "existing" && targetKey ? copy(`Token ditambahkan ke ${keyLabel(targetKey)}.`, `Tokens added to ${keyLabel(targetKey)}.`) : copy("Key barumu sudah siap. Buka dari daftar untuk melihatnya.", "Your new key is ready. Open it in the list to show it."));
      navigate(portal("/token"));
    },
    onError: (e: Error, { quoted }) => {
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
      const status = e instanceof PortalAPIError ? e.status : undefined;
      const code = e instanceof PortalAPIError ? e.code : undefined;
      const result = purchaseResultOf(status, code);
      attempt.current = afterPurchase(attempt.current, result);
      if (provesNotBought(code)) setUnconfirmedQuote(null);
      if (result.kind === "unknown") {
        if (quoted.coupon_code) setUnconfirmedQuote(quoted);
        setRefusal({ ...UNKNOWN_PURCHASE_OUTCOME, message: copy("Pembelian ini belum dapat dikonfirmasi. Aman untuk menekan Bayar lagi tanpa mengubah pilihan: transaksi yang sama akan diulang dan tidak akan ditagih dua kali. Kamu juga bisa memeriksa pesanan terlebih dahulu.", UNKNOWN_PURCHASE_OUTCOME.message) });
        refreshAfterPurchase();
        return;
      }
      if (code === "terms_not_accepted") {
        setAccepted(false);
        setTermsNotice(copy("Ketentuan Paket Token diperbarui. Baca kembali lalu centang persetujuan untuk melanjutkan.", "The token package terms were updated. Read them again, then tick the box to continue."));
        qc.invalidateQueries({ queryKey: TOKEN_PACKAGES_QK });
        return;
      }
      const fresh = priceChangedQuote(e);
      if (fresh) {
        // Show the new price; buying at it takes another press of Pay.
        const freshKey = fresh.coupon_code ? [COUPON_QK, fresh.coupon_code, fresh.package_id] : [QUOTE_QK, fresh.package_id];
        if (quoteIsComplete(fresh)) qc.setQueryData(freshKey, fresh);
        else qc.invalidateQueries({ queryKey: freshKey });
        setRefusal({
          message: copy(`Harga berubah menjadi ${formatIDR(fresh.pay_idr)}${method === "balance" && fresh.pay_micros > 0 ? ` (${formatMicrosUSD(fresh.pay_micros)} dari saldo)` : ""}. Periksa lalu tekan Bayar kembali jika setuju dengan harga baru.`, `The price changed to ${formatIDR(fresh.pay_idr)}${
            method === "balance" && fresh.pay_micros > 0 ? ` (${formatMicrosUSD(fresh.pay_micros)} from your balance)` : ""
          }. Check it, then press Pay again to buy at the new price.`),
          action: "none",
        });
        return;
      }
      setRefusal(errorInfo(e, minGateway));
      if (code === "price_changed") {
        qc.invalidateQueries({ queryKey: [QUOTE_QK] });
        qc.invalidateQueries({ queryKey: [COUPON_QK] });
      }
      // The check gives the same refusal and brings the normal price back.
      if (code?.startsWith("coupon_")) qc.invalidateQueries({ queryKey: [COUPON_QK] });
      if (code === "no_active_package" || code === "family_not_on_sale" || code === "package_not_found") {
        setPickedId(null);
        qc.invalidateQueries({ queryKey: TOKEN_PACKAGES_QK });
      }
      if (code === "token_key_disabled" || code === "key_not_found") qc.invalidateQueries({ queryKey: TOKEN_KEYS_QK });
      if (code === "below_gateway_minimum") setPayMethod("balance");
      if (code === "insufficient_balance" || code === "balance_changed") {
        qc.invalidateQueries({ queryKey: [QUOTE_QK] });
        qc.invalidateQueries({ queryKey: [COUPON_QK] });
      }
    },
  });

  // Back from the payment page restores this page from the bfcache with the
  // buy mutation still in its success state.
  const { reset: resetBuy } = buy;
  useEffect(() => {
    const onShow = (e: PageTransitionEvent) => {
      if (!e.persisted) return;
      resetBuy();
      setResetSignal((n) => n + 1);
    };
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, [resetBuy]);

  if (offers.isLoading || keyList.isLoading) return <Spinner />;
  if (offers.isError || !offers.data) {
    return <LoadError message={offers.error instanceof Error ? offers.error.message : copy("Gagal memuat paket", "Failed to load packages")} />;
  }
  if (keyList.isError) return <LoadError message={errorInfo(keyList.error).message} />;

  const clearRefusal = () => {
    setRefusal(null);
    buy.reset();
  };
  const applyCoupon = () => {
    const code = couponInput.trim();
    clearRefusal();
    if (!code || !picked) {
      setCouponNote(code ? copy("Pilih paket terlebih dahulu, lalu cek kuponnya.", "Choose a package first, then apply the coupon.") : copy("Masukkan kode kupon.", "Enter a coupon code."));
      return;
    }
    setCouponNote(null);
    if (code === couponCode) void couponQuery.refetch();
    else setCouponCode(code);
  };
  const pay = () => {
    if (!picked || !pickedQuote) return;
    const typed = couponInput.trim();
    if (typed && typed !== couponCode) {
      // A code typed but never applied would be paid at the normal price.
      applyCoupon();
      setRefusal({
        message: copy("Kode kupon belum dicek, jadi kami cek dulu. Periksa totalnya, lalu tekan Bayar lagi.", "The coupon code was not applied yet, so we are checking it first. Check the total, then press Pay again."),
        action: "none",
      });
      return;
    }
    buy.mutate({ pkg: picked, quoted: pickedQuote });
  };
  const blocked =
    !onSale || !picked || !accepted || buy.isPending || buy.isSuccess || (!!siteKey && !turnstileToken) ||
    !!nameError || targetMissing || !pickedQuote || quote.isFetching || couponChecking || (method === "balance" && balanceShort);

  return (
    <div className="tk-page">
      <PageHeader
        title={moduleCopy(TITLE)}
        subtitle={
          <>
            {copy("Buat key token baru atau tambah token pada key yang sudah ada. Bayar dengan saldo atau melalui gerbang pembayaran.", "Buy a new token key or top up one you have. Pay from your balance or through the payment gateway.")}{" "}
            <Link to={portal("/token/orders")} className={TEXT_LINK}>{copy("Lihat pesanan", "See your orders")}</Link>
          </>
        }
      />

      <PanelCard
        title={copy("Beli token", "Buy tokens")}
        subtitle={copy("Setiap key memiliki saldo dan masa aktif per keluarga model. Token tidak dapat dipindah antar keluarga atau key, dan daftar model setiap keluarga bisa berubah.", "Each model family has its own balance and expiry on each key. Tokens never move between families or keys, and the models in a family can change.")}
      >
        {groups.length === 0 ? (
          onSale ? (
            <Empty title={copy("Belum ada paket yang dijual", "No packages for sale")} />
          ) : (
            <Empty title={copy("Paket token belum tersedia saat ini", "Token packages are not available right now")} hint={copy("Silakan cek kembali nanti.", "Check back later.")} />
          )
        ) : (
          <div className={ORDER}>
            <div className="min-w-0">
              {refusal && <ErrorNote info={refusal} />}
              {userDiscount > 0 && (
                <p className="border-b border-line bg-ok/10 px-4 py-3 text-[13px] text-fg lg:px-6">
                  {copy("Kamu mendapat diskon ", "You get ")}{userDiscount}{copy("% untuk semua paket. Harga di bawah sudah termasuk diskon.", "% off every package. Prices below already include it.")}</p>
              )}
              {groups.map((g) => (
                <FamilyBlock key={g.id} name={g.name} models={g.models} note={balanceNote(balances.get(g.id), target)}>
                  {g.tokens.length > 0 && (
                    <PackageGroup legend={copy(`Token ${g.name}`, `${g.name} tokens`)}>
                      {g.tokens.map((p) => (
                        <PackageRow
                          key={p.id}
                          pkg={p}
                          selected={pickedId === p.id}
                          volumeSave={discountPct(p, g.base)}
                          userDiscount={userDiscount}
                          rateMicros={rateMicros}
                          onSelect={() => {
                            setPickedId(p.id);
                            clearRefusal();
                          }}
                        />
                      ))}
                    </PackageGroup>
                  )}
                  {g.days.length > 0 && (
                    <PackageGroup legend={copy(`Perpanjangan ${g.name}`, `${g.name} extra days`)}>
                      {g.days.map((p) => (
                        <PackageRow
                          key={p.id}
                          pkg={p}
                          selected={pickedId === p.id}
                          volumeSave={0}
                          userDiscount={userDiscount}
                          rateMicros={rateMicros}
                          onSelect={() => {
                            setPickedId(p.id);
                            clearRefusal();
                          }}
                        />
                      ))}
                    </PackageGroup>
                  )}
                  {g.hiddenDays && (
                    <p className="border-t border-line px-4 py-2.5 text-[12.5px] text-fg-muted lg:px-6">
                      {copy("Perpanjangan ", "Extra days for ")}{g.name} {copy("tersedia saat key yang dipilih memiliki saldo ", "open once the chosen key holds an active ")}{g.name} {copy("aktif.", "balance.")}</p>
                  )}
                </FamilyBlock>
              ))}
            </div>

            <div className={SUMMARY}>
              {!onSale && (
                <p role="status" className="mb-4 rounded-lg border border-line bg-surface px-3 py-2.5 text-[12.5px] text-fg">
                  {copy("Pembayaran belum tersedia, sehingga paket belum bisa dibeli saat ini.", "Payment is not available yet, so packages cannot be bought right now.")}</p>
              )}

              <p className="text-[13px] font-medium text-fg">{copy("Tujuan token", "Tokens go to")}</p>
              <SegmentedControl<Target>
                className="mt-2"
                label={copy("Tujuan token", "Tokens go to")}
                value={target}
                onChange={(t) => {
                  setTarget(t);
                  clearRefusal();
                  // Extra days of the old key may not apply to the new target.
                  if (picked?.kind === "days") setPickedId(null);
                }}
                options={[
                  { value: "new", label: copy("Key baru", "New key") },
                  { value: "existing", label: copy("Key yang sudah ada", "Existing key"), disabled: keys.length === 0 },
                ]}
              />
              {target === "new" ? (
                <div className="mt-3 space-y-1.5">
                  <label htmlFor={nameId} className="block text-[12.5px] text-fg-muted">{copy("Nama key baru (opsional)", "Name of the new key (optional)")}</label>
                  <Input
                    id={nameId}
                    value={keyName}
                    onChange={(e) => setKeyName(e.target.value)}
                    maxLength={KEY_NAME_MAX}
                    placeholder={copy("Nama pelanggan atau aplikasi", "customer or app name")}
                    autoComplete="off"
                    aria-invalid={!!nameError}
                  />
                  {nameError && <p className="text-[12px] text-bad">{nameError}</p>}
                </div>
              ) : (
                <div className="mt-3 space-y-1.5">
                  <label htmlFor={nameId} className="block text-[12.5px] text-fg-muted">{copy("Key tujuan tambah token", "Key to top up")}</label>
                  <Select
                    id={nameId}
                    value={keyId}
                    onChange={(e) => {
                      setKeyId(e.target.value);
                      clearRefusal();
                      if (picked?.kind === "days") setPickedId(null);
                    }}
                  >
                    {keys.map((k) => (
                      <option key={k.id} value={k.id}>
                        {k.name.trim() ? `${k.name.trim()} (${k.display})` : k.display}
                      </option>
                    ))}
                  </Select>
                  {(keyList.data?.next ?? "") !== "" && (
                    <p className="text-[12px] text-fg-muted">
                      {copy("Menampilkan ", "Showing your first ")}{KEY_PICKER_LIMIT} {copy("key pertama. Untuk key lainnya, pilih Tambah token di halaman", "keys. For another key, use Top up on the")}{" "}
                      <Link to={portal("/token")} className={TEXT_LINK}>{copy("Key token", "Token keys")}</Link>{copy(".", " page.")}</p>
                  )}
                </div>
              )}

              <div className="mt-5 border-t border-line pt-5">
                <CouponField
                  value={couponInput}
                  onChange={(v) => {
                    setCouponInput(v);
                    setCouponNote(null);
                    // The code being typed is no longer the one priced.
                    setCouponCode("");
                    setUnconfirmedQuote(null);
                    clearRefusal();
                  }}
                  applied={
                    couponQuote?.coupon_code
                      ? { code: couponQuote.coupon_code, benefit: copy(`potongan ${formatIDR(couponQuote.coupon_idr ?? 0)}`, `${formatIDR(couponQuote.coupon_idr ?? 0)} off`) }
                      : null
                  }
                  error={couponError}
                  checking={couponChecking}
                  disabled={!onSale || buy.isPending}
                  onCheck={applyCoupon}
                  onClear={() => {
                    setCouponInput("");
                    setCouponCode("");
                    setCouponNote(null);
                    setUnconfirmedQuote(null);
                    clearRefusal();
                  }}
                />
              </div>

              <dl className="mt-5 space-y-3 border-t border-line pt-5">
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">{copy("Paket", "Package")}</dt>
                  <dd className="min-w-0 truncate text-[13px] font-medium text-fg">{picked ? `${picked.family.name}, ${picked.name}` : "-"}</dd>
                </div>
                {pickedQuote && pickedQuote.discount_pct > 0 && (
                  <div className="flex items-baseline justify-between gap-3">
                    <dt className="text-[13px] text-fg-muted">{copy("Diskonmu", "Your discount")}</dt>
                    <dd className="text-[13px] font-medium tabular-nums text-ok">{pickedQuote.discount_pct}{copy("% diskon", "% off")}</dd>
                  </div>
                )}
                {pickedQuote?.coupon_code && (
                  <div className="flex items-baseline justify-between gap-3">
                    <dt className="min-w-0 text-[13px] text-fg-muted [overflow-wrap:anywhere]">{copy("Kupon ", "Coupon ")}{pickedQuote.coupon_code}</dt>
                    <dd className="shrink-0 text-[13px] font-medium tabular-nums text-ok">-{formatIDR(pickedQuote.coupon_idr ?? 0)}</dd>
                  </div>
                )}
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">{copy("Total bayar", "You pay")}</dt>
                  <dd>
                    {picked && pickedQuote ? (
                      <>
                        <Price
                          normal={pickedQuote.normal_idr}
                          pay={pickedQuote.pay_idr}
                          usdMicros={pickedQuote.pay_micros > 0 ? pickedQuote.pay_micros : null}
                          className="text-[18px] font-semibold tabular-nums text-fg"
                        />
                        {pickedQuote.rate_micros > 0 && (
                          <span className="mt-0.5 block text-right text-[12px] tabular-nums text-fg-muted">
                            {copy("dengan kurs ", "at ")}{formatIDR(pickedQuote.rate_micros / 1e6)} {copy("per USD", "per USD")}</span>
                        )}
                      </>
                    ) : picked && quote.isFetching ? (
                      <span className="text-[13px] text-fg-muted">{copy("Memeriksa harga…", "Checking price…")}</span>
                    ) : (
                      <span className="text-[18px] font-semibold text-fg">-</span>
                    )}
                  </dd>
                </div>
              </dl>
              {picked && quote.isError && <p role="alert" className="mt-2 text-[12.5px] text-bad">{errorInfo(quote.error).message}</p>}

              <p className="mt-5 text-[13px] font-medium text-fg" id={`${termsId}-pay`}>{copy("Metode pembayaran", "Pay with")}</p>
              <div role="group" aria-labelledby={`${termsId}-pay`} className="mt-2 overflow-hidden rounded-lg border border-line">
                <PayOption
                  selected={method === "balance"}
                  disabled={!onSale}
                  onSelect={() => {
                    setPayMethod("balance");
                    clearRefusal();
                  }}
                  icon={Wallet}
                  title={copy("Saldo", "Balance")}
                >
                  {pickedQuote ? (
                    <>
                      <span className="tabular-nums">{formatMicrosUSD(pickedQuote.balance_micros)}</span> {copy("sekarang,", "now,")}{" "}
                      <span className="tabular-nums">{formatMicrosUSD(Math.max(0, pickedQuote.balance_after_micros))}</span> {copy("setelah pembayaran.", "after.")}{balanceShort && copy(" Saldo tidak cukup untuk paket ini.", " Not enough for this package.")}
                    </>
                  ) : (
                    copy("Langsung dibayar dari saldo AI PAYG, tanpa minimum.", "Paid at once from your AI PAYG balance, no minimum.")
                  )}
                </PayOption>
                <PayOption
                  selected={method === "gateway"}
                  disabled={!onSale || !gatewayAllowed}
                  onSelect={() => {
                    setPayMethod("gateway");
                    clearRefusal();
                  }}
                  icon={CreditCard}
                  title={copy("Gerbang pembayaran", "Payment gateway")}
                >
                  {gatewayAllowed
                    ? copy("Bayar via transfer bank atau e-wallet di halaman pembayaran.", "Pay by bank transfer or e-wallet on the payment page.")
                    : copy(`Tidak tersedia: harga di bawah batas minimum pembayaran${minGateway ? ` sebesar ${minGateway}` : ""}. Gunakan saldo.`, `Not available: this price is below the gateway minimum${minGateway ? ` of ${minGateway}` : ""}. Pay from your balance.`)}
                </PayOption>
              </div>
              {method === "balance" && balanceShort && (
                <p className="mt-2 text-[12.5px] text-fg">
                  {copy("Saldo tidak mencukupi.", "Your balance is too low.")}{" "}
                  <Link to={portal("/topup")} className={TEXT_LINK}>{copy("Isi saldo", "Top up your balance")}</Link>
                  {gatewayAllowed ? copy(" atau bayar melalui gerbang pembayaran.", " or pay through the payment gateway.") : "."}
                </p>
              )}

              <div className="mt-5 border-t border-line pt-5">
                <label htmlFor={termsId} className="flex cursor-pointer items-start gap-2.5 text-[13px] text-fg">
                  <input
                    id={termsId}
                    type="checkbox"
                    className="mt-0.5 h-4 w-4 shrink-0 rounded border-input accent-accent-500"
                    checked={accepted}
                    disabled={!onSale}
                    onChange={(e) => {
                      setAccepted(e.target.checked);
                      if (e.target.checked) setTermsNotice(null);
                    }}
                  />
                  <span>
                    {copy("Saya telah membaca dan menyetujui", "I have read and agree to the")}{" "}
                    <a href="/ketentuan#paket-token" target="_blank" rel="noopener noreferrer" className={TEXT_LINK}>
                      {copy("Ketentuan Paket Token", "Paket Token terms")}</a>
                    .
                  </span>
                </label>
                <p className="mt-1.5 pl-[26px] text-[12px] text-fg-muted">
                  {copy("Sisa token hangus saat masa aktif keluarga model berakhir.", "Tokens left when a family expires are forfeited.")}{offers.data.terms_version ? copy(` Versi ${offers.data.terms_version}.`, ` Version ${offers.data.terms_version}.`) : ""}
                </p>
              </div>
              {termsNotice && (
                <div role="alert" className="mt-3 flex items-start gap-2.5 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2.5">
                  <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                  <p className="text-[12.5px] text-fg">{termsNotice}</p>
                </div>
              )}
              {onSale && (
                <TurnstileWidget
                  siteKey={siteKey}
                  onToken={setTurnstileToken}
                  resetSignal={resetSignal}
                  className="mt-4 flex justify-center"
                />
              )}
              <Button className={`mt-5 w-full ${CTA}`} onClick={pay} disabled={blocked}>
                {method === "balance" ? <Wallet aria-hidden="true" /> : <CreditCard aria-hidden="true" />}
                {buy.isPending
                  ? method === "balance" ? copy("Memproses pembayaran…", "Paying…") : copy("Menyiapkan pembayaran…", "Starting payment…")
                  : method === "balance" ? copy("Bayar dari saldo", "Pay from balance") : copy("Lanjut ke pembayaran", "Continue to payment")}
              </Button>
            </div>
          </div>
        )}
      </PanelCard>

      {newKey && (
        <KeyShownModal
          title={copy("Key token barumu", "Your new token key")}
          value={newKey}
          note={copy("Salin ke aplikasimu. Key dapat ditampilkan kembali dari halaman Key token.", "Copy it into your app now. You can show it again later from the Token keys page.")}
          onClose={() => {
            keyOnScreen.current = false;
            setNewKey(null);
            buy.reset();
            navigate(portal("/token"));
          }}
        />
      )}
    </div>
  );
}

const moduleTranslations: Record<string, readonly [string, string]> = {
  "Buy Package": [
    "Beli paket",
    "Buy Package"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };

function localizedNameError(name: string, required: boolean) {
  const error = keyNameError(name, required);
  return error ? copy(error === "Enter a name." ? "Masukkan nama." : `Gunakan maksimal ${KEY_NAME_MAX} karakter.`, error) : null;
}
