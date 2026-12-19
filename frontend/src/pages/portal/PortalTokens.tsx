import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { Fragment, useEffect, useId, useState, type FormEvent } from "react";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { CheckCircle2, ChevronDown, CreditCard, Eye, EyeOff, XCircle } from "lucide-react";
import {
  deletePortalTokenKey,
  listPortalTokenKeys,
  renamePortalTokenKey,
  revealPortalTokenKey,
  rotatePortalTokenKey,
  setPortalTokenKeyDisabled,
  PortalAPIError,
  type TokenKeyView,
} from "../../lib/api";
import { Badge, Button, Field, Input, Modal, ModalFooter } from "../../components/ui";
import { useConfirm } from "../../components/ui/confirm-dialog";
import { useToast } from "../../components/Toast";
import { formatTokens } from "../../lib/format";
import {
  KEY_NAME_MAX, KEY_STATUS_LABEL, KEY_STATUS_TONE, keyLabel, keyNameError, keyStatus, sortFamilies,
} from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import {
  CursorPagination, Empty, IdField, LoadError, Notice, PageHeader, PanelCard, PromptSearch, Spinner, TD, TH, THEAD, formatDateTime,
} from "./components";
import {
  KeyShownModal, LINK_BUTTON, RequireCreditKey, TOKEN_KEYS_QK, TOKEN_ORDERS_QK, TOKEN_STATUS_QK, errorInfo, formatDate,
  useCursorStack, useDebounced,
} from "./tokenPackage";

const CONFIRM_POLL_MS = 60_000;
const PAGE_SIZE = 20;
const TITLE = "Token keys";

const SMALL_BUTTON = "min-h-9 px-3 text-[13px]";
const SMALL_LINK =
  "inline-flex min-h-9 items-center justify-center gap-1.5 rounded-lg border border-line bg-surface px-3 text-[13px] font-medium text-fg transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 [&_svg]:size-3.5";

export function PortalTokensPage() {
  usePublicLanguage();
  return (
    <RequireCreditKey title={moduleCopy(TITLE)}>
      <TokenKeys />
    </RequireCreditKey>
  );
}

function TokenKeys() {
  usePublicLanguage();
  const qc = useQueryClient();
  const [params] = useSearchParams();
  const returnStatus = params.get("status");

  // The webhook can land a few seconds after the return, so poll briefly.
  const [pollExpired, setPollExpired] = useState(false);
  useEffect(() => {
    if (returnStatus !== "success") return;
    const t = setTimeout(() => setPollExpired(true), CONFIRM_POLL_MS);
    return () => clearTimeout(t);
  }, [returnStatus]);
  const polling = returnStatus === "success" && !pollExpired ? 4000 : false;
  useEffect(() => {
    if (returnStatus === "success" || returnStatus === "cancel") {
      qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
      qc.invalidateQueries({ queryKey: TOKEN_ORDERS_QK });
    }
  }, [returnStatus, qc]);

  const [search, setSearch] = useState("");
  const q = useDebounced(search.trim());
  const pager = useCursorStack(q);
  const keys = useQuery({
    queryKey: [...TOKEN_KEYS_QK, q, pager.cursor],
    queryFn: () => listPortalTokenKeys({ q, cursor: pager.cursor, limit: PAGE_SIZE }),
    retry: false,
    placeholderData: keepPreviousData,
    refetchInterval: polling,
  });

  const [open, setOpen] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<TokenKeyView | null>(null);
  const [shown, setShown] = useState<{ title: string; value: string } | null>(null);

  const items = keys.data?.items ?? [];
  const searching = q !== "";

  return (
    <div className="tk-page">
      <PageHeader
        title={moduleCopy(TITLE)}
        subtitle={copy("Setiap key memiliki saldo token per keluarga model, terpisah dari saldo AI PAYG. Gunakan key berbeda untuk setiap pelanggan atau aplikasi.", "Each key has its own token balance per model family, separate from your AI PAYG credit. Give each customer or app its own key.")}
        action={
          <Link to={portal("/token/buy")} className={LINK_BUTTON}>
            <CreditCard aria-hidden="true" />
            {copy("Beli paket", "Buy package")}</Link>
        }
      />

      {returnStatus === "success" && (
        <Notice tone="ok" icon={CheckCircle2}>{copy("Pembayaran diterima. Key akan diperbarui setelah pembayaran terkonfirmasi.", "Payment received. Your key updates here as soon as it is confirmed.")}</Notice>
      )}
      {returnStatus === "cancel" && (
        <Notice tone="neutral" icon={XCircle}>{copy("Pembayaran dibatalkan. Tidak ada biaya dipotong.", "Payment cancelled. No charge was made.")}</Notice>
      )}

      <PanelCard
        title={copy("Key milikmu", "Your keys")}
        subtitle={copy("Token tidak dapat dipindah antar keluarga atau key. Buka key untuk melihat detail, mengganti nama, merotasi, atau menghapusnya.", "Tokens never move between families or between keys. Open a key to see it, rename it, rotate it or delete it.")}
        footer={
          <CursorPagination
            page={pager.page}
            hasNext={!!keys.data?.next}
            onPrev={pager.prev}
            onNext={() => keys.data?.next && pager.next(keys.data.next)}
            label={copy("Halaman key token", "Token key pages")}
          />
        }
      >
        <div className="border-t border-line">
          <PromptSearch label={copy("cari", "search")} value={search} onChange={setSearch} placeholder={copy("Nama key", "Key name")} />
        </div>
        {keys.isLoading ? (
          <Spinner label={copy("Memuat key", "Loading keys")} />
        ) : keys.isError ? (
          <LoadError message={errorInfo(keys.error).message} />
        ) : items.length === 0 ? (
          searching ? (
            <Empty title={copy("Tidak ada key yang cocok", "No key matches")} hint={copy(`Tidak ada nama atau key tersamarkan yang memuat "${q}", dan tidak ada ID key tersebut. Hapus pencarian untuk melihat semua key.`, `No key name or masked key contains "${q}", and no key has that id. Clear the search to see every key.`)} />
          ) : (
            <Empty
              title={copy("Belum punya key token", "No token keys yet")}
              hint={copy("Beli paket untuk membuat key baru dengan saldo dan masa aktif keluarga model. Beli lagi untuk menambah token atau membuat key lain.", "Buy a package and a new key appears here with its family balance and expiry. Buy again to top up a key or to make another one.")}
              action={
                <Link to={portal("/token/buy")} className={LINK_BUTTON}>
                  <CreditCard aria-hidden="true" />
                  {copy("Beli paket", "Buy a package")}</Link>
              }
            />
          )
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[820px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>{copy("Nama", "Name")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Keluarga model", "Family")}</th>
                  <th scope="col" className={`${TH} text-right`}>{copy("Sisa token", "Tokens left")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Masa aktif hingga", "Expires")}</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                  <th scope="col" className={`${TH} text-right`}><span className="sr-only">{copy("Tindakan", "Actions")}</span></th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {items.map((k) => (
                  <KeyRow
                    key={k.id}
                    k={k}
                    open={open === k.id}
                    onToggle={() => setOpen(open === k.id ? null : k.id)}
                    onRename={() => setRenaming(k)}
                    onShow={(title, value) => setShown({ title, value })}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </PanelCard>

      {renaming && <RenameModal k={renaming} onClose={() => setRenaming(null)} />}
      {shown && (
        <KeyShownModal
          title={shown.title}
          value={shown.value}
          note={copy("Salin key baru ke aplikasimu. Key lama langsung berhenti berfungsi setelah dirotasi. Key baru bisa dilihat kembali dari daftar.", "Copy the new key into your app now. The old key stopped working the moment you rotated. You can show this key again from the list.")}
          onClose={() => setShown(null)}
        />
      )}
    </div>
  );
}

function KeyRow({ k, open, onToggle, onRename, onShow }: {
  k: TokenKeyView;
  open: boolean;
  onToggle: () => void;
  onRename: () => void;
  onShow: (title: string, value: string) => void;
}) {
  usePublicLanguage();
  const detailId = useId();
  const status = keyStatus(k);
  const families = sortFamilies(k.families);
  const label = keyLabel(k);
  return (
    <Fragment>
      <tr className="align-top transition-colors hover:bg-hover">
        <td className={TD}>
          <p className="max-w-56 truncate font-medium text-fg" title={label}>{k.name.trim() || copy("Key tanpa nama", "Unnamed key")}</p>
          <p className="font-mono text-[12px] text-fg-muted">{k.display}</p>
        </td>
        <td className={TD}>
          {families.length === 0 ? (
            <span className="text-fg-muted">-</span>
          ) : (
            <ul className="space-y-1">
              {families.map((f) => (
                <li key={f.id} className={f.active ? "text-fg" : "text-fg-muted"}>{f.name}</li>
              ))}
            </ul>
          )}
        </td>
        <td className={`${TD} text-right`}>
          <ul className="space-y-1 font-mono text-[12.5px] tabular-nums">
            {families.map((f) => (
              <li key={f.id} className={f.active ? "text-fg" : "text-fg-muted"}>
                <span className="font-semibold">{formatTokens(f.tokens_left)}</span>
                <span className="text-fg-muted"> {copy("dari ", "of ")}{formatTokens(f.tokens_total)}</span>
              </li>
            ))}
          </ul>
        </td>
        <td className={`${TD} whitespace-nowrap`}>
          <ul className="space-y-1 tabular-nums">
            {families.map((f) => (
              <li key={f.id} className={f.active ? "text-fg" : "text-fg-muted"}>
                {f.active ? formatDate(f.expires_at) : copy(`Kedaluwarsa ${formatDate(f.expires_at)}`, `Expired ${formatDate(f.expires_at)}`)}
              </li>
            ))}
          </ul>
        </td>
        <td className={TD}>
          <Badge tone={KEY_STATUS_TONE[status]}>{copy(({active: "Aktif", admin_disabled: "Dinonaktifkan admin", disabled: "Nonaktif", expired: "Kedaluwarsa", empty: "Belum ada saldo"})[status], KEY_STATUS_LABEL[status])}</Badge>
        </td>
        <td className={TD}>
          <div className="flex justify-end gap-2">
            {!k.disabled && (
              <Link to={portal(`/token/buy?key=${encodeURIComponent(k.id)}`)} className={SMALL_LINK} aria-label={copy(`Tambah token ${label}`, `Top up ${label}`)}>
                {copy("Tambah token", "Top up")}</Link>
            )}
            <Button
              variant="ghost"
              className={SMALL_BUTTON}
              onClick={onToggle}
              aria-expanded={open}
              aria-controls={detailId}
              aria-label={copy(`${open ? "Tutup" : "Kelola"} ${label}`, `${open ? "Close" : "Manage"} ${label}`)}
            >
              {copy("Kelola", "Manage")}<ChevronDown className={`transition-transform ${open ? "rotate-180" : ""}`} aria-hidden="true" />
            </Button>
          </div>
        </td>
      </tr>
      {open && (
        <tr id={detailId} className="bg-subtle/40">
          <td colSpan={6} className="p-0">
            <KeyDetail k={k} onRename={onRename} onShow={onShow} />
          </td>
        </tr>
      )}
    </Fragment>
  );
}

/** The key itself, its models and limits, and the actions that change it. */
function KeyDetail({ k, onRename, onShow }: {
  k: TokenKeyView;
  onRename: () => void;
  onShow: (title: string, value: string) => void;
}) {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const label = keyLabel(k);
  const families = sortFamilies(k.families);
  const refresh = () => {
    qc.invalidateQueries({ queryKey: TOKEN_KEYS_QK });
    qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
  };

  const [revealed, setRevealed] = useState<string | null>(null);
  // Plaintext answers stay out of the mutation cache.
  const reveal = useMutation({ gcTime: 0, mutationFn: () => revealPortalTokenKey(k.id), onSuccess: setRevealed });
  const toggleReveal = () => {
    if (revealed) {
      setRevealed(null);
      reveal.reset();
    } else {
      reveal.mutate();
    }
  };

  const toggle = useMutation({
    mutationFn: () => setPortalTokenKeyDisabled(k.id, !k.disabled),
    onSuccess: () => {
      toast.success(k.disabled ? copy("Key diaktifkan", "Key enabled") : copy("Key dinonaktifkan", "Key disabled"));
      refresh();
    },
    onError: (e) => {
      toast.error(copy("Gagal mengubah status key", "Couldn't change the key"), errorInfo(e).message);
      if (e instanceof PortalAPIError && e.code === "disabled_by_admin") refresh();
    },
  });
  const rotate = useMutation({
    gcTime: 0,
    mutationFn: () => rotatePortalTokenKey(k.id),
    onSuccess: (plain) => {
      setRevealed(null);
      refresh();
      onShow(copy(`Key baru untuk ${label}`, `New key for ${label}`), plain);
      rotate.reset();
    },
    onError: (e) => toast.error(copy("Gagal mengganti key", "Couldn't rotate the key"), errorInfo(e).message),
  });
  const remove = useMutation({
    mutationFn: () => deletePortalTokenKey(k.id),
    onSuccess: () => {
      toast.success(copy("Key dihapus", "Key deleted"));
      refresh();
    },
    onError: (e) => toast.error(copy("Gagal menghapus key", "Couldn't delete the key"), errorInfo(e).message),
  });

  const onToggle = async () => {
    if (!k.disabled) {
      const ok = await confirm({
        title: copy(`Nonaktifkan ${label}?`, `Disable ${label}?`),
        description: copy("Request dengan key ini ditolak hingga kamu mengaktifkannya kembali. Token dan masa aktif tetap.", "Requests with this key are refused until you enable it again. Its tokens and expiry stay as they are."),
        confirmLabel: copy("Nonaktifkan key", "Disable key"),
      });
      if (!ok) return;
    }
    toggle.mutate();
  };
  const onRotate = async () => {
    const ok = await confirm({
      title: copy(`Ganti ${label}?`, `Rotate ${label}?`),
      description: copy("Kamu akan mendapat key baru. Key lama langsung berhenti berfungsi sehingga semua aplikasi yang memakainya gagal sampai key baru dipasang. Token dan masa aktif tetap.", "You get a new key. The old key stops working at once, so every app that uses it fails until you paste the new one. Tokens and expiry stay on the key."),
      confirmLabel: copy("Ganti key", "Rotate key"),
      tone: "danger",
    });
    if (ok) rotate.mutate();
  };
  const onDelete = async () => {
    const ok = await confirm({
      title: copy(`Hapus ${label}?`, `Delete ${label}?`),
      description: copy("Key langsung berhenti berfungsi. Sisa token hangus dan tidak dikembalikan ke saldo. Tindakan ini tidak dapat dibatalkan.", "The key stops working at once. Its remaining tokens are forfeited and are not refunded to your balance. This cannot be undone."),
      confirmLabel: copy("Hapus key", "Delete key"),
      tone: "danger",
    });
    if (ok) remove.mutate();
  };

  const busy = toggle.isPending || rotate.isPending || remove.isPending;

  return (
    <div className="space-y-5 border-t border-line px-4 py-5 lg:px-6">
      <div className="grid gap-x-12 gap-y-4 xl:grid-cols-2">
        <div className="min-w-0 space-y-2">
          <p className="text-[12.5px] text-fg-muted">API key</p>
          {revealed ? (
            <IdField value={revealed}>
              <RevealToggle shown onClick={toggleReveal} busy={false} />
            </IdField>
          ) : (
            <div className="flex items-center gap-1 rounded-lg border border-line bg-surface py-1 pl-3 pr-1">
              <code className="min-w-0 flex-1 break-all py-1 font-mono text-[13px] text-fg">{k.display}</code>
              <RevealToggle shown={false} onClick={toggleReveal} busy={reveal.isPending} />
            </div>
          )}
          {reveal.isError && <p role="alert" className="text-[12.5px] text-bad">{errorInfo(reveal.error).message}</p>}
        </div>
        <div className="min-w-0 space-y-2">
          <p className="text-[12.5px] text-fg-muted">Base URL</p>
          <IdField value={`${window.location.origin}/v1`} />
        </div>
      </div>

      <dl className="grid gap-x-12 gap-y-4 text-[13px] sm:grid-cols-3">
        <div>
          <dt className="text-[12.5px] text-fg-muted">{copy("Dibuat", "Created")}</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{formatDateTime(k.created_at)}</dd>
        </div>
        <div>
          <dt className="text-[12.5px] text-fg-muted">{copy("Request per menit", "Requests per minute")}</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{k.rpm_limit == null ? copy("Tanpa batas", "No limit") : k.rpm_limit.toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt className="text-[12.5px] text-fg-muted">{copy("Request bersamaan", "Parallel requests")}</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{k.concurrency_limit == null ? copy("Tanpa batas", "No limit") : k.concurrency_limit.toLocaleString("en-US")}</dd>
        </div>
      </dl>

      {families.length > 0 && (
        <div>
          <p className="text-[12.5px] text-fg-muted">{copy("Model yang dapat digunakan key ini", "Models this key can call")}</p>
          <ul className="mt-1 space-y-1">
            {families.map((f) => (
              <li key={f.id} className="text-[13px]">
                <span className={f.active ? "font-medium text-fg" : "text-fg-muted"}>{f.name}</span>
                <span className="text-fg-muted">: </span>
                <span className={`font-mono text-[12.5px] [overflow-wrap:anywhere] ${f.active ? "text-fg" : "text-fg-muted"}`}>
                  {f.active ? (f.models.length > 0 ? f.models.join(", ") : copy("belum ada model", "no model right now")) : copy("kedaluwarsa, beli ulang paket keluarga ini untuk mengaksesnya", "expired, buy this family again to use it")}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {k.admin_disabled ? (
        <p className="text-[13px] text-fg">
          {copy("Admin menonaktifkan key ini. Request ditolak dan token tidak dapat ditambah. Hanya admin yang bisa mengaktifkan kembali.", "An admin disabled this key. Requests with it are refused and it cannot be topped up. Only the admin can enable it again.")}</p>
      ) : k.disabled ? (
        <p className="text-[13px] text-fg">{copy("Key ini nonaktif. Request ditolak dan token tidak dapat ditambah hingga key diaktifkan kembali.", "This key is disabled. Requests with it are refused and it cannot be topped up until you enable it.")}</p>
      ) : null}

      <div className="flex flex-wrap gap-2">
        <Button variant="secondary" className={SMALL_BUTTON} onClick={onRename} disabled={busy}>{copy("Ubah nama", "Rename")}</Button>
        {!k.admin_disabled && (
          <Button variant="secondary" className={SMALL_BUTTON} onClick={onToggle} disabled={busy}>
            {toggle.isPending ? "Saving…" : k.disabled ? copy("Aktifkan", "Enable") : copy("Nonaktifkan", "Disable")}
          </Button>
        )}
        <Button variant="secondary" className={SMALL_BUTTON} onClick={onRotate} disabled={busy}>
          {rotate.isPending ? "Rotating…" : copy("Ganti key", "Rotate")}
        </Button>
        <Button variant="danger" className={SMALL_BUTTON} onClick={onDelete} disabled={busy}>
          {remove.isPending ? "Deleting…" : copy("Hapus", "Delete")}
        </Button>
      </div>
    </div>
  );
}

function RevealToggle({ shown, onClick, busy }: { shown: boolean; onClick: () => void; busy: boolean }) {
  usePublicLanguage();
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy}
      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-fg-muted transition-colors hover:bg-hover hover:text-fg disabled:opacity-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
      title={shown ? copy("Sembunyikan", "Hide") : copy("Tampilkan", "Reveal")}
      aria-label={shown ? copy("Sembunyikan key token", "Hide token key") : copy("Tampilkan key token", "Reveal token key")}
    >
      {shown ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
    </button>
  );
}

function RenameModal({ k, onClose }: { k: TokenKeyView; onClose: () => void }) {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(k.name);
  const [touched, setTouched] = useState(false);
  const error = localizedNameError(name, true);
  const save = useMutation({
    mutationFn: () => renamePortalTokenKey(k.id, name.trim()),
    onSuccess: () => {
      toast.success(copy("Nama key diperbarui", "Key renamed"));
      qc.invalidateQueries({ queryKey: TOKEN_KEYS_QK });
      onClose();
    },
  });
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (error || save.isPending) return;
    save.mutate();
  };
  return (
    <Modal open onClose={save.isPending ? () => {} : onClose} title={copy("Ubah nama key", "Rename key")} subtitle={copy(`Hanya kamu yang bisa melihat nama ini. Key ${k.display} tetap sama.`, `Only you see the name. The key ${k.display} stays the same.`)}>
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field label={copy("Nama", "Name")} error={touched ? error : null} hint={copy(`Maksimal ${KEY_NAME_MAX} karakter, misalnya nama pelanggan atau aplikasi pengguna key.`, `Up to ${KEY_NAME_MAX} characters, such as the customer or app it is for.`)} required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={KEY_NAME_MAX} autoComplete="off" autoFocus />
          </Field>
          {save.isError && <p role="alert" className="text-[13px] text-bad">{errorInfo(save.error).message}</p>}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>{copy("Batal", "Cancel")}</Button>
          <Button type="submit" disabled={save.isPending}>{save.isPending ? "Saving…" : copy("Simpan nama", "Save name")}</Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

const moduleTranslations: Record<string, readonly [string, string]> = {
  "Token keys": [
    "Key token",
    "Token keys"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };

function localizedNameError(name: string, required: boolean) {
  const error = keyNameError(name, required);
  return error ? copy(error === "Enter a name." ? "Masukkan nama." : `Gunakan maksimal ${KEY_NAME_MAX} karakter.`, error) : null;
}
