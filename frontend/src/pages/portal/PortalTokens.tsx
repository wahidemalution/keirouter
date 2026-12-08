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
  return (
    <RequireCreditKey title={TITLE}>
      <TokenKeys />
    </RequireCreditKey>
  );
}

function TokenKeys() {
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
        title={TITLE}
        subtitle="Each key has its own token balance per model family, separate from your AI PAYG credit. Give each customer or app its own key."
        action={
          <Link to={portal("/token/buy")} className={LINK_BUTTON}>
            <CreditCard aria-hidden="true" />
            Buy package
          </Link>
        }
      />

      {returnStatus === "success" && (
        <Notice tone="ok" icon={CheckCircle2}>Payment received. Your key updates here as soon as it is confirmed.</Notice>
      )}
      {returnStatus === "cancel" && (
        <Notice tone="neutral" icon={XCircle}>Payment cancelled. No charge was made.</Notice>
      )}

      <PanelCard
        title="Your keys"
        subtitle="Tokens never move between families or between keys. Open a key to see it, rename it, rotate it or delete it."
        footer={
          <CursorPagination
            page={pager.page}
            hasNext={!!keys.data?.next}
            onPrev={pager.prev}
            onNext={() => keys.data?.next && pager.next(keys.data.next)}
            label="Token key pages"
          />
        }
      >
        <div className="border-t border-line">
          <PromptSearch label="search" value={search} onChange={setSearch} placeholder="Key name" />
        </div>
        {keys.isLoading ? (
          <Spinner label="Loading keys" />
        ) : keys.isError ? (
          <LoadError message={errorInfo(keys.error).message} />
        ) : items.length === 0 ? (
          searching ? (
            <Empty title="No key matches" hint={`No key name or masked key contains "${q}", and no key has that id. Clear the search to see every key.`} />
          ) : (
            <Empty
              title="No token keys yet"
              hint="Buy a package and a new key appears here with its family balance and expiry. Buy again to top up a key or to make another one."
              action={
                <Link to={portal("/token/buy")} className={LINK_BUTTON}>
                  <CreditCard aria-hidden="true" />
                  Buy a package
                </Link>
              }
            />
          )
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[820px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>Name</th>
                  <th scope="col" className={`${TH} text-left`}>Family</th>
                  <th scope="col" className={`${TH} text-right`}>Tokens left</th>
                  <th scope="col" className={`${TH} text-left`}>Expires</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                  <th scope="col" className={`${TH} text-right`}><span className="sr-only">Actions</span></th>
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
          note="Copy the new key into your app now. The old key stopped working the moment you rotated. You can show this key again from the list."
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
  const detailId = useId();
  const status = keyStatus(k);
  const families = sortFamilies(k.families);
  const label = keyLabel(k);
  return (
    <Fragment>
      <tr className="align-top transition-colors hover:bg-hover">
        <td className={TD}>
          <p className="max-w-56 truncate font-medium text-fg" title={label}>{k.name.trim() || "Unnamed key"}</p>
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
                <span className="text-fg-muted"> of {formatTokens(f.tokens_total)}</span>
              </li>
            ))}
          </ul>
        </td>
        <td className={`${TD} whitespace-nowrap`}>
          <ul className="space-y-1 tabular-nums">
            {families.map((f) => (
              <li key={f.id} className={f.active ? "text-fg" : "text-fg-muted"}>
                {f.active ? formatDate(f.expires_at) : `Expired ${formatDate(f.expires_at)}`}
              </li>
            ))}
          </ul>
        </td>
        <td className={TD}>
          <Badge tone={KEY_STATUS_TONE[status]}>{KEY_STATUS_LABEL[status]}</Badge>
        </td>
        <td className={TD}>
          <div className="flex justify-end gap-2">
            {!k.disabled && (
              <Link to={portal(`/token/buy?key=${encodeURIComponent(k.id)}`)} className={SMALL_LINK} aria-label={`Top up ${label}`}>
                Top up
              </Link>
            )}
            <Button
              variant="ghost"
              className={SMALL_BUTTON}
              onClick={onToggle}
              aria-expanded={open}
              aria-controls={detailId}
              aria-label={`${open ? "Close" : "Manage"} ${label}`}
            >
              Manage
              <ChevronDown className={`transition-transform ${open ? "rotate-180" : ""}`} aria-hidden="true" />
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
      toast.success(k.disabled ? "Key enabled" : "Key disabled");
      refresh();
    },
    onError: (e) => {
      toast.error("Couldn't change the key", errorInfo(e).message);
      if (e instanceof PortalAPIError && e.code === "disabled_by_admin") refresh();
    },
  });
  const rotate = useMutation({
    gcTime: 0,
    mutationFn: () => rotatePortalTokenKey(k.id),
    onSuccess: (plain) => {
      setRevealed(null);
      refresh();
      onShow(`New key for ${label}`, plain);
      rotate.reset();
    },
    onError: (e) => toast.error("Couldn't rotate the key", errorInfo(e).message),
  });
  const remove = useMutation({
    mutationFn: () => deletePortalTokenKey(k.id),
    onSuccess: () => {
      toast.success("Key deleted");
      refresh();
    },
    onError: (e) => toast.error("Couldn't delete the key", errorInfo(e).message),
  });

  const onToggle = async () => {
    if (!k.disabled) {
      const ok = await confirm({
        title: `Disable ${label}?`,
        description: "Requests with this key are refused until you enable it again. Its tokens and expiry stay as they are.",
        confirmLabel: "Disable key",
      });
      if (!ok) return;
    }
    toggle.mutate();
  };
  const onRotate = async () => {
    const ok = await confirm({
      title: `Rotate ${label}?`,
      description: "You get a new key. The old key stops working at once, so every app that uses it fails until you paste the new one. Tokens and expiry stay on the key.",
      confirmLabel: "Rotate key",
      tone: "danger",
    });
    if (ok) rotate.mutate();
  };
  const onDelete = async () => {
    const ok = await confirm({
      title: `Delete ${label}?`,
      description: "The key stops working at once. Its remaining tokens are forfeited and are not refunded to your balance. This cannot be undone.",
      confirmLabel: "Delete key",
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
          <dt className="text-[12.5px] text-fg-muted">Created</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{formatDateTime(k.created_at)}</dd>
        </div>
        <div>
          <dt className="text-[12.5px] text-fg-muted">Requests per minute</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{k.rpm_limit == null ? "No limit" : k.rpm_limit.toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt className="text-[12.5px] text-fg-muted">Parallel requests</dt>
          <dd className="mt-0.5 tabular-nums text-fg">{k.concurrency_limit == null ? "No limit" : k.concurrency_limit.toLocaleString("en-US")}</dd>
        </div>
      </dl>

      {families.length > 0 && (
        <div>
          <p className="text-[12.5px] text-fg-muted">Models this key can call</p>
          <ul className="mt-1 space-y-1">
            {families.map((f) => (
              <li key={f.id} className="text-[13px]">
                <span className={f.active ? "font-medium text-fg" : "text-fg-muted"}>{f.name}</span>
                <span className="text-fg-muted">: </span>
                <span className={`font-mono text-[12.5px] [overflow-wrap:anywhere] ${f.active ? "text-fg" : "text-fg-muted"}`}>
                  {f.active ? (f.models.length > 0 ? f.models.join(", ") : "no model right now") : "expired, buy this family again to use it"}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {k.admin_disabled ? (
        <p className="text-[13px] text-fg">
          An admin disabled this key. Requests with it are refused and it cannot be topped up. Only the admin can enable it again.
        </p>
      ) : k.disabled ? (
        <p className="text-[13px] text-fg">This key is disabled. Requests with it are refused and it cannot be topped up until you enable it.</p>
      ) : null}

      <div className="flex flex-wrap gap-2">
        <Button variant="secondary" className={SMALL_BUTTON} onClick={onRename} disabled={busy}>Rename</Button>
        {!k.admin_disabled && (
          <Button variant="secondary" className={SMALL_BUTTON} onClick={onToggle} disabled={busy}>
            {toggle.isPending ? "Saving…" : k.disabled ? "Enable" : "Disable"}
          </Button>
        )}
        <Button variant="secondary" className={SMALL_BUTTON} onClick={onRotate} disabled={busy}>
          {rotate.isPending ? "Rotating…" : "Rotate"}
        </Button>
        <Button variant="danger" className={SMALL_BUTTON} onClick={onDelete} disabled={busy}>
          {remove.isPending ? "Deleting…" : "Delete"}
        </Button>
      </div>
    </div>
  );
}

function RevealToggle({ shown, onClick, busy }: { shown: boolean; onClick: () => void; busy: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy}
      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-fg-muted transition-colors hover:bg-hover hover:text-fg disabled:opacity-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
      title={shown ? "Hide" : "Reveal"}
      aria-label={shown ? "Hide token key" : "Reveal token key"}
    >
      {shown ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
    </button>
  );
}

function RenameModal({ k, onClose }: { k: TokenKeyView; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(k.name);
  const [touched, setTouched] = useState(false);
  const error = keyNameError(name, true);
  const save = useMutation({
    mutationFn: () => renamePortalTokenKey(k.id, name.trim()),
    onSuccess: () => {
      toast.success("Key renamed");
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
    <Modal open onClose={save.isPending ? () => {} : onClose} title="Rename key" subtitle={`Only you see the name. The key ${k.display} stays the same.`}>
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field label="Name" error={touched ? error : null} hint={`Up to ${KEY_NAME_MAX} characters, such as the customer or app it is for.`} required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={KEY_NAME_MAX} autoComplete="off" autoFocus />
          </Field>
          {save.isError && <p role="alert" className="text-[13px] text-bad">{errorInfo(save.error).message}</p>}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>Cancel</Button>
          <Button type="submit" disabled={save.isPending}>{save.isPending ? "Saving…" : "Save name"}</Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}
