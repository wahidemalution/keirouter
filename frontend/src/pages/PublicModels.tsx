// Model price list at `/model`, grouped by vendor. Reads the read-only public
// models endpoint via TanStack Query; the list itself is in
// components/ModelCatalog.

import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { fetchPublicModels } from "../lib/publicApi";
import { PublicLayout } from "../components/PublicLayout";
import { usePublicCopy } from "../lib/publicLanguage";
import { ModelBrowser } from "../components/ModelCatalog";
import { MODEL } from "../components/tk/heroLetters";
import { robots } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkIntro } from "../components/tk/TkSection";

export default function PublicModels() {
  const { t, count: fmtCount, language } = usePublicCopy();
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
    document.title = language === "en" ? "Tokenizer - Models & Pricing" : "Tokenizer - Model & Harga";
  }, [language]);

  return (
    <PublicLayout>
      <PageHero scene={robots} rows={MODEL} />
      <TkIntro
        label={t("tentang", "about")}
        title={t("Temukan model yang tepat, dengan harga terbaik yang tersedia", "Find your model. See what it costs.")}
        intro={t("Bandingkan model dari berbagai penyedia, lengkap dengan harga input, output, dan cache. Harga ditampilkan dalam USD per 1 juta token dan mengikuti pasar untuk model dengan tarif dinamis. Klik ID model untuk menyalinnya.", "Compare models across providers, with clear input, output, and cache rates. Prices are quoted in USD per million tokens; live-priced models follow current market rates. Click any model ID to copy it.")}
      >
        <p className="inline-flex items-center gap-2 text-[13px] text-[var(--muted)]">
          <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" aria-hidden="true" />
          {t(`${fmtCount(available)} dari ${fmtCount(modelList.length)} model tersedia`, `${fmtCount(available)} of ${fmtCount(modelList.length)} ${modelList.length === 1 ? "model" : "models"} available`)}
        </p>
      </TkIntro>

      <ModelBrowser models={modelList} loading={models.isLoading} />
    </PublicLayout>
  );
}
