import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useState, type ReactNode } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { fetchPortalStatus, fetchPortalTokenUsage, fetchPortalUsage, listPortalTokenKeys, type KeyUsageData } from "../../lib/api";
import { portal } from "../../lib/portalRoutes";
import { SegmentedControl } from "../../components/ui";
import {
  DateFilter, Empty, InsightsSection, LoadError, ModelSection, PageHeader, PanelCard, PromptSelect, RecentRequestsSection, ShowCostProvider, TrendSection, Spinner,
} from "./components";
import { keyLabel } from "../../lib/tokenKeys";
import { LINK_BUTTON, TOKEN_KEYS_QK, errorInfo } from "./tokenPackage";

/** Usage report of one key; the page around it decides which key and when. */
function UsageReport({
  title, subtitle, queryKey, fetchUsage, showCost = true, showProvider = true, families, toolbar,
}: {
  title: string;
  subtitle: string;
  queryKey: string;
  fetchUsage: (days: number, familyId?: string) => Promise<KeyUsageData>;
  /** False for token packages, which are not priced in USD. */
  showCost?: boolean;
  showProvider?: boolean;
  /** Token keys: the families the request log can be narrowed to. */
  families?: { id: string; name: string }[];
  /** A row under the title, such as the token key picker. */
  toolbar?: ReactNode;
}) {
  usePublicLanguage();
  const [days, setDays] = useState(30);
  const [family, setFamily] = useState("");
  const usage = useQuery({
    queryKey: [queryKey, days, family],
    queryFn: () => fetchUsage(days, family || undefined),
    placeholderData: keepPreviousData,
  });

  if (usage.isLoading) return <Spinner />;
  if (usage.isError) {
    const msg = usage.error instanceof Error ? usage.error.message : copy("Gagal memuat pemakaian", "Failed to load usage");
    return <LoadError message={msg} />;
  }

  const data = usage.data;
  if (!data) return <Spinner />;

  const daily = data.daily ?? [];
  const recent = data.recent ?? [];
  const familyNames = new Map((families ?? []).map((f) => [f.id, f.name]));
  // The server narrows only the request log to a family; charts stay key-wide.
  const familyFilter =
    families && families.length > 1 ? (
      <SegmentedControl<string>
        label={copy("Keluarga model", "Family")}
        value={family}
        onChange={setFamily}
        options={[{ value: "", label: copy("Semua keluarga", "All families") }, ...families.map((f) => ({ value: f.id, label: f.name }))]}
      />
    ) : undefined;

  return (
    <ShowCostProvider value={showCost}>
      <div className="tk-page">
        <PageHeader
          title={title}
          subtitle={subtitle}
          action={<DateFilter days={days} onChange={setDays} />}
        />
        {toolbar}

        {daily.length > 0 && <TrendSection daily={daily} days={days} />}

        <InsightsSection d={data} />

        {(data.models?.length ?? 0) > 0 && <ModelSection models={data.models!} showProvider={showProvider} />}

        {recent.length > 0 ? (
          <RecentRequestsSection recent={recent} showProvider={showProvider} showFamily={!!families} action={familyFilter} />
        ) : (
          family && (
            <PanelCard title={copy("Riwayat request", "Request log")} count={0} action={familyFilter}>
              <p className="border-t border-line px-4 py-5 text-[13px] text-fg-muted lg:px-6">
                {copy("Tidak ada request pada ", "No requests drew on ")}{familyNames.get(family) ?? copy("keluarga ini", "this family")} {copy("dalam rentang ini. Pilih keluarga lain atau rentang waktu lebih panjang.", "in this range. Pick another family or a longer range.")}</p>
            </PanelCard>
          )
        )}
      </div>
    </ShowCostProvider>
  );
}

function NoKeyState({ title, emptyTitle, hint, to, linkLabel }: {
  title: string;
  emptyTitle: string;
  hint: string;
  to: string;
  linkLabel: string;
}) {
  usePublicLanguage();
  return (
    <div className="tk-page">
      <PageHeader title={title} />
      <Empty title={emptyTitle} hint={hint} action={<Link to={to} className={LINK_BUTTON}>{linkLabel}</Link>} />
    </div>
  );
}

export function PortalUsagePage() {
  usePublicLanguage();
  const { data: status, isLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });

  if (isLoading) return <Spinner />;
  if (!status) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;

  if (status.has_key === false) {
    return (
      <NoKeyState
        title={copy("Pemakaian", "Usage")}
        emptyTitle={copy("Belum punya API key", "No API key yet")}
        hint={copy("Buat API key untuk mulai memantau pemakaian.", "Create an API key to start tracking usage.")}
        to={portal("/key")}
        linkLabel={copy("Buat API key", "Create an API key")}
      />
    );
  }

  return (
    <UsageReport
      title={copy("Pemakaian", "Usage")}
      subtitle={copy("Pantau tren harian, rincian token, dan request terbaru.", "Daily trend, token mix and every recent request.")}
      queryKey="portal-usage"
      fetchUsage={fetchPortalUsage}
    />
  );
}

/** The picker lists this many keys, newest first. */
const USAGE_KEY_LIMIT = 100;

export function PortalTokenUsagePage() {
  usePublicLanguage();
  const keys = useQuery({
    queryKey: [...TOKEN_KEYS_QK, "usage"],
    queryFn: () => listPortalTokenKeys({ limit: USAGE_KEY_LIMIT }),
    retry: false,
  });
  const [picked, setPicked] = useState("");

  if (keys.isLoading) return <Spinner />;
  if (keys.isError || !keys.data) return <LoadError message={errorInfo(keys.error).message} />;

  const list = keys.data.items;
  if (list.length === 0) {
    return (
      <NoKeyState
        title={copy("Pemakaian token", "Token usage")}
        emptyTitle={copy("Belum punya key token", "No token key yet")}
        hint={copy("Pemakaian akan tampil setelah kamu membeli paket dan mengirim request dengan key-nya.", "Usage shows up here once you buy a package and send requests with its key.")}
        to={portal("/token/buy")}
        linkLabel={copy("Beli paket", "Buy a package")}
      />
    );
  }

  const key = list.find((k) => k.id === picked) ?? list[0];
  return (
    <UsageReport
      // A new key is a new report: its family filter starts at All families.
      key={key.id}
      title={copy("Pemakaian token", "Token usage")}
      subtitle={copy("Request yang dibuat dengan satu key token beserta keluarga model yang digunakan.", "Requests made with one token key. The request log names the family each request drew on.")}
      queryKey={`portal-token-usage-${key.id}`}
      fetchUsage={(days, familyId) => fetchPortalTokenUsage(days, familyId, key.id)}
      showCost={false}
      showProvider={false}
      families={(key.families ?? []).map((f) => ({ id: f.id, name: f.name }))}
      toolbar={
        list.length > 1 ? (
          <PromptSelect label={copy("key", "key")} value={key.id} onChange={setPicked}>
            {list.map((k) => (
              <option key={k.id} value={k.id}>
                {k.name.trim() ? `${keyLabel(k)} (${k.display})` : k.display}
              </option>
            ))}
          </PromptSelect>
        ) : undefined
      }
    />
  );
}
