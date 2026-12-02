import { useEffect, useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Loader2 } from "lucide-react";
import { api, type BalancePatch, type CustomProvider } from "../lib/api";
import { useToast } from "./Toast";
import { FormError, TextField } from "./connect/ConnectKit";
import { Button, SectionTitle, Skeleton, Toggle } from "./ui";
import { ICONS } from "../lib/icons";

// BalanceCurrencySection marks a custom provider whose balance is kept in
// CNY (a new-api site such as Wegoo). Chain step prices on it are then
// entered in CNY and converted to USD with the rate the site credits top-ups
// at, read from its /api/status, minus a safety buffer.
export function BalanceCurrencySection({ providerId }: { providerId: string }) {
  const providers = useQuery({ queryKey: ["custom-providers"], queryFn: api.listCustomProviders });
  const provider = providers.data?.providers.find((p) => p.id === providerId);

  return (
    <section aria-labelledby="balance-currency-heading" className="mt-5 overflow-hidden rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)]">
      <div className="border-b border-line px-4 py-3">
        <SectionTitle
          id="balance-currency-heading"
          icon={ICONS.spend}
          title="Balance in CNY"
          subtitle="For sites that bill in yuan. Step prices are entered in CNY and customers see USD."
        />
      </div>
      {providers.isLoading && (
        <div className="space-y-2 p-4" aria-busy="true">
          <p className="text-[12.5px] text-fg-muted">Loading currency settings…</p>
          <Skeleton className="h-16 w-full rounded-xl" />
        </div>
      )}
      {providers.isError && (
        <p role="alert" className="flex items-start gap-2 p-4 text-[13px] text-fg">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-bad" aria-hidden="true" />
          Couldn't load currency settings: {(providers.error as Error).message}
        </p>
      )}
      {provider && <BalanceCurrencyForm provider={provider} />}
    </section>
  );
}

const rateText = (v: number | null | undefined) => (v && v > 0 ? String(v) : "");

function BalanceCurrencyForm({ provider }: { provider: CustomProvider }) {
  const qc = useQueryClient();
  const toast = useToast();
  const formId = useId();
  const toggleLabelId = useId();
  const saved = {
    cny: provider.balance_currency === "CNY",
    buffer: String(provider.cny_rate_buffer_percent ?? 5),
    override: rateText(provider.cny_rate_override),
  };
  const [cny, setCny] = useState(saved.cny);
  const [buffer, setBuffer] = useState(saved.buffer);
  const [override, setOverride] = useState(saved.override);
  const [error, setError] = useState("");

  useEffect(() => {
    setCny(saved.cny);
    setBuffer(saved.buffer);
    setOverride(saved.override);
  }, [saved.cny, saved.buffer, saved.override]);

  const bufferNum = Number(buffer);
  const bufferBad = buffer.trim() === "" || !Number.isFinite(bufferNum) || bufferNum < 0 || bufferNum > 50;
  const overrideNum = Number(override);
  const overrideBad = override.trim() !== "" && (!Number.isFinite(overrideNum) || overrideNum <= 0);

  const patch: BalancePatch = {};
  if (cny !== saved.cny) patch.balance_currency = cny ? "CNY" : "USD";
  if (buffer.trim() !== saved.buffer) patch.cny_rate_buffer_percent = bufferNum;
  if (override.trim() !== saved.override) patch.cny_rate_override = override.trim() === "" ? 0 : overrideNum;
  const dirty = Object.keys(patch).length > 0;

  const save = useMutation({
    mutationFn: () => api.updateCustomProvider(provider.id, patch),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["custom-providers"] });
      qc.invalidateQueries({ queryKey: ["chains"] });
      toast.success(cny ? "CNY balance saved" : "Balance set back to USD", cny ? "The rate is fetched from the site's /api/status." : undefined);
    },
    onError: (e: Error) => setError(e.message),
  });

  // One Wegoo login holds every channel key, so the usage-log filter must not
  // name a single token, or the other channels' requests are never matched.
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: () => api.listAccounts(), staleTime: 60_000 });
  const keyCount = (accounts.data?.accounts ?? []).filter((a) => a.provider === provider.id).length;
  const tokenFilterClash = cny && keyCount > 1 && (provider.cost_lookup_token_name ?? "").trim() !== "";

  const fetchedAt = provider.cny_rate_fetched_at ? new Date(provider.cny_rate_fetched_at).toLocaleString() : "";

  return (
    <>
      <form
        id={formId}
        noValidate
        className="space-y-4 p-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!dirty || save.isPending || bufferBad || overrideBad) return;
          setError("");
          save.mutate();
        }}
      >
        <div className="flex items-start justify-between gap-4">
          <div>
            <p id={toggleLabelId} className="text-[13px] font-medium text-fg">Balance and step prices are in CNY</p>
            <p className="mt-0.5 text-[12.5px] leading-5 text-fg-muted">
              The rate comes from the cost-lookup URL (or the API host) at /api/status, checked every 6 hours. It only changes when it moves more than 2%.
            </p>
          </div>
          <Toggle checked={cny} onChange={(v) => setCny(v)} aria-labelledby={toggleLabelId} disabled={save.isPending} />
        </div>
        {cny && (
          <div className="grid gap-3 sm:grid-cols-2">
            <TextField
              label="Safety buffer (%)"
              value={buffer}
              onChange={(e) => { setBuffer(e.target.value); setError(""); }}
              inputMode="decimal"
              error={bufferBad ? "Enter a number from 0 to 50." : undefined}
              hint="Taken off the rate, so a weaker yuan does not cost you. 5% covers a 5% move."
            />
            <TextField
              label="Fixed rate (CNY per USD)"
              optional
              value={override}
              onChange={(e) => { setOverride(e.target.value); setError(""); }}
              inputMode="decimal"
              error={overrideBad ? "Enter a rate above 0, or leave it empty." : undefined}
              placeholder="e.g. 6.6646"
              hint="Leave empty to use the fetched rate."
            />
          </div>
        )}
        {saved.cny && (
          <p className="text-[12.5px] leading-5 text-fg-muted" role="status">
            {provider.cny_rate && provider.cny_rate > 0
              ? <>Fetched rate <span className="tabular-nums text-fg">¥{provider.cny_rate}</span>{fetchedAt && <> (checked {fetchedAt})</>}. Prices use <span className="tabular-nums text-fg">¥{Number((provider.cny_rate_effective ?? 0).toFixed(4))}</span> per $1.</>
              : "No rate fetched yet. Steps on this provider are not routed until one is. Check the cost-lookup URL, then save again."}
          </p>
        )}
        {tokenFilterClash && (
          <p role="alert" className="flex items-start gap-2 rounded-lg border border-line bg-subtle px-3 py-2 text-[12.5px] leading-5 text-fg">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-bad" aria-hidden="true" />
            This provider has {keyCount} API keys, but the usage-log token name is set to "{provider.cost_lookup_token_name}". Requests through the other keys will not be matched. Clear the token name in the billing section above.
          </p>
        )}
        <FormError message={error} />
      </form>
      <div className="flex flex-col gap-2 border-t border-line bg-subtle px-4 py-3 sm:flex-row sm:items-center sm:justify-end sm:px-5">
        <span className="text-[12.5px] text-fg-muted sm:mr-auto" role="status" aria-live="polite">
          {save.isPending ? "Saving…" : dirty ? "Unsaved changes" : "Saved"}
        </span>
        <Button type="submit" form={formId} className="w-full sm:w-auto" disabled={!dirty || save.isPending || bufferBad || overrideBad}>
          {save.isPending && <Loader2 className="animate-spin" aria-hidden="true" />}
          Save currency settings
        </Button>
      </div>
    </>
  );
}
