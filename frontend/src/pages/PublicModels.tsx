// Model price list at `/model`, grouped by vendor. Reads the read-only public
// models endpoint via TanStack Query; the list itself is in
// components/ModelCatalog.

import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { fetchPublicModels } from "../lib/publicApi";
import { PublicLayout } from "../components/PublicLayout";
import { ModelBrowser, fmtCount } from "../components/ModelCatalog";
import { MODEL } from "../components/tk/heroLetters";
import { robots } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkIntro } from "../components/tk/TkSection";

export default function PublicModels() {
  const models = useQuery({
    queryKey: ["public-models"],
    queryFn: fetchPublicModels,
    staleTime: 60_000,
    // Prices follow the market sync; the server caches this response for
    // 12s, so a 15s poll picks up each change without hitting the DB per tab.
    refetchInterval: 15_000,
    retry: false,
  });
  const modelList = models.data ?? [];
  const available = modelList.filter((m) => !m.sold_out).length;

  useEffect(() => {
    document.title = "Tokenizer - Model";
  }, []);

  return (
    <PublicLayout>
      <PageHero scene={robots} rows={MODEL} />
      <TkIntro
        title="Model &amp; harga"
        intro="Semua model yang bisa kamu pakai, dikelompokkan per penyedia. Harga dalam USD per 1 juta token, sesuai harga pasar terbaru. Klik ID model untuk menyalinnya."
      >
        <p className="inline-flex items-center gap-2 text-[13px] text-[var(--muted)]">
          <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" aria-hidden="true" />
          {fmtCount(available)} dari {fmtCount(modelList.length)} model tersedia
        </p>
      </TkIntro>

      <ModelBrowser models={modelList} loading={models.isLoading} />
    </PublicLayout>
  );
}
