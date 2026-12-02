import type { CSSProperties } from "react";
import { SceneArt, type SceneLoader } from "./SceneArt";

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
 * always drawn on black, so tk.css can fit it to the page.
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
  return (
    <div className="tk-hero" data-on-black={onBlack || undefined}>
      <SceneArt load={scene} />
      <Letters rows={rows} className={phoneRows ? "hidden sm:block" : ""} />
      {phoneRows && <Letters rows={phoneRows} className="sm:hidden" />}
    </div>
  );
}
