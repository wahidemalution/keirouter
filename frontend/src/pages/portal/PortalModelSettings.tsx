import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useId, useMemo, useState, useSyncExternalStore } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  fetchPortalModelSettings, fetchPortalStatus, resetPortalModelDiscount, setPortalDiscountFloor,
  setPortalFinalFallback, setPortalModelDiscount, setPortalModelProvider,
  type PortalModelSettings, type PortalModelSettingsRow,
} from "../../lib/api";
import { Badge, Button, Input } from "../../components/ui";
import {
  FallbackControl, ProvidersButton, ProvidersPanel, TOUCH, errorText, useRowSettings,
  type RowSettingsSource,
  MODEL_SETTINGS_POLL_MS,
} from "../../components/modelSettings/ProviderControls";
import { minDiscountBaseline, minDiscountDirty, minDiscountExempt } from "../../lib/modelDiscount";
import { modelGroup } from "../../lib/modelGroup";
import { portal } from "../../lib/portalRoutes";
import {
  BODY, Empty, LoadError, ModelTabs, PageHeader, PanelCard, PromptSearch, PromptSelect, TD, TH, THEAD, Spinner,
} from "./components";
import { LINK_BUTTON } from "./tokenPackage";

const EXAMPLE_LIST_PRICE = 10;
const QUERY_KEY = ["portal-model-settings"];
const ROW_SOURCE: RowSettingsSource = {
  queryKey: QUERY_KEY,
  setProvider: setPortalModelProvider,
  setFallback: setPortalFinalFallback,
};
const WIDE_QUERY = "(min-width: 40rem)"; // Tailwind's sm breakpoint

function parsePct(value: string, max: number): number | null {
  const n = Number(value);
  return value.trim() !== "" && Number.isInteger(n) && n >= 0 && n <= max ? n : null;
}

// The table needs room for four columns; below sm each model is a card.
function subscribeWide(onChange: () => void) {
  const mq = window.matchMedia(WIDE_QUERY);
  mq.addEventListener("change", onChange);
  return () => mq.removeEventListener("change", onChange);
}
function useWideLayout(): boolean {
  return useSyncExternalStore(subscribeWide, () => window.matchMedia(WIDE_QUERY).matches);
}

// DefaultDiscountCard sets the minimum discount for every model without its
// own setting. The worked example turns the percentage into money.
function DefaultDiscountCard({ current, max }: { current: number; max: number }) {
  usePublicLanguage();
  const queryClient = useQueryClient();
  const [value, setValue] = useState(String(current));
  const save = useMutation({
    mutationFn: setPortalDiscountFloor,
    onSuccess: (res) => {
      setValue(String(res.min_discount_pct));
      queryClient.invalidateQueries({ queryKey: QUERY_KEY });
      queryClient.invalidateQueries({ queryKey: ["portal-key"] });
    },
  });

  const parsed = parsePct(value, max);
  const dirty = parsed !== null && parsed !== current;
  const examplePct = parsed !== null && parsed > 0 ? parsed : 30;
  const examplePays = (EXAMPLE_LIST_PRICE * (100 - examplePct)) / 100;

  return (
    <PanelCard
      title={copy("Diskon minimum default", "Default minimum discount")}
      subtitle={copy("Berlaku untuk semua model tanpa pengaturan diskon khusus. Model tanpa perkiraan diskon dilewati.", "Used for every model below that doesn't have its own number. Models marked No discount estimate are skipped.")}
      action={current > 0 ? <Badge tone="success">{copy("Minimal ", "At least ")}{current}{copy("% diskon", "% off")}</Badge> : <Badge>{copy("Nonaktif", "Off")}</Badge>}
    >
      <form
        className={`grid gap-x-12 gap-y-5 xl:grid-cols-2 ${BODY}`}
        onSubmit={(e) => {
          e.preventDefault();
          if (dirty && parsed !== null) save.mutate(parsed);
        }}
      >
        <div className="space-y-2">
          <label htmlFor="discount-default" className="block text-[12.5px] font-medium text-fg">
            {copy("Diskon minimum (%)", "Minimum discount (%)")}</label>
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
            <Input
              id="discount-default"
              type="number"
              inputMode="numeric"
              min={0}
              max={max}
              step={1}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              aria-invalid={parsed === null}
              aria-describedby="discount-default-help"
              className={`tabular-nums sm:w-32 ${TOUCH}`}
            />
            <Button type="submit" disabled={!dirty || save.isPending} className={TOUCH}>
              {save.isPending ? "Saving…" : copy("Simpan", "Save")}
            </Button>
          </div>
          <p id="discount-default-help" className="text-[12px] text-fg-muted">
            {parsed !== null ? copy(`0 untuk menonaktifkan. Bilangan bulat 0 hingga ${max}.`, `0 turns it off. Whole numbers from 0 to ${max}.`) : copy(`Masukkan bilangan bulat 0 hingga ${max}.`, `Enter a whole number from 0 to ${max}.`)}
          </p>
          {save.isError && <p role="alert" className="text-[12.5px] text-bad">{(save.error as Error).message}</p>}
          {save.isSuccess && !dirty && <p role="status" className="text-[12.5px] text-fg-muted">{copy("Tersimpan.", "Saved.")}</p>}
        </div>
        <div className="max-w-2xl space-y-2 text-[13px] leading-relaxed text-fg-muted">
          <p className="font-medium text-fg">{copy("Cara kerja", "How it works")}</p>
          <p>
            {copy("Tentukan berapa persen lebih hemat dari harga resmi yang harus dipenuhi setiap request. Contoh: harga resmi", "Pick how much cheaper than the official price a request must be. Example: the official price is")}{" "}
            ${EXAMPLE_LIST_PRICE.toFixed(2)} {copy("per 1 juta token. Dengan diskon ", "per 1M tokens. At ")}{examplePct}{copy("%, maksimal biaya", "%, you pay at most")}{" "}
            <span className="font-medium tabular-nums text-fg">${examplePays.toFixed(2)}</span> {copy("per 1 juta token.", "per 1M tokens.")}</p>
          <p>
            {copy("Jika tidak ada penyedia yang memenuhi diskon saat itu, request ditolak (error 422) tanpa biaya. Coba lagi dalam 15 detik atau kurangi diskon minimum.", "If no one sells the model that cheaply right now, we stop the request (error 422) and you pay nothing. Try again in 15 seconds, or lower the number.")}</p>
          <p>
            {copy("Model dengan final fallback aktif melewati batas ini: jika semua penyedia gagal, fallback digunakan dan biaya mengikuti harga normal.", "A model with its final fallback turned on skips this limit: when every provider fails, the fallback runs and bills the normal price.")}</p>
          <p>{copy("Semakin tinggi diskon minimum, semakin hemat biaya, tetapi lebih banyak request yang bisa ditolak. Atur 0 untuk menonaktifkan.", "A higher number means you pay less, but more requests get stopped. Set 0 to turn it off.")}</p>
        </div>
      </form>
    </PanelCard>
  );
}

// DiscountEditor edits one model's own minimum, or returns it to the default.
// The parent keys it on the saved values so the input resets after a save.
function DiscountEditor({
  row, defaultPct, max, label,
}: {
  row: PortalModelSettingsRow;
  defaultPct: number;
  max: number;
  /** Visible label; the table passes none and relies on the column header. */
  label?: string;
}) {
  usePublicLanguage();
  const queryClient = useQueryClient();
  const inputId = useId();
  const helpId = `${inputId}-help`;
  const [value, setValue] = useState(String(minDiscountBaseline(row)));
  const done = () => queryClient.invalidateQueries({ queryKey: QUERY_KEY });
  const save = useMutation({ mutationFn: (pct: number) => setPortalModelDiscount(row.model, pct), onSuccess: done });
  const reset = useMutation({
    mutationFn: () => resetPortalModelDiscount(row.model),
    onSuccess: () => {
      setValue(String(defaultPct));
      done();
    },
  });

  if (!row.supported) {
    return (
      <div className="space-y-1">
        {label && <p className="text-[12px] font-medium text-fg-muted">{label}</p>}
        <Badge tone="warning">{copy("Tidak ada perkiraan diskon", "No discount estimate")}</Badge>
        <p className="text-[12px] text-fg-muted">{copy("Mengikuti harga yang ditetapkan.", "Runs at its set price.")}</p>
      </div>
    );
  }

  const parsed = parsePct(value, max);
  const own = row.override_pct !== null;
  const dirty = minDiscountDirty(row, parsed);
  const error = save.error ?? reset.error;

  return (
    <div className="space-y-1.5">
      {label ? (
        <label htmlFor={inputId} className="block text-[12px] font-medium text-fg-muted">{label}</label>
      ) : (
        <label htmlFor={inputId} className="sr-only">{copy("Diskon minimum untuk ", "Minimum discount for ")}{row.model} (%)</label>
      )}
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (dirty && parsed !== null) save.mutate(parsed);
        }}
      >
        {/* Input is w-full; the wrapper sets its width so % and Save stay beside it. */}
        <div className="w-20 shrink-0">
          <Input
            id={inputId}
            type="number"
            inputMode="numeric"
            min={0}
            max={max}
            step={1}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            aria-invalid={parsed === null}
            aria-describedby={helpId}
            className={`tabular-nums ${TOUCH}`}
          />
        </div>
        <span className="text-[12.5px] text-fg-muted" aria-hidden="true">%</span>
        <Button type="submit" variant="secondary" disabled={!dirty || save.isPending} className={TOUCH}>
          {save.isPending ? "Saving…" : copy("Simpan", "Save")}
        </Button>
      </form>
      <div id={helpId} className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-fg-muted">
        {parsed === null ? (
          <span>{copy("Bilangan bulat dari 0 hingga ", "Whole number from 0 to ")}{max}.</span>
        ) : own ? (
          <>
            <span>{copy("Pengaturan khusus.", "Own setting.")}</span>
            <button
              type="button"
              disabled={reset.isPending}
              onClick={() => reset.mutate()}
              className={`rounded font-medium text-link hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:opacity-50 ${TOUCH} [@media(pointer:coarse)]:px-1`}
            >
              {reset.isPending ? "Resetting…" : copy(`Gunakan default (${defaultPct}%)`, `Use default (${defaultPct}%)`)}
            </button>
          </>
        ) : minDiscountExempt(row, defaultPct) ? (
          <span>{copy("(dikecualikan: perkiraan diskon di bawah default ", "(exempt: estimate below your default of ")}{defaultPct}%)</span>
        ) : (
          <span>{copy("(default)", "(default)")}</span>
        )}
      </div>
      {error && <p role="alert" className="text-[12.5px] text-bad">{errorText(error)}</p>}
    </div>
  );
}

interface RowProps {
  row: PortalModelSettingsRow;
  defaultPct: number;
  max: number;
  open: boolean;
  onToggle: () => void;
}

function discountKey(row: PortalModelSettingsRow, defaultPct: number) {
  return `${row.model}-${row.override_pct ?? "d"}-${row.effective_pct}-${defaultPct}`;
}

function ModelTableRow({ row, defaultPct, max, open, onToggle }: RowProps) {
  usePublicLanguage();
  const settings = useRowSettings(row, ROW_SOURCE);
  const panelId = useId();
  return (
    <>
      <tr className="align-top">
        <td className={TD}>
          <span className="break-all font-mono text-[13px] font-medium text-fg">{row.model}</span>
        </td>
        <td className={TD}>
          <DiscountEditor key={discountKey(row, defaultPct)} row={row} defaultPct={defaultPct} max={max} />
        </td>
        <td className={TD}>
          <ProvidersButton row={row} settings={settings} open={open} panelId={panelId} onToggle={onToggle} />
        </td>
        <td className={TD}>
          <FallbackControl row={row} settings={settings} />
        </td>
      </tr>
      {open && (
        <tr>
          <td colSpan={4} className="px-4 pb-4 pt-0 lg:px-6">
            <ProvidersPanel row={row} settings={settings} id={panelId} />
          </td>
        </tr>
      )}
    </>
  );
}

function ModelCard({ row, defaultPct, max, open, onToggle }: RowProps) {
  usePublicLanguage();
  const settings = useRowSettings(row, ROW_SOURCE);
  const panelId = useId();
  return (
    <li className="space-y-3 px-4 py-4">
      <h3 className="break-all font-mono text-[13px] font-medium text-fg">{row.model}</h3>
      <DiscountEditor key={discountKey(row, defaultPct)} row={row} defaultPct={defaultPct} max={max} label={copy("Diskon min.", "Min. discount")} />
      <div className="flex items-center justify-between gap-3">
        <span className="text-[12px] font-medium text-fg-muted">{copy("Penyedia aktif", "Providers on")}</span>
        <ProvidersButton row={row} settings={settings} open={open} panelId={panelId} onToggle={onToggle} />
      </div>
      <div className="flex items-center justify-between gap-3">
        <span className="shrink-0 text-[12px] font-medium text-fg-muted">Final fallback</span>
        <FallbackControl row={row} settings={settings} />
      </div>
      {open && <ProvidersPanel row={row} settings={settings} id={panelId} />}
    </li>
  );
}

function ModelsPanel({ data }: { data: PortalModelSettings }) {
  usePublicLanguage();
  const { default_pct: defaultPct, max_pct: max, models } = data;
  const wide = useWideLayout();
  const [query, setQuery] = useState("");
  const [group, setGroup] = useState<string | null>(null);
  const [openModels, setOpenModels] = useState<Set<string>>(() => new Set());

  const groups = useMemo(() => {
    const byId = new Map<string, { id: string; label: string; count: number }>();
    for (const m of models) {
      const g = modelGroup(m.model);
      const entry = byId.get(g.id) ?? { ...g, count: 0 };
      entry.count++;
      byId.set(g.id, entry);
    }
    return [...byId.values()].sort((a, b) =>
      a.id === "other" ? 1 : b.id === "other" ? -1 : a.label.localeCompare(b.label),
    );
  }, [models]);

  // A group that left the list (after a refetch) stops filtering.
  const activeGroup = group && groups.some((g) => g.id === group) ? group : null;
  const q = query.trim().toLowerCase();
  const visible = models.filter(
    (m) => (!activeGroup || modelGroup(m.model).id === activeGroup) && (!q || m.model.toLowerCase().includes(q)),
  );

  const toggleOpen = (model: string) =>
    setOpenModels((prev) => {
      const next = new Set(prev);
      if (next.has(model)) next.delete(model);
      else next.add(model);
      return next;
    });

  const rowProps = (m: PortalModelSettingsRow): RowProps => ({
    row: m,
    defaultPct,
    max,
    open: openModels.has(m.model),
    onToggle: () => toggleOpen(m.model),
  });

  return (
    <PanelCard
      title={copy("Model", "Models")}
      subtitle={copy("Atur diskon minimum setiap model, pilihan penyedia, dan final fallback jika seluruh penyedia gagal.", "Set each model's minimum discount, which providers may serve it, and whether the final fallback runs when they all fail.")}
      count={models.length}
    >
      {models.length === 0 ? (
        <Empty
          title={copy("Belum ada model untuk key ini", "No models for this key yet")}
          hint={copy("Pengaturan model akan muncul saat key dapat mengakses model.", "When your key can call a model, its settings show up here.")}
        />
      ) : (
        <>
          <div className={`grid divide-y divide-line border-y border-line sm:divide-x sm:divide-y-0 ${groups.length > 1 ? "sm:grid-cols-2" : ""}`}>
            <PromptSearch label={copy("cari", "search")} value={query} onChange={setQuery} placeholder={copy("Nama model", "Model name")} />
            {groups.length > 1 && (
              <PromptSelect label={copy("keluarga", "family")} value={activeGroup ?? ""} onChange={(v) => setGroup(v || null)}>
                <option value="">{copy("Semua (", "All (")}{models.length})</option>
                {groups.map((g) => (
                  <option key={g.id} value={g.id}>{g.label} ({g.count})</option>
                ))}
              </PromptSelect>
            )}
          </div>
          {visible.length === 0 ? (
            <Empty
              title={copy("Tidak ada model yang cocok", "No models match")}
              hint={copy("Coba nama lain atau tampilkan semua model.", "Try another name, or show every model.")}
              action={
                <Button
                  variant="secondary"
                  className={TOUCH}
                  onClick={() => {
                    setQuery("");
                    setGroup(null);
                  }}
                >
                  {copy("Tampilkan semua model", "Show all models")}</Button>
              }
            />
          ) : wide ? (
            <div className="overflow-x-auto">
              <table className="w-full text-[13px]">
                <thead className={`${THEAD} border-t-0 text-left`}>
                  <tr>
                    <th scope="col" className={TH}>Model</th>
                    <th scope="col" className={TH}>{copy("Diskon min.", "Min. discount")}</th>
                    <th scope="col" className={TH}>{copy("Penyedia aktif", "Providers on")}</th>
                    <th scope="col" className={TH}>Final fallback</th>
                  </tr>
                </thead>
                {visible.map((m) => (
                  <tbody key={m.model} className="border-b border-line last:border-b-0">
                    <ModelTableRow {...rowProps(m)} />
                  </tbody>
                ))}
              </table>
            </div>
          ) : (
            <ul className="divide-y divide-line">
              {visible.map((m) => (
                <ModelCard key={m.model} {...rowProps(m)} />
              ))}
            </ul>
          )}
        </>
      )}
    </PanelCard>
  );
}

export function PortalModelSettingsPage() {
  usePublicLanguage();
  const status = useQuery({ queryKey: ["portal-status"], queryFn: fetchPortalStatus, retry: false });
  // Prices and offers move with the market (the server refreshes them every
  // few seconds), so the page polls while it is visible.
  const settings = useQuery({
    queryKey: QUERY_KEY,
    queryFn: fetchPortalModelSettings,
    enabled: !!status.data?.has_key,
    refetchInterval: MODEL_SETTINGS_POLL_MS,
  });

  if (status.isLoading) return <Spinner />;
  if (!status.data) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;

  if (status.data.has_key === false) {
    return (
      <div className="tk-page">
        <PageHeader title={copy("Model", "Models")} />
        <Empty
          title={copy("Belum punya API key", "No API key yet")}
          hint={copy("Buat API key untuk mengatur diskon, penyedia, dan final fallback setiap model.", "Create an API key to choose discounts, providers and the final fallback for its models.")}
          action={<Link to={portal("/key")} className={LINK_BUTTON}>{copy("Buat API key", "Create an API key")}</Link>}
        />
      </div>
    );
  }

  if (settings.isLoading) return <Spinner label={copy("Memuat pengaturan model", "Loading model settings")} />;
  if (!settings.data) {
    return (
      <div className="tk-page">
        <PageHeader title={copy("Model", "Models")} />
        <ModelTabs />
        <LoadError
          message={settings.error instanceof Error ? settings.error.message : copy("Gagal memuat pengaturan model", "Failed to load model settings")}
          action={
            <Button variant="secondary" className={TOUCH} disabled={settings.isFetching} onClick={() => settings.refetch()}>
              {settings.isFetching ? copy("Mencoba lagi…", "Trying again…") : copy("Coba lagi", "Try again")}
            </Button>
          }
        />
      </div>
    );
  }

  return (
    <div className="tk-page">
      <PageHeader
        title={copy("Model", "Models")}
        subtitle={copy("Tentukan diskon minimum untuk request dan pilih penyedia setiap model.", "Choose the smallest discount your requests must get and which providers serve each model.")}
      />
      <ModelTabs />
      <DefaultDiscountCard key={`default-${settings.data.default_pct}`} current={settings.data.default_pct} max={settings.data.max_pct} />
      <ModelsPanel data={settings.data} />
    </div>
  );
}
