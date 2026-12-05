import { useState } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { fetchPortalStatus, fetchPortalTokenUsage, fetchPortalUsage, getPortalTokenStatus, type KeyUsageData } from "../../lib/api";
import { portal } from "../../lib/portalRoutes";
import { SegmentedControl } from "../../components/ui";
import {
  DateFilter, Empty, InsightsSection, LoadError, ModelSection, PageHeader, PanelCard, RecentRequestsSection, ShowCostProvider, TrendSection, Spinner,
} from "./components";
import { LINK_BUTTON, TOKEN_STATUS_QK } from "./tokenPackage";

/** Usage report of one key; the page around it decides which key and when. */
function UsageReport({
  title, subtitle, queryKey, fetchUsage, showCost = true, showProvider = true, families,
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
}) {
  const [days, setDays] = useState(30);
  const [family, setFamily] = useState("");
  const usage = useQuery({
    queryKey: [queryKey, days, family],
    queryFn: () => fetchUsage(days, family || undefined),
    placeholderData: keepPreviousData,
  });

  if (usage.isLoading) return <Spinner />;
  if (usage.isError) {
    const msg = usage.error instanceof Error ? usage.error.message : "Failed to load usage";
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
        label="Family"
        value={family}
        onChange={setFamily}
        options={[{ value: "", label: "All families" }, ...families.map((f) => ({ value: f.id, label: f.name }))]}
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

        {daily.length > 0 && <TrendSection daily={daily} days={days} />}

        <InsightsSection d={data} />

        {(data.models?.length ?? 0) > 0 && <ModelSection models={data.models!} showProvider={showProvider} />}

        {recent.length > 0 ? (
          <RecentRequestsSection recent={recent} showProvider={showProvider} showFamily={!!families} action={familyFilter} />
        ) : (
          family && (
            <PanelCard title="Request log" count={0} action={familyFilter}>
              <p className="border-t border-line px-4 py-5 text-[13px] text-fg-muted lg:px-6">
                No requests drew on {familyNames.get(family) ?? "this family"} in this range. Pick another family or a longer range.
              </p>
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
  return (
    <div className="tk-page">
      <PageHeader title={title} />
      <Empty title={emptyTitle} hint={hint} action={<Link to={to} className={LINK_BUTTON}>{linkLabel}</Link>} />
    </div>
  );
}

export function PortalUsagePage() {
  const { data: status, isLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });

  if (isLoading) return <Spinner />;
  if (!status) return <LoadError message="Failed to load portal status" />;

  if (status.has_key === false) {
    return (
      <NoKeyState
        title="Usage"
        emptyTitle="No API key yet"
        hint="Create an API key to start tracking usage."
        to={portal("/key")}
        linkLabel="Create an API key"
      />
    );
  }

  return (
    <UsageReport
      title="Usage"
      subtitle="Daily trend, token mix and every recent request."
      queryKey="portal-usage"
      fetchUsage={fetchPortalUsage}
    />
  );
}

export function PortalTokenUsagePage() {
  const status = useQuery({ queryKey: TOKEN_STATUS_QK, queryFn: getPortalTokenStatus, retry: false });

  if (status.isLoading) return <Spinner />;
  if (status.isError || !status.data) {
    return <LoadError message={status.error instanceof Error ? status.error.message : "Failed to load token package"} />;
  }

  if (!status.data.exists) {
    return (
      <NoKeyState
        title="Token usage"
        emptyTitle="No token package yet"
        hint="Usage shows up here once you buy a package and send requests with its key."
        to={portal("/token/buy")}
        linkLabel="Buy a package"
      />
    );
  }

  return (
    <UsageReport
      title="Token usage"
      subtitle="Requests made with your token key. The request log names the family each request drew on."
      queryKey="portal-token-usage"
      fetchUsage={fetchPortalTokenUsage}
      showCost={false}
      showProvider={false}
      families={(status.data.families ?? []).map((f) => ({ id: f.id, name: f.name }))}
    />
  );
}
