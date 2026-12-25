import { useState, type CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { Pause, Play } from "lucide-react";
import { fetchPublicHero } from "../../lib/publicApi";
import { usePublicCopy } from "../../lib/publicLanguage";
import { toHeroEvent } from "../../lib/tk/heroEvents";
import { useReducedMotion } from "../../lib/tk/reducedMotion";
import { eventScenes } from "./heroScenes";
import { SceneArt, type SceneLoader } from "./SceneArt";

const PAUSED_KEY = "keirouter-hero-paused";

function storedPaused(): boolean {
  try {
    return localStorage.getItem(PAUSED_KEY) === "1";
  } catch {
    return false;
  }
}

function Letters({ rows, className = "" }: { rows: string[]; className?: string }) {
  return (
    <pre className={`tk-letters ${className}`} style={{ "--width": rows[0].length } as CSSProperties} aria-hidden="true">
      {rows.join("\n")}
    </pre>
  );
}

/**
 * A public page's hero: a word in block letters in front of a scene.
 * `phoneRows` replaces a word too wide for phones. `onBlack` is for a scene
 * always drawn on black, so tk.css can fit it to the page. While an event is
 * chosen in the branding settings, its scene takes the place of the page's
 * own; ?hero=<event> previews one.
 */
export function PageHero({
  scene,
  rows,
  phoneRows,
  onBlack = false,
}: {
  scene: SceneLoader;
  rows: string[];
  phoneRows?: string[];
  onBlack?: boolean;
}) {
  const { t } = usePublicCopy();
  const reduced = useReducedMotion();
  const [paused, setPaused] = useState(storedPaused);
  const [preview] = useState(() => toHeroEvent(new URLSearchParams(window.location.search).get("hero")));
  const setting = useQuery({
    queryKey: ["public-hero"],
    queryFn: fetchPublicHero,
    enabled: !preview,
    staleTime: 5 * 60_000,
    retry: false,
  });
  const event = preview ?? toHeroEvent(setting.data);
  // Until the setting is known there is no scene, so none is swapped in view.
  const ready = preview !== null || !setting.isPending;

  const toggle = () => {
    try {
      localStorage.setItem(PAUSED_KEY, paused ? "0" : "1");
    } catch {
      // Storage blocked: the choice lasts for this page only.
    }
    setPaused(!paused);
  };
  const label = paused ? t("Putar animasi", "Play animation") : t("Jeda animasi", "Pause animation");

  return (
    <div className="tk-hero" data-on-black={(onBlack && !event) || undefined}>
      {ready && <SceneArt load={event ? eventScenes[event] : scene} paused={paused} />}
      <Letters rows={rows} className={phoneRows ? "hidden sm:block" : ""} />
      {phoneRows && <Letters rows={phoneRows} className="sm:hidden" />}
      {!reduced && (
        <button type="button" onClick={toggle} aria-label={label} title={label} className="tk-hero-toggle">
          {paused ? <Play size={14} aria-hidden="true" /> : <Pause size={14} aria-hidden="true" />}
        </button>
      )}
    </div>
  );
}
