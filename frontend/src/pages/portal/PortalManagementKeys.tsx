import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useId, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { AlertTriangle, Plus } from "lucide-react";
import {
  createManagementKey, deleteManagementKey, listManagementKeys, rotateManagementKey, type ManagementKeyView,
} from "../../lib/api";
import { Badge, Button, Field, Input, Modal, ModalFooter } from "../../components/ui";
import { useConfirm } from "../../components/ui/confirm-dialog";
import { useToast } from "../../components/Toast";
import { KEY_NAME_MAX, MANAGEMENT_KEY_MAX, MANAGEMENT_KEY_WARNING, keyLabel, keyNameError } from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import {
  CTA, Empty, IdField, LoadError, PageHeader, PanelCard, Spinner, TD, TEXT_LINK, TH, THEAD, formatDateTime, relTime,
} from "./components";
import { MANAGEMENT_KEYS_QK, RequireCreditKey, errorInfo } from "./tokenPackage";

const TITLE = "Management keys";

const SMALL_BUTTON = "min-h-9 px-3 text-[13px]";

export function PortalManagementKeysPage() {
  usePublicLanguage();
  return (
    <RequireCreditKey title={moduleCopy(TITLE)}>
      <ManagementKeys />
    </RequireCreditKey>
  );
}

function ManagementKeys() {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const keys = useQuery({ queryKey: MANAGEMENT_KEYS_QK, queryFn: listManagementKeys, retry: false });
  const [creating, setCreating] = useState(false);
  const [shown, setShown] = useState<{ title: string; value: string } | null>(null);

  // Plaintext answers stay out of the mutation cache.
  const rotate = useMutation({
    gcTime: 0,
    mutationFn: (id: string) => rotateManagementKey(id),
    onSuccess: (plain, id) => {
      qc.invalidateQueries({ queryKey: MANAGEMENT_KEYS_QK });
      const k = (keys.data ?? []).find((x) => x.id === id);
      setShown({ title: copy(`Key baru untuk ${k ? keyLabel(k) : "management key"}`, `New key for ${k ? keyLabel(k) : "management key"}`), value: plain });
      rotate.reset();
    },
    onError: (e) => toast.error(copy("Gagal mengganti key", "Couldn't rotate the key"), errorInfo(e).message),
  });
  const remove = useMutation({
    mutationFn: (id: string) => deleteManagementKey(id),
    onSuccess: () => {
      toast.success(copy("Management key dihapus", "Management key deleted"));
      qc.invalidateQueries({ queryKey: MANAGEMENT_KEYS_QK });
    },
    onError: (e) => toast.error(copy("Gagal menghapus key", "Couldn't delete the key"), errorInfo(e).message),
  });

  const onRotate = async (k: ManagementKeyView) => {
    const ok = await confirm({
      title: copy(`Ganti ${keyLabel(k)}?`, `Rotate ${keyLabel(k)}?`),
      description: copy("Kamu akan mendapatkan key baru yang hanya ditampilkan sekali. Key lama langsung berhenti berfungsi, sehingga request server gagal sampai kamu menyimpan key baru.", "You get a new key, shown once. The old key stops working at once, so your server's calls fail until you store the new one."),
      confirmLabel: copy("Ganti key", "Rotate key"),
      tone: "danger",
    });
    if (ok) rotate.mutate(k.id);
  };
  const onDelete = async (k: ManagementKeyView) => {
    const ok = await confirm({
      title: copy(`Hapus ${keyLabel(k)}?`, `Delete ${keyLabel(k)}?`),
      description: copy("Key langsung berhenti berfungsi. Key token yang dibeli melalui key ini tetap aktif dan dapat dilihat di halaman Key token.", "The key stops working at once. Token keys it bought keep working and stay on your Token keys page."),
      confirmLabel: copy("Hapus key", "Delete key"),
      tone: "danger",
    });
    if (ok) remove.mutate(k.id);
  };

  const list = keys.data ?? [];
  const full = list.length >= MANAGEMENT_KEY_MAX;
  const busy = rotate.isPending || remove.isPending;

  return (
    <div className="tk-page">
      <PageHeader
        title={moduleCopy(TITLE)}
        subtitle={
          <>
            {copy("Management key memungkinkan servermu membeli Paket Token dari saldo dan mengelola key token melalui API. Key ini tidak dapat memanggil model. Lihat", "A management key lets your own server buy Token Packages from your balance and manage your token keys through the API. It cannot call models. See the")}{" "}
            <Link to={portal("/docs")} className={TEXT_LINK}>{copy("Dokumentasi", "Docs")}</Link> {copy("untuk menggunakan API.", "for the API.")}</>
        }
        action={
          <Button className={CTA} onClick={() => setCreating(true)} disabled={full || keys.isLoading}>
            <Plus aria-hidden="true" />
            {copy("Buat key", "Create key")}</Button>
        }
      />

      <div role="note" className="flex items-start gap-3 bg-warn/10 px-4 py-4 lg:px-6">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
        <p className="text-[14px] leading-relaxed text-fg">{copy("Key ini menggunakan saldo dan membuat key. Simpan seperti password di server, bukan dalam konfigurasi agent, repositori, atau kode browser. Key hanya ditampilkan sekali; jika hilang atau bocor, ganti key.", MANAGEMENT_KEY_WARNING)}</p>
      </div>

      <PanelCard
        title={copy("Management key milikmu", "Your management keys")}
        count={keys.data ? list.length : undefined}
        subtitle={full ? copy(`Kamu sudah memiliki ${MANAGEMENT_KEY_MAX} key, jumlah maksimal. Hapus satu untuk membuat key baru.`, `You have ${MANAGEMENT_KEY_MAX} keys, the most allowed. Delete one to create another.`) : copy(`Maksimal ${MANAGEMENT_KEY_MAX} key; misalnya satu untuk setiap server.`, `Up to ${MANAGEMENT_KEY_MAX} keys, for example one per server.`)}
      >
        {keys.isLoading ? (
          <Spinner label={copy("Memuat key", "Loading keys")} />
        ) : keys.isError ? (
          <LoadError message={errorInfo(keys.error).message} />
        ) : list.length === 0 ? (
          <Empty
            title={copy("Belum ada management key", "No management keys")}
            hint={copy("Kamu hanya memerlukannya jika ingin membeli paket atau mengelola key token lewat kode sendiri. Pembelian melalui portal tidak memerlukan key ini.", "You only need one if your own code buys packages or manages token keys. Buying in the portal works without it.")}
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[680px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>{copy("Nama", "Name")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Terakhir digunakan", "Last used")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Dibuat", "Created")}</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                  <th scope="col" className={`${TH} text-right`}><span className="sr-only">{copy("Tindakan", "Actions")}</span></th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {list.map((k) => (
                  <tr key={k.id} className="transition-colors hover:bg-hover">
                    <td className={TD}>
                      <p className="max-w-56 truncate font-medium text-fg">{k.name.trim() || copy("Key tanpa nama", "Unnamed key")}</p>
                      <p className="font-mono text-[12px] text-fg-muted">{k.display}</p>
                    </td>
                    <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>
                      {k.last_used_at && new Date(k.last_used_at).getFullYear() > 2000 ? copy(`${relTime(k.last_used_at)} lalu`, `${relTime(k.last_used_at)} ago`) : copy("Belum pernah", "Never")}
                    </td>
                    <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(k.created_at)}</td>
                    <td className={TD}>
                      {k.admin_disabled || k.disabled ? (
                        <Badge tone="danger" title={copy("Admin menonaktifkan key ini. Hubungi admin untuk mengaktifkannya.", "An admin disabled this key. Ask the admin to enable it.")}>{copy("Dinonaktifkan admin", "Disabled by admin")}</Badge>
                      ) : (
                        <Badge tone="success">{copy("Aktif", "Active")}</Badge>
                      )}
                    </td>
                    <td className={TD}>
                      <div className="flex justify-end gap-2">
                        <Button variant="secondary" className={SMALL_BUTTON} onClick={() => onRotate(k)} disabled={busy} aria-label={copy(`Ganti ${keyLabel(k)}`, `Rotate ${keyLabel(k)}`)}>
                          {copy("Ganti", "Rotate")}</Button>
                        <Button variant="danger" className={SMALL_BUTTON} onClick={() => onDelete(k)} disabled={busy} aria-label={copy(`Hapus ${keyLabel(k)}`, `Delete ${keyLabel(k)}`)}>
                          {copy("Hapus", "Delete")}</Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </PanelCard>

      {creating && <CreateModal onClose={() => setCreating(false)} />}
      {shown && <OnceModal title={shown.title} value={shown.value} onClose={() => setShown(null)} />}
    </div>
  );
}

/** The plaintext of a management key, the only time it is shown. */
function OnceModal({ title, value, onClose }: { title: string; value: string; onClose: () => void }) {
  usePublicLanguage();
  return (
    <Modal open onClose={onClose} title={title} dismissible={false}>
      <OnceBody value={value} />
      <ModalFooter>
        <Button type="button" onClick={onClose} data-modal-autofocus>{copy("Sudah saya simpan", "I have stored it")}</Button>
      </ModalFooter>
    </Modal>
  );
}

function OnceBody({ value }: { value: string }) {
  usePublicLanguage();
  return (
    <div className="space-y-3 px-5 py-4">
      <IdField value={value} />
      <p className="text-[13px] leading-relaxed text-fg">
        {copy("Salin key ke penyimpanan rahasia server sekarang. Key hanya ditampilkan sekali dan tidak dapat dilihat lagi. Jika hilang, ganti key.", "Copy it into your server's secret store now. It is not shown again and cannot be revealed later. If you lose it, rotate it.")}</p>
    </div>
  );
}

/** Name, the warning, a required tick, then the key once. */
function CreateModal({ onClose }: { onClose: () => void }) {
  usePublicLanguage();
  const qc = useQueryClient();
  const ackId = useId();
  const [name, setName] = useState("");
  const [ack, setAck] = useState(false);
  const [touched, setTouched] = useState(false);
  const nameError = localizedNameError(name, true);
  const create = useMutation({
    gcTime: 0,
    mutationFn: () => createManagementKey(name.trim(), ack),
    onSuccess: () => qc.invalidateQueries({ queryKey: MANAGEMENT_KEYS_QK }),
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (nameError || !ack || create.isPending) return;
    create.mutate();
  };

  const closeShown = () => {
    create.reset();
    onClose();
  };

  if (create.data?.key) {
    return (
      <Modal open onClose={closeShown} title={copy("Management key milikmu", "Your management key")} dismissible={false}>
        <OnceBody value={create.data.key} />
        <ModalFooter>
          <Button type="button" onClick={closeShown} data-modal-autofocus>{copy("Sudah saya simpan", "I have stored it")}</Button>
        </ModalFooter>
      </Modal>
    );
  }

  return (
    <Modal open onClose={create.isPending ? () => {} : onClose} title={copy("Buat management key", "Create management key")}>
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field label={copy("Nama", "Name")} error={touched ? nameError : null} hint={copy("Misalnya nama server yang menggunakan key ini.", "Such as the server that will use it.")} required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={KEY_NAME_MAX} autoComplete="off" autoFocus />
          </Field>
          <div className="rounded-lg border border-warn/30 bg-warn/10 px-3 py-3 text-[13px] leading-relaxed text-fg">
            <p className="font-medium">{copy("Key ini sangat sensitif.", "This key is highly sensitive.")}</p>
            <ul className="mt-1.5 space-y-1">
              <li className="flex gap-2"><span aria-hidden="true" className="font-mono text-fg-muted">-</span><span>{copy("Key menggunakan saldomu untuk membeli Paket Token, serta membuat, mengganti, dan menghapus key token.", "It spends your balance on Token Packages and creates, rotates and deletes token keys.")}</span></li>
              <li className="flex gap-2"><span aria-hidden="true" className="font-mono text-fg-muted">-</span><span>{copy("Simpan seperti password di penyimpanan rahasia server. Jangan letakkan pada konfigurasi agent, repositori, atau kode browser.", "Store it like a password, in a server-side secret. Never put it in an agent config, a repo or browser code.")}</span></li>
              <li className="flex gap-2"><span aria-hidden="true" className="font-mono text-fg-muted">-</span><span>{copy("Key ditampilkan sekali dan tidak dapat ditampilkan kembali.", "It is shown once and cannot be revealed again.")}</span></li>
              <li className="flex gap-2"><span aria-hidden="true" className="font-mono text-fg-muted">-</span><span>{copy("Jika hilang atau bocor, ganti key. Key lama langsung berhenti berfungsi saat diganti.", "If it is lost or leaked, rotate it. Rotating stops the old key at once.")}</span></li>
            </ul>
          </div>
          <div>
            <label htmlFor={ackId} className="flex cursor-pointer items-start gap-2.5 text-[13px] text-fg">
              <input
                id={ackId}
                type="checkbox"
                className="mt-0.5 h-4 w-4 shrink-0 rounded border-input accent-accent-500"
                checked={ack}
                onChange={(e) => setAck(e.target.checked)}
                aria-invalid={touched && !ack}
              />
              <span>{copy("Saya memahami risikonya. Saya akan menyimpan key hanya di server dan menggantinya jika bocor.", "I understand. I will store this key on my server only and rotate it if it leaks.")}</span>
            </label>
            {touched && !ack && <p className="mt-1.5 pl-[26px] text-[12px] text-bad">{copy("Centang kotak untuk membuat key.", "Tick the box to create the key.")}</p>}
          </div>
          {create.isError && <p role="alert" className="text-[13px] text-bad">{errorInfo(create.error).message}</p>}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={create.isPending}>{copy("Batal", "Cancel")}</Button>
          <Button type="submit" disabled={create.isPending || !ack}>{create.isPending ? "Creating…" : copy("Buat key", "Create key")}</Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

const moduleTranslations: Record<string, readonly [string, string]> = {
  "Management keys": [
    "Management key",
    "Management keys"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };

function localizedNameError(name: string, required: boolean) {
  const error = keyNameError(name, required);
  return error ? copy(error === "Enter a name." ? "Masukkan nama." : `Gunakan maksimal ${KEY_NAME_MAX} karakter.`, error) : null;
}
